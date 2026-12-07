package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

const catalogModelColumns = `name, version, source, digest, title, summary, category, nature,
	COALESCE(needs_memory, ''), COALESCE(needs_disk, ''), fragment`

// La dernière version de chaque nom : une version d'un modèle ne se réécrit
// pas, la plus haute est celle qu'on montre.
const newestCatalogModels = `SELECT ` + catalogModelColumns + ` FROM catalog_models AS model
	WHERE version = (SELECT MAX(version) FROM catalog_models WHERE name = model.name)`

func scanCatalogModel(row scanner) (catalog.Model, error) {
	var model catalog.Model
	err := row.Scan(&model.Name, &model.Version, &model.Source, &model.Digest, &model.Title, &model.Summary,
		&model.Category, &model.Nature, &model.NeedsMemory, &model.NeedsDisk, &model.Fragment)
	return model, err
}

// ListCatalogModels rend la dernière version de chaque modèle, par nom.
func (db *DB) ListCatalogModels(ctx context.Context) ([]catalog.Model, error) {
	rows, err := db.sql.QueryContext(ctx, newestCatalogModels+` ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list catalog models: %w", err)
	}
	return collect(rows, scanCatalogModel)
}

// GetCatalogModel rend la dernière version d'un modèle ; catalog.ErrNotFound
// si le nom n'y est pas.
func (db *DB) GetCatalogModel(ctx context.Context, name string) (catalog.Model, error) {
	model, err := scanCatalogModel(db.sql.QueryRowContext(ctx, newestCatalogModels+` AND name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.Model{}, catalog.ErrNotFound
	}
	return model, err
}
