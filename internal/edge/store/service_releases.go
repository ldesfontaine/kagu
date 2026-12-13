package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var _ deploy.Releases = (*DB)(nil)

// insertPendingRelease écrit la version qu'un ordre crée, au rang suivant du
// service, dans la transaction de son run ; puis la purge à 50 (R-D2-7). Le
// rang ne se réutilise pas : il suit le plus haut, même effacé. Une version
// qui attendait une décision est close d'abord : failed, abandoned (D2 §5).
func insertPendingRelease(ctx context.Context, tx *sql.Tx, run action.Run, release action.ReleaseDraft) error {
	id, err := ident.New()
	if err != nil {
		return fmt.Errorf("generate release id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE service_releases SET state = ?, reason = ?, settled_at = ? WHERE service_id = ? AND state = ?`,
		string(deploy.ReleaseFailed), deploy.ReasonAbandoned, run.RequestedAt.Unix(), run.ServiceID, string(deploy.ReleaseAwaitingDecision)); err != nil {
		return fmt.Errorf("abandon awaiting release: %w", err)
	}
	// reverts_number est nul hors d'un retour.
	var revertsNumber *int
	if release.RevertsNumber > 0 {
		revertsNumber = &release.RevertsNumber
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO service_releases (id, service_id, number, label, state, snapshot, compose_sha256, judged_by, run_id,
			actor_kind, actor_name, reverts_number, requested_at)
		VALUES (?, ?, (SELECT COALESCE(MAX(number), 0) + 1 FROM service_releases WHERE service_id = ?), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, run.ServiceID, run.ServiceID, release.Label, string(deploy.ReleasePending), string(release.Snapshot), release.ComposeSHA256,
		deploy.JudgedByNone, run.ID, string(release.Actor.Kind), release.Actor.WrittenName(), nullableInt(revertsNumber),
		run.RequestedAt.Unix())
	if err != nil {
		return fmt.Errorf("insert release: %w", err)
	}
	return dropOldReleases(ctx, tx, run.ServiceID)
}

// dropOldReleases efface ce que deploy.ReleasesToDrop désigne : la règle de
// ce qui reste vit là, pas en SQL. Les contenus que seules ces versions
// citaient partent avec elles.
func dropOldReleases(ctx context.Context, tx *sql.Tx, serviceID string) error {
	releases, err := listReleases(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	dropped := deploy.ReleasesToDrop(releases)
	for _, number := range dropped {
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_releases WHERE service_id = ? AND number = ?`, serviceID, number); err != nil {
			return fmt.Errorf("drop release: %w", err)
		}
	}
	if len(dropped) == 0 {
		return nil
	}
	return purgeFileContents(ctx, tx)
}

// settleRelease clôt la version pending de ce run, dans la transaction qui
// le finit, par deploy.ReleaseStateOf (R-D2-9). Une réussite passe d'abord
// l'active d'avant en superseded : l'index n'en admet qu'une. Un run sans
// version, encore ouvert, ou dont la version est déjà close ne change rien.
// report est le rapport de l'agent, borné par action.readDeploy (R-D2-1) : les
// empreintes et ce qui a jugé la santé. Sans empreinte, image_digests reste
// nul ; sans verdict, judged_by garde ce qu'il porte (deploy.JudgedByNone).
// Un run revenu en arrière remet aussi la déclaration, dans la même
// transaction (restoreActiveDeclaration). Une version devenue active pose
// first_start_done : le premier démarrage sain a eu lieu, la commande de
// premier démarrage, si l'ordre la portait, a réussi (R-D2-15). pre_deploy_ran
// vient du rapport : les commandes d'avant ont été lancées, jamais leur seule
// présence dans l'ordre. Un refus de l'annuaire à cette
// remise ne refuse pas le rapport : la version et le run se closent, la
// déclaration reste, et la clé du refus est rendue (action.Run.RestoreRefused).
func settleRelease(ctx context.Context, tx *sql.Tx, run action.Run, report *agentwire.DeployReport, at time.Time) (restoreRefused string, err error) {
	state, settles := deploy.ReleaseStateOf(run)
	if !settles {
		return "", nil
	}
	var id, serviceID string
	err = tx.QueryRowContext(ctx, `SELECT id, service_id FROM service_releases WHERE run_id = ? AND state = ?`,
		run.ID, string(deploy.ReleasePending)).Scan(&id, &serviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read pending release: %w", err)
	}
	if state == deploy.ReleaseActive {
		if _, err := tx.ExecContext(ctx, `UPDATE service_releases SET state = ? WHERE service_id = ? AND state = ?`,
			string(deploy.ReleaseSuperseded), serviceID, string(deploy.ReleaseActive)); err != nil {
			return "", fmt.Errorf("supersede active release: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE declared_services SET first_start_done = 1 WHERE id = ?`, serviceID); err != nil {
			return "", fmt.Errorf("note first start done: %w", err)
		}
	}
	if report == nil {
		report = &agentwire.DeployReport{}
	}
	digests, err := imageDigestsText(report.ImageDigests)
	if err != nil {
		return "", err
	}
	judgedBy, err := releaseJudgedBy(ctx, tx, run, report.JudgedBy)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE service_releases SET state = ?, reason = ?, settled_at = ?, judged_by = COALESCE(NULLIF(?, ''), judged_by),
			image_digests = ?, pre_deploy_ran = ? WHERE id = ?`,
		string(state), run.Reason, at.Unix(), judgedBy, digests, report.PreDeployRan, id); err != nil {
		return "", fmt.Errorf("settle release: %w", err)
	}
	if deploy.NeverArrived(run) {
		return "", putImagesBack(ctx, tx, serviceID, run.ID, at)
	}
	if !deploy.WentBack(run) {
		return "", nil
	}
	err = restoreActiveDeclaration(ctx, tx, serviceID, at)
	if key, refused := refusal.KeyOf(err); refused {
		return key, nil
	}
	return "", err
}

// putImagesBack remet à ses unités les images d'avant l'ordre qui n'est jamais
// arrivé (D8 §5), dans la transaction qui clôt sa version : l'annuaire ne
// garde pas une montée que l'opérateur croit ratée. Une unité retirée
// entre-temps n'a rien à reprendre.
func putImagesBack(ctx context.Context, tx *sql.Tx, serviceID, runID string, at time.Time) error {
	releases, err := listReleases(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(releases, func(release deploy.Release) bool { return release.RunID == runID })
	if index < 0 {
		return nil
	}
	images, err := deploy.ImagesBefore(releases, releases[index])
	if err != nil {
		return err
	}
	for _, image := range images {
		err := writeUnitImages(ctx, tx, []container.UnitImage{image}, at)
		if err != nil && !errors.Is(err, directory.ErrUnitNotFound) {
			return err
		}
	}
	return nil
}

// restoreActiveDeclaration remet la déclaration du service à l'instantané de
// sa version active, entier (R-D2-4), dans la transaction qui clôt la version
// ratée : la machine porte de nouveau l'active. directory.RestoredService
// rejuge l'instantané, l'écriture rejuge les noms et les clés pris ; un refus
// remonte tel quel, avant toute écriture de la déclaration. Sans version
// active (la première a raté), rien à remettre.
func restoreActiveDeclaration(ctx context.Context, tx *sql.Tx, serviceID string, at time.Time) error {
	var snapshot string
	err := tx.QueryRowContext(ctx, `SELECT snapshot FROM service_releases WHERE service_id = ? AND state = ?`,
		serviceID, string(deploy.ReleaseActive)).Scan(&snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read active release: %w", err)
	}
	definition, err := deploy.DefinitionOf([]byte(snapshot))
	if err != nil {
		return err
	}
	if err := fillFileContents(ctx, tx, definition); err != nil {
		return err
	}
	current, err := getDeclaredService(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	restored, err := directory.RestoredService(current, definition, at)
	if err != nil {
		return err
	}
	return updateDeclaredService(ctx, tx, restored)
}

// revertDeclaration réécrit la déclaration du service depuis l'instantané de
// sa version de ce rang (deploy.RevertedService), dans la transaction qui
// écrit le run du retour, et rend l'instantané de la déclaration écrite :
// celui de la nouvelle version, avec les identifiants des unités revenues et
// les adresses que le retour route. La
// version visée a été jugée avant l'envoi ; un refus remonte tel quel.
func revertDeclaration(ctx context.Context, tx *sql.Tx, serviceID string, number int, addresses []agentwire.RouteAddress, at time.Time) (json.RawMessage, error) {
	target, err := getRelease(ctx, tx, serviceID, number)
	if err != nil {
		return nil, err
	}
	current, err := getDeclaredService(ctx, tx, serviceID)
	if err != nil {
		return nil, err
	}
	definition, err := deploy.DefinitionOf(target.Snapshot)
	if err != nil {
		return nil, err
	}
	if err := fillFileContents(ctx, tx, definition); err != nil {
		return nil, err
	}
	reverted, err := deploy.RevertedService(current, definition, at)
	if err != nil {
		return nil, err
	}
	if err := updateDeclaredService(ctx, tx, reverted); err != nil {
		return nil, err
	}
	written, err := getDeclaredService(ctx, tx, serviceID)
	if err != nil {
		return nil, err
	}
	return deploy.SnapshotOf(written.Definition(), addresses)
}

// releaseJudgedBy lit ce que deploy.JudgedByOf juge : le run entier (sa
// demande) et le dernier veto du service, dans la transaction qui clôt la
// version. Seul un run revenu en arrière les lit.
func releaseJudgedBy(ctx context.Context, tx *sql.Tx, run action.Run, reported string) (string, error) {
	if !deploy.WentBack(run) {
		return reported, nil
	}
	var requestedAt int64
	if err := tx.QueryRowContext(ctx, `SELECT requested_at FROM action_runs WHERE id = ?`, run.ID).Scan(&requestedAt); err != nil {
		return "", fmt.Errorf("read run request: %w", err)
	}
	run.RequestedAt = time.Unix(requestedAt, 0)
	veto, hasVeto, err := lastServiceRun(ctx, tx, run.ServiceID, []agentwire.Kind{agentwire.KindDockerRollback}, "")
	if err != nil {
		return "", err
	}
	return deploy.JudgedByOf(run, reported, veto, hasVeto), nil
}

// NoteLateReport pose sur la version de ce run la raison d'un rapport
// arrivé après sa coupure, une fois : seulement une version en échec que le
// serveur a close lui-même (expirée, sans raison, ou coupée,
// action.ReasonTimeout). Une version close par l'agent, ou déjà notée, ne
// change pas.
func (db *DB) NoteLateReport(ctx context.Context, runID, reason string) (bool, error) {
	result, err := db.sql.ExecContext(ctx, `
		UPDATE service_releases SET reason = ? WHERE run_id = ? AND state = ? AND reason IN ('', ?)`,
		reason, runID, string(deploy.ReleaseFailed), action.ReasonTimeout)
	if err != nil {
		return false, fmt.Errorf("note late report: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("note late report: %w", err)
	}
	return changed > 0, nil
}

// imageDigestsText écrit les empreintes d'une version en JSON ; nul s'il n'y
// en a aucune.
func imageDigestsText(digests agentwire.ImageDigests) (sql.NullString, error) {
	if len(digests) == 0 {
		return sql.NullString{}, nil
	}
	encoded, err := json.Marshal(digests)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("encode image digests: %w", err)
	}
	return sql.NullString{String: string(encoded), Valid: true}, nil
}

// KeepAwaitingRelease garde la dernière version du service si elle attend
// une décision (R-VIE-4) : elle devient l'active, l'active d'avant passe
// superseded, d'un tenant. Rend son rang ; deploy.ErrNoDecisionAwaits si
// la dernière version n'attend rien.
func (db *DB) KeepAwaitingRelease(ctx context.Context, serviceID string, at time.Time) (int, error) {
	var number int
	err := db.inTx(ctx, "keep awaiting release", func(tx *sql.Tx) error {
		releases, err := listReleases(ctx, tx, serviceID)
		if err != nil {
			return err
		}
		if !deploy.DecisionAwaits(releases) {
			return deploy.ErrNoDecisionAwaits
		}
		number = releases[0].Number
		if _, err := tx.ExecContext(ctx, `UPDATE service_releases SET state = ? WHERE service_id = ? AND state = ?`,
			string(deploy.ReleaseSuperseded), serviceID, string(deploy.ReleaseActive)); err != nil {
			return fmt.Errorf("supersede active release: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE service_releases SET state = ?, settled_at = ? WHERE service_id = ? AND number = ?`,
			string(deploy.ReleaseActive), at.Unix(), serviceID, number); err != nil {
			return fmt.Errorf("keep release: %w", err)
		}
		return nil
	})
	return number, err
}

