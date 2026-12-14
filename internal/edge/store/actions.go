package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var _ action.Store = (*DB)(nil)

// InsertRun prend le rang suivant de l'agent et écrit le run, dans la même
// transaction : deux ordres simultanés n'ont jamais le même rang, et un
// agent révoqué entre-temps n'en reçoit aucun. Un service qui a déjà un run
// ouvert n'en reçoit pas un second (R-D1-6) : le refus annule aussi le rang.
func (db *DB) InsertRun(ctx context.Context, run action.Run) (action.Run, error) {
	err := db.inTx(ctx, "insert run", func(tx *sql.Tx) error {
		return insertActionRun(ctx, tx, &run)
	})
	return run, err
}

// openServiceRun est le prédicat du verrou par service : un run ouvert, hors
// veto. Une seule définition, lue par ServicesWithOpenRun et par les gestes
// qui refusent tant qu'un ordre du service n'est pas fini.
const openServiceRun = `service_id IS NOT NULL AND state IN ('queued', 'sent', 'accepted') AND action <> 'docker.rollback'`

// ServicesWithOpenRun rend les services dont le verrou est pris : ceux qui ont
// un run ouvert, hors veto. C'est le prédicat de l'index action_runs_service_busy
// (migration 066), lu au lieu d'être éprouvé par une écriture : la carte, la
// page de statut, les puces et la fiche en tirent « en cours ».
func (db *DB) ServicesWithOpenRun(ctx context.Context) (map[string]bool, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT service_id FROM action_runs WHERE `+openServiceRun)
	if err != nil {
		return nil, fmt.Errorf("list services with open run: %w", err)
	}
	defer rows.Close()
	held := map[string]bool{}
	for rows.Next() {
		var serviceID string
		if err := rows.Scan(&serviceID); err != nil {
			return nil, fmt.Errorf("scan service with open run: %w", err)
		}
		held[serviceID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list services with open run: %w", err)
	}
	return held, nil
}

// InsertServiceRun fait comme InsertRun et écrit la version pending que
// l'ordre crée dans la même transaction, puis la purge à 50 (R-D2-2,
// R-D2-7) : un refus du verrou n'écrit ni l'un ni l'autre. Un retour
// (release.RevertsNumber) y réécrit aussi la déclaration (R-D2-3) : un refus
// de l'annuaire n'écrit rien non plus, ni le refus d'une unité qui n'existe
// plus quand le run fait prendre des images (release.Images).
func (db *DB) InsertServiceRun(ctx context.Context, run action.Run, release action.ReleaseDraft) (action.Run, error) {
	err := db.inTx(ctx, "insert service run", func(tx *sql.Tx) error {
		if err := insertActionRun(ctx, tx, &run); err != nil {
			return err
		}
		if release.RevertsNumber > 0 {
			snapshot, err := revertDeclaration(ctx, tx, run.ServiceID, release.RevertsNumber, release.Addresses, run.RequestedAt)
			if err != nil {
				return err
			}
			release.Snapshot = snapshot
		}
		if err := writeUnitImages(ctx, tx, release.Images, run.RequestedAt); err != nil {
			return err
		}
		return insertPendingRelease(ctx, tx, run, release)
	})
	return run, err
}

func insertActionRun(ctx context.Context, tx *sql.Tx, run *action.Run) error {
	result, err := tx.ExecContext(ctx, `
		UPDATE agents SET last_order_seq = last_order_seq + 1
		WHERE id = ? AND machine_id = ? AND revoked_at IS NULL`, run.AgentID, run.MachineID)
	if err != nil {
		return fmt.Errorf("take order seq: %w", err)
	}
	if err := notFoundIfNoRow(result, machine.ErrNoAgent); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT last_order_seq FROM agents WHERE id = ?`, run.AgentID).Scan(&run.Seq); err != nil {
		return fmt.Errorf("read order seq: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO action_runs (id, action, params, machine_id, machine_name, agent_id, service_id, state,
			not_after, seq, requested_by, requested_by_label, requested_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, string(run.Kind), paramsText(run.Params), run.MachineID, run.MachineName, run.AgentID,
		nullableString(run.ServiceID), string(run.State), run.NotAfter.Unix(), run.Seq, run.RequestedBy, run.RequestedByLabel, run.RequestedAt.Unix())
	// Seul action_runs_service_busy peut sauter ici : l'id est tiré au
	// hasard, le rang vient d'être pris sous le verrou d'écriture.
	if isUniqueViolation(err) {
		return deploy.ErrServiceBusy
	}
	if err != nil {
		return fmt.Errorf("insert run: %w", err)
	}
	return nil
}

