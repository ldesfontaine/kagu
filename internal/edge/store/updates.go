package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/update"
)

const imageCheckColumns = `machine_id, image, checked_at, outcome, local_digest, remote_digest, newer_tag, newer_digest, kind`

// ApplyImageChecks écrase le constat de chaque (machine, image), en une
// transaction.
func (db *DB) ApplyImageChecks(ctx context.Context, checks []update.Check) error {
	return db.inTx(ctx, "apply image checks", func(tx *sql.Tx) error {
		for _, check := range checks {
			_, err := tx.ExecContext(ctx, `
			INSERT INTO image_checks (`+imageCheckColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (machine_id, image) DO UPDATE SET
				checked_at = excluded.checked_at, outcome = excluded.outcome,
				local_digest = excluded.local_digest, remote_digest = excluded.remote_digest,
				newer_tag = excluded.newer_tag, newer_digest = excluded.newer_digest, kind = excluded.kind`,
				check.MachineID, check.Image, check.CheckedAt.Unix(), string(check.Outcome),
				check.LocalDigest, check.RemoteDigest, check.NewerTag, check.NewerDigest, string(check.Kind))
			if err != nil {
				return fmt.Errorf("upsert image check %s: %w", check.Image, err)
			}
		}
		return nil
	})
}

// ListImageChecks rend les constats d'une machine, ou de toutes si
// machineID est vide.
func (db *DB) ListImageChecks(ctx context.Context, machineID string) ([]update.Check, error) {
	query := `SELECT ` + imageCheckColumns + ` FROM image_checks`
	var args []any
	if machineID != "" {
		query += ` WHERE machine_id = ?`
		args = append(args, machineID)
	}
	rows, err := db.sql.QueryContext(ctx, query+` ORDER BY machine_id, image`, args...)
	if err != nil {
		return nil, fmt.Errorf("list image checks: %w", err)
	}
	return collect(rows, scanImageCheck)
}

func scanImageCheck(row scanner) (update.Check, error) {
	var check update.Check
	var checkedAt int64
	var outcome, kind string
	if err := row.Scan(&check.MachineID, &check.Image, &checkedAt, &outcome, &check.LocalDigest, &check.RemoteDigest, &check.NewerTag, &check.NewerDigest, &kind); err != nil {
		return update.Check{}, err
	}
	check.CheckedAt = time.Unix(checkedAt, 0).UTC()
	check.Outcome, check.Kind = update.Outcome(outcome), update.Kind(kind)
	return check, nil
}

// CountContainerUpdates compte les conteneurs vivants dont l'image a un
// constat plus récent (update.Check.HasUpdate : un type posé) et dont
// l'unité veut le voir ; sans unité, la fiche suit « watch ».
func (db *DB) CountContainerUpdates(ctx context.Context) (int, error) {
	var count int
	err := db.sql.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM containers c
		JOIN image_checks ic ON ic.machine_id = c.machine_id AND ic.image = c.image
		WHERE c.archived_at IS NULL AND ic.kind != ''
		AND COALESCE((SELECT u.update_policy FROM service_units u WHERE u.id = c.unit_id), 'watch') = 'watch'`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count container updates: %w", err)
	}
	return count, nil
}

func (db *DB) PurgeImageChecks(ctx context.Context, before time.Time) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM image_checks WHERE checked_at < ?`, before.Unix()); err != nil {
		return fmt.Errorf("purge image checks: %w", err)
	}
	return nil
}

// SetUnitUpdatePolicy écrit la politique de mise à jour d'une unité de
// l'annuaire ; tous ses conteneurs la lisent.
func (db *DB) SetUnitUpdatePolicy(ctx context.Context, unitID string, policy container.UpdatePolicy) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE service_units SET update_policy = ? WHERE id = ?`, string(policy), unitID)
	if err != nil {
		return fmt.Errorf("set update policy of unit %s: %w", unitID, err)
	}
	return notFoundIfNoRow(result, directory.ErrUnitNotFound)
}

// SetUnitImage écrit la version et l'empreinte déclarées d'une unité et date
// la modification de son service, dans la même transaction ; rien d'autre ne
// change. ErrUnitNotFound si l'unité n'existe plus.
func (db *DB) SetUnitImage(ctx context.Context, image container.UnitImage, at time.Time) error {
	return db.inTx(ctx, "set unit image", func(tx *sql.Tx) error {
		return writeUnitImages(ctx, tx, []container.UnitImage{image}, at)
	})
}

// writeUnitImages écrit la version et l'empreinte de chaque unité et date son
// service : la seule écriture d'une image d'unité, celle d'un ordre
// (InsertServiceRun) comme celle d'une remise (SetUnitImage).
func writeUnitImages(ctx context.Context, tx *sql.Tx, images []container.UnitImage, at time.Time) error {
	for _, image := range images {
		result, err := tx.ExecContext(ctx, `UPDATE service_units SET version = ?, digest = ? WHERE id = ?`, image.Version, image.Digest, image.UnitID)
		if err != nil {
			return fmt.Errorf("set image of unit %s: %w", image.UnitID, err)
		}
		if err := notFoundIfNoRow(result, directory.ErrUnitNotFound); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE declared_services SET updated_at = ? WHERE id = (SELECT service_id FROM service_units WHERE id = ?)`, at.Unix(), image.UnitID)
		if err != nil {
			return fmt.Errorf("date the service of unit %s: %w", image.UnitID, err)
		}
	}
	return nil
}