// ListServiceReleases rend les versions du service, du rang le plus haut au
// plus bas.
func (db *DB) ListServiceReleases(ctx context.Context, serviceID string) ([]deploy.Release, error) {
	return listReleases(ctx, db.sql, serviceID)
}

// GetServiceRelease rend la version de ce rang de ce service ;
// deploy.ErrReleaseNotFound sinon.
func (db *DB) GetServiceRelease(ctx context.Context, serviceID string, number int) (deploy.Release, error) {
	return getRelease(ctx, db.sql, serviceID, number)
}

func getRelease(ctx context.Context, q planQuerier, serviceID string, number int) (deploy.Release, error) {
	release, err := scanRelease(q.QueryRowContext(ctx, `
		SELECT `+releaseColumns+` FROM service_releases WHERE service_id = ? AND number = ?`, serviceID, number))
	if errors.Is(err, sql.ErrNoRows) {
		return deploy.Release{}, deploy.ErrReleaseNotFound
	}
	if err != nil {
		return deploy.Release{}, fmt.Errorf("get release: %w", err)
	}
	return release, nil
}

// FillReleaseFiles rend leur texte aux fichiers d'un instantané, relu par
// empreinte (fillFileContents).
func (db *DB) FillReleaseFiles(ctx context.Context, definition directory.ServiceDefinition) error {
	return db.inTx(ctx, "fill release files", func(tx *sql.Tx) error {
		return fillFileContents(ctx, tx, definition)
	})
}