// paramsText : des paramètres absents s'écrivent comme un objet vide.
func paramsText(params []byte) string {
	if len(params) == 0 {
		return "{}"
	}
	return string(params)
}

// SetRunState pose un état que le serveur décide. Un run qu'il finit (un
// ordre jamais livré) clôt sa version dans la même transaction.
func (db *DB) SetRunState(ctx context.Context, id string, state action.State, reason string, finishedAt time.Time) error {
	return db.inTx(ctx, "set run state", func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE action_runs SET state = ?, refusal_reason = ?, finished_at = ? WHERE id = ?`,
			string(state), reason, nullableTime(finishedAt), id)
		if err != nil {
			return fmt.Errorf("set run state: %w", err)
		}
		if err := notFoundIfNoRow(result, sql.ErrNoRows); err != nil {
			return err
		}
		var kind string
		if err := tx.QueryRowContext(ctx, `SELECT action FROM action_runs WHERE id = ?`, id).Scan(&kind); err != nil {
			return fmt.Errorf("read run kind: %w", err)
		}
		_, err = settleRelease(ctx, tx, action.Run{ID: id, Kind: agentwire.Kind(kind), State: state, Reason: reason}, nil, finishedAt)
		return err
	})
}

// ApplyRunResult fait avancer un run de cette machine, sa sortie à la suite
// de celle déjà gardée. Un run fini ne bouge plus ; un run accepté ne revient
// pas à accepté.
func (db *DB) ApplyRunResult(ctx context.Context, machineID string, result action.Result, at time.Time) (action.Run, bool, error) {
	changed := false
	var run action.Run
	err := db.inTx(ctx, "apply run result", func(tx *sql.Tx) error {
		var current, kind, agentID string
		err := tx.QueryRowContext(ctx, `
			SELECT state, action, machine_name, COALESCE(agent_id, ''), COALESCE(service_id, '') FROM action_runs WHERE id = ? AND machine_id = ?`,
			result.RunID, machineID).Scan(&current, &kind, &run.MachineName, &agentID, &run.ServiceID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read run: %w", err)
		}
		run.ID, run.Kind, run.MachineID, run.AgentID = result.RunID, agentwire.Kind(kind), machineID, agentID
		state := action.State(current)
		if state.IsFinished() {
			return nil
		}
		if state == action.StateAccepted && result.State == action.StateAccepted {
			// Un run accepté qui avance : seules ses étapes changent.
			if len(result.Steps) == 0 {
				return nil
			}
			run.State, changed = state, true
			return replaceSteps(ctx, tx, runSubject(result.RunID), result.Steps)
		}
		finishedAt := time.Time{}
		if result.State.IsFinished() {
			finishedAt = at
		}
		_, err = tx.ExecContext(ctx, `UPDATE action_runs SET state = ?, refusal_reason = ?, finished_at = ? WHERE id = ?`,
			string(result.State), result.Reason, nullableTime(finishedAt), result.RunID)
		if err != nil {
			return fmt.Errorf("update run: %w", err)
		}
		if err := appendRunLogs(ctx, tx, result.RunID, result.Output, at); err != nil {
			return err
		}
		if err := replaceSteps(ctx, tx, runSubject(result.RunID), result.Steps); err != nil {
			return err
		}
		run.State, run.Reason, run.FinishedAt = result.State, result.Reason, finishedAt
		changed = true
		// Les noms de l'.env que l'agent a lus : le seul endroit d'où le
		// serveur sait qu'une variable est posée (D3 §5). Sans section, un
		// agent d'avant ou un ordre qui n'a pas lancé Compose : rien ne bouge.
		if result.Deploy != nil && run.ServiceID != "" {
			if err := recordSeenVariables(ctx, tx, run.ServiceID, result.Deploy.EnvNames, at); err != nil {
				return err
			}
		}
		if run.ServiceID != "" {
			if err := insertLogCaptures(ctx, tx, run.ServiceID, machineID, result.LogCaptures); err != nil {
				return err
			}
		}
		run.RestoreRefused, err = settleRelease(ctx, tx, run, result.Deploy, finishedAt)
		return err
	})
	return run, changed, err
}

// appendRunLogs ajoute la sortie à la suite, dans la limite d'une sortie par
// run : ce qui dépasse est perdu, la fin d'abord.
func appendRunLogs(ctx context.Context, tx *sql.Tx, runID string, lines []action.LogLine, at time.Time) error {
	if len(lines) == 0 {
		return nil
	}
	var last int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM run_logs WHERE run_id = ?`, runID).Scan(&last); err != nil {
		return fmt.Errorf("read run log seq: %w", err)
	}
	room := max(agentwire.MaxOutputLines-last, 0)
	for index, line := range lines[:min(len(lines), room)] {
		_, err := tx.ExecContext(ctx, `INSERT INTO run_logs (run_id, seq, at, stream, line, stripped) VALUES (?, ?, ?, ?, ?, ?)`,
			runID, last+index+1, at.Unix(), line.Stream, line.Line, line.Stripped)
		if err != nil {
			return fmt.Errorf("insert run log: %w", err)
		}
	}
	return nil
}

