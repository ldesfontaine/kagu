package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

// runSubjectPrefix : les étapes d'un run vivent sous « run:<id> » dans
// gesture_steps.
const runSubjectPrefix = "run:"

func runSubject(runID string) string {
	return runSubjectPrefix + runID
}

// replaceSteps écrit le parcours d'un sujet à la place du précédent : chaque
// rapport le rend entier, sa position est son rang. Un parcours vide ne
// touche à rien. source_addr reste nul : un run arrive par le flux de son
// agent, pas d'une adresse à garder.
func replaceSteps(ctx context.Context, tx execer, subject string, steps []step.Step) error {
	if len(steps) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gesture_steps WHERE subject = ?`, subject); err != nil {
		return fmt.Errorf("clear gesture steps: %w", err)
	}
	for position, reported := range steps {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO gesture_steps (subject, position, key, state, detail, at, source_addr)
			VALUES (?, ?, ?, ?, ?, ?, NULL)`,
			subject, position, string(reported.Key), string(reported.State), reported.Detail, reported.At.Unix())
		if err != nil {
			return fmt.Errorf("insert gesture step: %w", err)
		}
	}
	return nil
}

// readSteps rend le parcours d'un sujet dans l'ordre de position ; vide, jamais
// nil, s'il n'a rien rapporté.
func readSteps(ctx context.Context, q querier, subject string) ([]step.Step, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT key, state, detail, at FROM gesture_steps WHERE subject = ? ORDER BY position`, subject)
	if err != nil {
		return nil, fmt.Errorf("list gesture steps: %w", err)
	}
	return collect(rows, scanStep)
}

func scanStep(row scanner) (step.Step, error) {
	var reported step.Step
	var at int64
	if err := row.Scan(&reported.Key, &reported.State, &reported.Detail, &at); err != nil {
		return step.Step{}, err
	}
	reported.At = time.Unix(at, 0)
	return reported, nil
}

// enrollmentSubjectPrefix : l'arrivée d'une machine vit sous
// « enrollment:<id du jeton> » (B1 §5), avant qu'elle ait une fiche.
const enrollmentSubjectPrefix = "enrollment:"

func enrollmentSubject(tokenID string) string {
	return enrollmentSubjectPrefix + tokenID
}

// ReplaceEnrollmentSteps écrit le parcours que join rapporte pour un jeton, à
// la place du précédent.
func (db *DB) ReplaceEnrollmentSteps(ctx context.Context, tokenID string, steps []step.Step) error {
	return db.inTx(ctx, "enrollment steps", func(tx *sql.Tx) error {
		return replaceSteps(ctx, tx, enrollmentSubject(tokenID), steps)
	})
}

// AppendEnrollmentStep ajoute une étape à la fin du parcours d'un jeton,
// sans toucher aux autres : un enrôlement refusé s'écrit à la suite de ce
// que la machine servie a coché.
func (db *DB) AppendEnrollmentStep(ctx context.Context, tokenID string, reported step.Step) error {
	if err := appendStep(ctx, db.sql, enrollmentSubject(tokenID), reported, ""); err != nil {
		return fmt.Errorf("append enrollment step: %w", err)
	}
	return nil
}

// appendStep ajoute une étape à la fin du parcours d'un sujet ; runID vide
// s'écrit NULL.
func appendStep(ctx context.Context, tx execer, subject string, reported step.Step, runID string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO gesture_steps (subject, position, key, state, detail, at, source_addr, run_id)
		SELECT ?, COALESCE(MAX(position) + 1, 0), ?, ?, ?, ?, NULL, ? FROM gesture_steps WHERE subject = ?`,
		subject, string(reported.Key), string(reported.State), reported.Detail, reported.At.Unix(), nullableString(runID), subject)
	return err
}

// EnrollmentSteps rend le parcours d'un jeton ; vide s'il n'a rien rapporté.
func (db *DB) EnrollmentSteps(ctx context.Context, tokenID string) ([]step.Step, error) {
	return readSteps(ctx, db.sql, enrollmentSubject(tokenID))
}

// chainSubjectPrefix : les maillons d'un enchaînement d'ordres (action.Chain)
// vivent sous « chain:<sujet> » : un sujet donné par l'appelant ne touche ni
// au parcours d'un run ni à celui d'un jeton. La purge des runs les efface
// (PurgeRuns).
const chainSubjectPrefix = "chain:"

func chainSubject(subject string) string {
	return chainSubjectPrefix + subject
}

// ChainSteps rend les maillons d'un enchaînement dans l'ordre où ils sont
// partis, chacun avec son run ; vide s'il n'a pas commencé.
func (db *DB) ChainSteps(ctx context.Context, subject string) ([]action.LinkStep, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT key, state, run_id, detail, at FROM gesture_steps WHERE subject = ? ORDER BY position`, chainSubject(subject))
	if err != nil {
		return nil, fmt.Errorf("list chain steps: %w", err)
	}
	return collect(rows, scanLinkStep)
}

// ChainStepsOfRun rend les maillons de l'enchaînement dont ce run est un
// maillon, dans l'ordre où ils sont partis ; vide s'il n'est d'aucun.
func (db *DB) ChainStepsOfRun(ctx context.Context, runID string) ([]action.LinkStep, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT key, state, run_id, detail, at FROM gesture_steps
		WHERE subject = (SELECT subject FROM gesture_steps WHERE run_id = ? AND substr(subject, 1, ?) = ? LIMIT 1)
		ORDER BY position`, runID, len(chainSubjectPrefix), chainSubjectPrefix)
	if err != nil {
		return nil, fmt.Errorf("list chain steps of run: %w", err)
	}
	return collect(rows, scanLinkStep)
}

func scanLinkStep(row scanner) (action.LinkStep, error) {
	var link action.LinkStep
	var runID sql.NullString
	var detail string
	var at int64
	if err := row.Scan(&link.Key, &link.State, &runID, &detail, &at); err != nil {
		return action.LinkStep{}, err
	}
	link.RunID = runID.String
	link.Refusal, link.Names = action.ReadDetail(detail)
	link.At = time.Unix(at, 0)
	return link, nil
}

// SetChainStep écrit l'étape d'un maillon : elle remplace celle de même clé,
// ou s'ajoute à la fin du parcours. Le run d'un maillon est un fait du
// serveur, il va dans run_id (NULL quand il est vide) ; le détail ne garde que
// le refus d'un envoi (LinkStep.Detail), vide sinon.
func (db *DB) SetChainStep(ctx context.Context, subject string, link action.LinkStep) error {
	return db.inTx(ctx, "chain step", func(tx *sql.Tx) error {
		updated, err := tx.ExecContext(ctx, `
			UPDATE gesture_steps SET state = ?, run_id = ?, detail = ?, at = ? WHERE subject = ? AND key = ?`,
			string(link.State), nullableString(link.RunID), link.Detail(), link.At.Unix(), chainSubject(subject), string(link.Key))
		if err != nil {
			return fmt.Errorf("update chain step: %w", err)
		}
		if count, err := updated.RowsAffected(); err != nil || count > 0 {
			return err
		}
		written := step.Step{Key: link.Key, State: link.State, Detail: link.Detail(), At: link.At}
		if err := appendStep(ctx, tx, chainSubject(subject), written, link.RunID); err != nil {
			return fmt.Errorf("append chain step: %w", err)
		}
		return nil
	})
}
