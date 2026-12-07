package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
)

var _ catalog.Store = (*DB)(nil)

// AddReleaseModel range une version d'un modèle venue de l'archive signée de
// la version release. Une version d'un modèle ne se réécrit pas : la même
// version déjà là, du même contenu et de la même source, ne change rien ;
// toute autre ligne de ce nom et de cette version reste telle qu'elle est
// (catalog.Taken), qu'elle vienne d'une autre livraison ou d'un import.
func (db *DB) AddReleaseModel(ctx context.Context, model catalog.Model, release string, at time.Time) (catalog.Outcome, error) {
	outcome := catalog.Added
	err := db.inTx(ctx, "add catalog model", func(tx *sql.Tx) error {
		var source, digest string
		err := tx.QueryRowContext(ctx, `SELECT source, digest FROM catalog_models WHERE name = ? AND version = ?`,
			model.Name, model.Version).Scan(&source, &digest)
		if err == nil {
			outcome = catalog.Taken
			if source == "release" && digest == model.Digest {
				outcome = catalog.Unchanged
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// icon, icon_type, cover et cover_type restent nuls : l'icône et
		// l'aperçu d'un modèle viennent avec R-D6-15.
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_models
			(name, version, source, source_ref, digest, title, summary, category, nature, needs_memory, needs_disk, fragment,
			 icon, icon_type, cover, cover_type, imported_at)
			VALUES (?, ?, 'release', ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, NULL, NULL, ?)`,
			model.Name, model.Version, release, model.Digest, model.Title, model.Summary, model.Category, model.Nature,
			nullableString(model.NeedsMemory), nullableString(model.NeedsDisk), model.Fragment, at.Unix())
		return err
	})
	return outcome, err
}