// ExpireRuns pose expired sur ce qui attend encore son agent après
// not_after, clôt leurs versions, et rend les machines touchées.
func (db *DB) ExpireRuns(ctx context.Context, now time.Time) ([]string, error) {
	var machines []string
	err := db.inTx(ctx, "expire runs", func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, action, COALESCE(machine_id, '') FROM action_runs
			WHERE state IN ('queued', 'sent') AND not_after < ? ORDER BY machine_id`, now.Unix())
		if err != nil {
			return fmt.Errorf("list expiring runs: %w", err)
		}
		runs, err := collect(rows, func(row scanner) (action.Run, error) {
			run := action.Run{State: action.StateExpired}
			var kind string
			err := row.Scan(&run.ID, &kind, &run.MachineID)
			run.Kind = agentwire.Kind(kind)
			return run, err
		})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE action_runs SET state = 'expired', finished_at = ?
			WHERE state IN ('queued', 'sent') AND not_after < ?`, now.Unix(), now.Unix())
		if err != nil {
			return fmt.Errorf("expire runs: %w", err)
		}
		for _, run := range runs {
			if !slices.Contains(machines, run.MachineID) {
				machines = append(machines, run.MachineID)
			}
			if _, err := settleRelease(ctx, tx, run, nil, now); err != nil {
				return err
			}
		}
		return nil
	})
	return machines, err
}

// TimeoutRuns pose failed, timeout sur ce que l'agent a accepté avant
// acceptedBefore sans le finir, et rend ces runs, fermés.
func (db *DB) TimeoutRuns(ctx context.Context, acceptedBefore, now time.Time) ([]action.Run, error) {
	var runs []action.Run
	err := db.inTx(ctx, "time out runs", func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, action, COALESCE(machine_id, ''), COALESCE(service_id, '') FROM action_runs
			WHERE state = 'accepted' AND requested_at < ? ORDER BY requested_at, rowid`, acceptedBefore.Unix())
		if err != nil {
			return fmt.Errorf("list timing out runs: %w", err)
		}
		runs, err = collect(rows, func(row scanner) (action.Run, error) {
			run := action.Run{State: action.StateFailed, Reason: action.ReasonTimeout, FinishedAt: now}
			var kind string
			err := row.Scan(&run.ID, &kind, &run.MachineID, &run.ServiceID)
			run.Kind = agentwire.Kind(kind)
			return run, err
		})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE action_runs SET state = 'failed', refusal_reason = ?, finished_at = ?
			WHERE state = 'accepted' AND requested_at < ?`, action.ReasonTimeout, now.Unix(), acceptedBefore.Unix())
		if err != nil {
			return fmt.Errorf("time out runs: %w", err)
		}
		for _, run := range runs {
			if _, err := settleRelease(ctx, tx, run, nil, now); err != nil {
				return err
			}
		}
		return nil
	})
	return runs, err
}

