package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// migrationActor : l'auteur des versions que la 069 écrit.
var migrationActor = audit.Rule("migration")

// openActiveReleases est la suite de la 069, après son SQL : chaque service
// géré reçoit sa version 1, active, instantané de la déclaration
// d'aujourd'hui (deploy.SnapshotOf), que rien n'a jugée. Aucun run ne la
// porte, aucune empreinte de fichier envoyé n'est connue.
func openActiveReleases(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM declared_services WHERE mode = ? ORDER BY id`, string(directory.ModeManaged))
	if err != nil {
		return fmt.Errorf("list managed services: %w", err)
	}
	serviceIDs, err := collect(rows, scanString)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, serviceID := range serviceIDs {
		service, err := getDeclaredService(ctx, tx, serviceID)
		if err != nil {
			return fmt.Errorf("read managed service: %w", err)
		}
		snapshot, err := deploy.SnapshotOf(service)
		if err != nil {
			return err
		}
		id, err := ident.New()
		if err != nil {
			return fmt.Errorf("generate release id: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO service_releases (id, service_id, number, state, snapshot, judged_by, actor_kind, actor_name, requested_at, settled_at)
			VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
			id, serviceID, string(deploy.ReleaseActive), string(snapshot), deploy.JudgedByNone,
			string(migrationActor.Kind), migrationActor.Name, now, now)
		if err != nil {
			return fmt.Errorf("write first release: %w", err)
		}
	}
	return nil
}
