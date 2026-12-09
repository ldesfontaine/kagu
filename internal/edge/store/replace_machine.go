package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// ReplaceMachine passe sur by les services déclarés de lost, puis ce qui les
// sauvegarde chez une destination externe : le dépôt de lost chez chacune
// (external_sources), à remettre à disposition de by, et les lignes du plan dont
// lost était la source. Le dépôt garde son chemin et son mot de passe : c'est
// lui qui porte les instantanés à restaurer ; ses secrets, scellés pour leur
// ligne (destination, machine), sont rescellés pour la nouvelle. by ne doit avoir ni service ni
// dépôt externe : il reprend ceux de lost tels quels.
func (db *DB) ReplaceMachine(ctx context.Context, lostID, byID string, at time.Time) (int, error) {
	moved := 0
	err := db.inTx(ctx, "replace machine", func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM declared_services WHERE machine_id = ?)
				OR EXISTS (SELECT 1 FROM external_sources WHERE machine_id = ?)`, byID, byID).Scan(&taken); err != nil {
			return fmt.Errorf("read the replacing machine: %w", err)
		}
		if taken {
			return directory.ErrReplaceByTaken
		}
		result, err := tx.ExecContext(ctx, `UPDATE declared_services SET machine_id = ?, updated_at = ? WHERE machine_id = ?`,
			byID, at.Unix(), lostID)
		if err != nil {
			return fmt.Errorf("move declared services: %w", err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		moved = int(count)
		if err := db.moveExternalSources(ctx, tx, lostID, byID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE restic_backups SET source_machine_id = ? WHERE source_machine_id = ? AND destination_id IS NOT NULL`,
			byID, lostID); err != nil {
			return fmt.Errorf("move external backups: %w", err)
		}
		return nil
	})
	return moved, err
}

// moveExternalSources passe sur by les dépôts de lost chez chaque destination.
// Les secrets se rouvrent sous la ligne de lost et se rescellent sous celle de
// by, dans la transaction : un secret déplacé sans eux ne se rouvrirait plus.
func (db *DB) moveExternalSources(ctx context.Context, tx *sql.Tx, lostID, byID string) error {
	columns := []string{"access_key", "secret_key", "repo_password"}
	rows, err := tx.QueryContext(ctx, `SELECT destination_id, access_key, secret_key, repo_password FROM external_sources WHERE machine_id = ?`, lostID)
	if err != nil {
		return fmt.Errorf("read external sources: %w", err)
	}
	type movedSource struct {
		destinationID string
		sealed        [3]string
	}
	var moved []movedSource
	for rows.Next() {
		var source movedSource
		if err := rows.Scan(&source.destinationID, &source.sealed[0], &source.sealed[1], &source.sealed[2]); err != nil {
			_ = rows.Close()
			return err
		}
		moved = append(moved, source)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("read external sources: %w", err)
	}
	for _, source := range moved {
		var resealed [3]string
		for index, column := range columns {
			plaintext, err := db.openSecret(source.sealed[index], externalSourceScope(column, source.destinationID, lostID))
			if err != nil {
				return err
			}
			if resealed[index], err = db.sealSecret(plaintext, externalSourceScope(column, source.destinationID, byID)); err != nil {
				return fmt.Errorf("seal external %s: %w", column, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE external_sources SET machine_id = ?, access_key = ?, secret_key = ?, repo_password = ?, provisioned_at = NULL
			WHERE destination_id = ? AND machine_id = ?`,
			byID, resealed[0], resealed[1], resealed[2], source.destinationID, lostID); err != nil {
			return fmt.Errorf("move external source: %w", err)
		}
	}
	return nil
}