// CompleteAgentUpdates pose succeeded sur les mises à jour de cet agent qui
// attendent encore et visaient cette version : l'agent est revenu avec elle.
// Un ordre pour une autre version, ou d'un autre agent, n'est pas touché.
func (db *DB) CompleteAgentUpdates(ctx context.Context, agentID, version string, at time.Time) ([]action.Run, error) {
	var runs []action.Run
	err := db.inTx(ctx, "complete agent updates", func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, COALESCE(machine_id, ''), machine_name FROM action_runs
			WHERE action = ? AND agent_id = ? AND state IN ('sent', 'accepted')
				AND json_extract(params, '$.version') = ?`, string(agentwire.KindAgentUpdate), agentID, version)
		if err != nil {
			return fmt.Errorf("list agent updates: %w", err)
		}
		runs, err = collect(rows, func(row scanner) (action.Run, error) {
			run := action.Run{Kind: agentwire.KindAgentUpdate, AgentID: agentID, State: action.StateSucceeded, FinishedAt: at}
			err := row.Scan(&run.ID, &run.MachineID, &run.MachineName)
			return run, err
		})
		if err != nil {
			return err
		}
		line := []action.LogLine{{At: at, Stream: "stdout", Line: "reconnected as " + version}}
		for _, run := range runs {
			_, err := tx.ExecContext(ctx, `
				UPDATE action_runs SET state = 'succeeded', refusal_reason = '', finished_at = ? WHERE id = ?`, at.Unix(), run.ID)
			if err != nil {
				return fmt.Errorf("complete agent update: %w", err)
			}
			if err := appendRunLogs(ctx, tx, run.ID, line, at); err != nil {
				return err
			}
		}
		return nil
	})
	return runs, err
}

func scanString(row scanner) (string, error) {
	var value string
	err := row.Scan(&value)
	return value, err
}

// PurgeRuns retire les runs demandés avant before, leur sortie avec eux, et
// leurs étapes : gesture_steps n'a pas de clé étrangère, la purge les efface
// elle-même, dans la même transaction. Un enchaînement (chain:) part entier
// quand sa dernière étape est d'avant before, jamais une partie de lui.
func (db *DB) PurgeRuns(ctx context.Context, before time.Time) error {
	return db.inTx(ctx, "purge runs", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			DELETE FROM gesture_steps WHERE subject IN (SELECT ? || id FROM action_runs WHERE requested_at < ?)`,
			runSubjectPrefix, before.Unix())
		if err != nil {
			return fmt.Errorf("purge run steps: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM gesture_steps WHERE subject IN (
				SELECT subject FROM gesture_steps WHERE substr(subject, 1, ?) = ?
				GROUP BY subject HAVING MAX(at) < ?)`,
			len(chainSubjectPrefix), chainSubjectPrefix, before.Unix())
		if err != nil {
			return fmt.Errorf("purge chain steps: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM action_runs WHERE requested_at < ?`, before.Unix()); err != nil {
			return fmt.Errorf("purge runs: %w", err)
		}
		return nil
	})
}