// RenameServiceRelease change le nom de la version de ce rang de ce service,
// visée par le service et le rang, jamais par son nom ;
// deploy.ErrReleaseNotFound sinon.
func (db *DB) RenameServiceRelease(ctx context.Context, serviceID string, number int, label string) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE service_releases SET label = ? WHERE service_id = ? AND number = ?`,
		label, serviceID, number)
	if err != nil {
		return fmt.Errorf("rename release: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count renamed releases: %w", err)
	}
	if changed == 0 {
		return deploy.ErrReleaseNotFound
	}
	return nil
}

func listReleases(ctx context.Context, q querier, serviceID string) ([]deploy.Release, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT `+releaseColumns+` FROM service_releases WHERE service_id = ? ORDER BY number DESC`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list releases: %w", err)
	}
	return collect(rows, scanRelease)
}

// releaseColumns : ce que scanRelease lit d'une version, dans son ordre.
const releaseColumns = `service_id, number, label, state, snapshot, compose_sha256, image_digests, judged_by, reason, COALESCE(run_id, ''),
	actor_kind, actor_name, COALESCE(reverts_number, 0), pre_deploy_ran, requested_at, settled_at`

func scanRelease(row scanner) (deploy.Release, error) {
	var release deploy.Release
	var state, snapshot string
	var digests sql.NullString
	var requestedAt int64
	var settledAt sql.NullInt64
	err := row.Scan(&release.ServiceID, &release.Number, &release.Label, &state, &snapshot, &release.ComposeSHA256, &digests, &release.JudgedBy,
		&release.Reason, &release.RunID, &release.ActorKind, &release.ActorName, &release.RevertsNumber, &release.PreDeployRan, &requestedAt, &settledAt)
	if err != nil {
		return deploy.Release{}, err
	}
	if digests.Valid {
		if err := json.Unmarshal([]byte(digests.String), &release.ImageDigests); err != nil {
			return deploy.Release{}, fmt.Errorf("decode image digests: %w", err)
		}
	}
	release.State, release.Snapshot = deploy.ReleaseState(state), []byte(snapshot)
	release.RequestedAt, release.SettledAt = time.Unix(requestedAt, 0), timeOf(settledAt)
	return release, nil
}