// ListActionRuns rend les runs, d'une machine, d'un service ou de tous, de ces genres ou
// de tous, du plus récent au plus ancien, avec leur sortie.
func (db *DB) ListActionRuns(ctx context.Context, query action.Query) ([]action.Run, error) {
	args := []any{query.MachineID, query.MachineID, query.ServiceID, query.ServiceID}
	kindsFilter := ""
	if len(query.Kinds) > 0 {
		kindsFilter = " AND action IN (" + strings.TrimSuffix(strings.Repeat("?,", len(query.Kinds)), ",") + ")"
		for _, kind := range query.Kinds {
			args = append(args, string(kind))
		}
	}
	args = append(args, query.Limit)
	rows, err := db.sql.QueryContext(ctx, `
		SELECT `+runColumns+`
		FROM action_runs
		WHERE (? = '' OR machine_id = ?) AND (? = '' OR service_id = ?)`+kindsFilter+`
		ORDER BY requested_at DESC, rowid DESC
		LIMIT ?`, args...) // #nosec G202 -- une condition fixe du code, les valeurs sont liées.
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	runs, err := collect(rows, scanActionRun)
	if err != nil {
		return nil, err
	}
	if err := attachRunLogs(ctx, db.sql, runs); err != nil {
		return nil, err
	}
	return runs, nil
}

// GetActionRun rend un run, sa sortie et ses étapes dans l'ordre ;
// sql.ErrNoRows, enveloppé, s'il n'existe plus (la purge des runs l'a
// emporté).
func (db *DB) GetActionRun(ctx context.Context, id string) (action.Run, error) {
	run, err := scanActionRun(db.sql.QueryRowContext(ctx, `
		SELECT `+runColumns+` FROM action_runs WHERE id = ?`, id))
	if err != nil {
		return action.Run{}, fmt.Errorf("get run: %w", err)
	}
	runs := []action.Run{run}
	if err := attachRunLogs(ctx, db.sql, runs); err != nil {
		return action.Run{}, err
	}
	steps, err := readSteps(ctx, db.sql, runSubject(id))
	if err != nil {
		return action.Run{}, err
	}
	runs[0].Steps = steps
	return runs[0], nil
}

// FindActionRun fait comme GetActionRun ; faux, sans erreur, pour un run que
// la purge a emporté.
func (db *DB) FindActionRun(ctx context.Context, id string) (action.Run, bool, error) {
	run, err := db.GetActionRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return action.Run{}, false, nil
	}
	return run, err == nil, err
}

// runColumns : ce que scanActionRun lit d'un run, dans son ordre.
const runColumns = `id, action, params, COALESCE(machine_id, ''), machine_name, COALESCE(agent_id, ''),
	COALESCE(service_id, ''), state, refusal_reason, not_after, seq, requested_by, requested_by_label, requested_at, finished_at`

// LastServiceRun rend le dernier ordre d'un de ces genres qui vise ce
// service, quel que soit son état ; faux s'il n'y en a aucun.
func (db *DB) LastServiceRun(ctx context.Context, serviceID string, kinds []agentwire.Kind) (action.Run, bool, error) {
	run, found, err := lastServiceRun(ctx, db.sql, serviceID, kinds, "")
	if err != nil || !found {
		return run, found, err
	}
	runs := []action.Run{run}
	if err := attachRunLogs(ctx, db.sql, runs); err != nil {
		return action.Run{}, false, err
	}
	return runs[0], true, nil
}

// lastFolderRun rend le dernier ordre de ces genres qui a dit quelque chose
// du dossier du service sur la machine : réussi, Compose en échec, coupé
// (timeout), ou refusé faute de dossier ; deploy.Deployed juge ce qu'il dit.
// Seules les migrations 061 et 062 le lisent : en marche, c'est la vie du
// service qui le dit (R-D1-1). q est la transaction de la migration. Sans
// sa sortie : run_logs n'a pas encore les colonnes que lit attachRunLogs.
func lastFolderRun(ctx context.Context, q planQuerier, serviceID string, kinds []agentwire.Kind) (action.Run, bool, error) {
	return lastServiceRun(ctx, q, serviceID, kinds, ` AND (state = 'succeeded' OR (state = 'failed' AND refusal_reason IN ('compose_failed', 'timeout')) OR (state = 'refused' AND refusal_reason = 'service_dir_missing'))`)
}

// lastServiceRun rend le run sans sa sortie. narrowing est une condition
// fixe du code (jamais une valeur reçue), les valeurs sont liées. q est la
// base, ou la transaction d'une migration.
func lastServiceRun(ctx context.Context, q planQuerier, serviceID string, kinds []agentwire.Kind, narrowing string) (action.Run, bool, error) {
	if len(kinds) == 0 {
		return action.Run{}, false, nil
	}
	args := []any{serviceID}
	for _, kind := range kinds {
		args = append(args, string(kind))
	}
	query := `SELECT ` + runColumns + ` FROM action_runs
		WHERE service_id = ? AND action IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)` + narrowing + `
		ORDER BY requested_at DESC, rowid DESC LIMIT 1` // #nosec G202 -- des conditions fixes, les valeurs sont liées.
	run, err := scanActionRun(q.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return action.Run{}, false, nil
	}
	if err != nil {
		return action.Run{}, false, fmt.Errorf("last service run: %w", err)
	}
	return run, true, nil
}

func scanActionRun(row scanner) (action.Run, error) {
	var run action.Run
	var kind, params, state string
	var notAfter, requestedAt int64
	var finishedAt sql.NullInt64
	err := row.Scan(&run.ID, &kind, &params, &run.MachineID, &run.MachineName, &run.AgentID, &run.ServiceID, &state,
		&run.Reason, &notAfter, &run.Seq, &run.RequestedBy, &run.RequestedByLabel, &requestedAt, &finishedAt)
	if err != nil {
		return action.Run{}, err
	}
	run.Kind, run.Params, run.State = agentwire.Kind(kind), []byte(params), action.State(state)
	run.NotAfter, run.RequestedAt, run.FinishedAt = time.Unix(notAfter, 0), time.Unix(requestedAt, 0), timeOf(finishedAt)
	return run, nil
}

// attachRunLogs pose la sortie de chaque run, en une requête pour la liste.
func attachRunLogs(ctx context.Context, q querier, runs []action.Run) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]any, 0, len(runs))
	byID := make(map[string]int, len(runs))
	for index, run := range runs {
		ids = append(ids, run.ID)
		byID[run.ID] = index
		runs[index].Output = []action.LogLine{}
	}
	rows, err := q.QueryContext(ctx, `
		SELECT run_id, at, stream, line, stripped FROM run_logs
		WHERE run_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
		ORDER BY run_id, seq`, ids...)
	if err != nil {
		return fmt.Errorf("list run logs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var runID string
		var at int64
		var line action.LogLine
		if err := rows.Scan(&runID, &at, &line.Stream, &line.Line, &line.Stripped); err != nil {
			return err
		}
		line.At = time.Unix(at, 0)
		index := byID[runID]
		runs[index].Output = append(runs[index].Output, line)
	}
	return rows.Err()
}

// FindUpdateInFlight rend un ordre agent.update ou agent.rollback qui n'a pas
// fini (écrit, envoyé, ou accepté par l'agent) et a été demandé depuis since.
func (db *DB) FindUpdateInFlight(ctx context.Context, since time.Time) (action.Run, bool, error) {
	run, err := scanActionRun(db.sql.QueryRowContext(ctx, `
		SELECT `+runColumns+` FROM action_runs
		WHERE action IN (?, ?) AND state IN ('queued', 'sent', 'accepted') AND requested_at >= ?
		ORDER BY requested_at DESC, rowid DESC LIMIT 1`,
		string(agentwire.KindAgentUpdate), string(agentwire.KindAgentRollback), since.Unix())) // #nosec G202 -- des genres fixes, les valeurs sont liées.
	if errors.Is(err, sql.ErrNoRows) {
		return action.Run{}, false, nil
	}
	if err != nil {
		return action.Run{}, false, fmt.Errorf("find update in flight: %w", err)
	}
	return run, true, nil
}
