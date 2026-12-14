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
// la version release. Une version d'un modèle de livraison ne se réécrit pas :
// la même version déjà là, du même contenu, ne change rien ; avec un autre
// contenu, elle reste telle qu'elle est (catalog.Taken). Un modèle officiel
// entre toujours face à un import (R-D6-4) : il prend la place de l'import de
// même nom et de même version (catalog.Replaced) ; les autres versions
// importées de ce nom restent en base, écartées par ImportsSetAside.
func (db *DB) AddReleaseModel(ctx context.Context, model catalog.Model, release string, at time.Time) (catalog.Outcome, error) {
	outcome := catalog.Added
	err := db.inTx(ctx, "add catalog model", func(tx *sql.Tx) error {
		var source, digest string
		err := tx.QueryRowContext(ctx, `SELECT source, digest FROM catalog_models WHERE name = ? AND version = ?`,
			model.Name, model.Version).Scan(&source, &digest)
		switch {
		case err == nil && source == "release":
			outcome = catalog.Taken
			if digest == model.Digest {
				outcome = catalog.Unchanged
			}
			return nil
		case err == nil:
			outcome = catalog.Replaced
			if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_models WHERE name = ? AND version = ? AND source = 'import'`,
				model.Name, model.Version); err != nil {
				return err
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_models
			(name, version, source, source_ref, digest, title, summary, category, nature, needs_memory, needs_disk, fragment,
			 icon, icon_type, cover, cover_type, imported_at)
			VALUES (?, ?, 'release', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			model.Name, model.Version, release, model.Digest, model.Title, model.Summary, model.Category, model.Nature,
			nullableString(model.NeedsMemory), nullableString(model.NeedsDisk), model.Fragment,
			nullableImage(model.Icon), nullableImageType(model.Icon, model.IconType), nullableImage(model.Cover), nullableImageType(model.Cover, model.CoverType), at.Unix())
		return err
	})
	return outcome, err
}

// importSetAside est la seule définition du masque (R-D6-4, ARB-103) : une
// version importée dont le nom est devenu celui d'un modèle officiel. Elle
// reste en base, mais ne se liste ni ne s'installe : toute lecture du
// catalogue qui propose un modèle (T08-03, T08-04) l'écarte par
// « NOT (importSetAside) ». Le masque se dérive des lignes, sans colonne :
// un import n'entre jamais sous un nom officiel (judgeImported), donc un nom
// officiel suffit à dire qu'il est écarté. La garde
// TestR_D6_4_NoCatalogReadOffersAnImportSetAside nomme toute fonction ou
// constante qui cite catalog_models : une lecture nouvelle y entre après avoir
// posé « NOT (importSetAside) ».
const importSetAside = `source = 'import' AND name IN (SELECT name FROM catalog_models WHERE source = 'release')`

// ImportsSetAside dit les versions importées écartées par le masque.
func (db *DB) ImportsSetAside(ctx context.Context) ([]catalog.ModelRef, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT name, version FROM catalog_models WHERE `+importSetAside+`
		ORDER BY name, version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var setAside []catalog.ModelRef
	for rows.Next() {
		var ref catalog.ModelRef
		if err := rows.Scan(&ref.Name, &ref.Version); err != nil {
			return nil, err
		}
		setAside = append(setAside, ref)
	}
	return setAside, rows.Err()
}

const catalogModelColumns = `name, version, source, digest, title, summary, category, nature,
	COALESCE(needs_memory, ''), COALESCE(needs_disk, ''), fragment, icon IS NOT NULL`

// La dernière version montrée de chaque nom, les imports écartés mis de côté
// avant de prendre la plus haute (R-D6-4) : une version ne se réécrit pas.
// Toute lecture qui propose un modèle part de ces lignes.
const newestCatalogRows = ` FROM catalog_models AS model
	WHERE NOT (` + importSetAside + `)
	AND version = (SELECT MAX(version) FROM catalog_models WHERE name = model.name AND NOT (` + importSetAside + `))`

const newestCatalogModels = `SELECT ` + catalogModelColumns + newestCatalogRows

func scanCatalogModel(row scanner) (catalog.Model, error) {
	var model catalog.Model
	err := row.Scan(&model.Name, &model.Version, &model.Source, &model.Digest, &model.Title, &model.Summary,
		&model.Category, &model.Nature, &model.NeedsMemory, &model.NeedsDisk, &model.Fragment, &model.HasIcon)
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

// GetCatalogIcon rend l'icône de la dernière version montrée d'un modèle, avec
// son type exact ; catalog.ErrNotFound sans modèle de ce nom ou sans icône.
func (db *DB) GetCatalogIcon(ctx context.Context, name string) (image []byte, imageType string, err error) {
	row := db.sql.QueryRowContext(ctx, `SELECT icon, icon_type`+newestCatalogRows+` AND name = ? AND icon IS NOT NULL`, name)
	err = row.Scan(&image, &imageType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", catalog.ErrNotFound
	}
	return image, imageType, err
}

var _ catalog.ImportStore = (*DB)(nil)

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// JudgeImported dit ce que l'import du modèle donnerait : le nom d'un modèle
// officiel, d'une quelconque version, le ferme (R-D6-4) ; une version déjà
// importée, du même fichier, ne change rien ; une autre ligne de ce nom et de
// cette version reste telle qu'elle est.
func (db *DB) JudgeImported(ctx context.Context, model catalog.Model) (catalog.Outcome, error) {
	return judgeImported(ctx, db.sql, model)
}

func judgeImported(ctx context.Context, query rowQuerier, model catalog.Model) (catalog.Outcome, error) {
	var official int
	err := query.QueryRowContext(ctx, `SELECT 1 FROM catalog_models WHERE name = ? AND source = 'release' LIMIT 1`, model.Name).Scan(&official)
	if err == nil {
		return catalog.Official, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return catalog.Added, err
	}
	var digest string
	err = query.QueryRowContext(ctx, `SELECT digest FROM catalog_models WHERE name = ? AND version = ?`, model.Name, model.Version).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.Added, nil
	}
	if err != nil {
		return catalog.Added, err
	}
	if digest == model.Digest {
		return catalog.Unchanged, nil
	}
	return catalog.Taken, nil
}

// AddImportedModel range une version d'un modèle apporté par une personne,
// source « import », avec ses images : des PNG que la lecture de l'import a
// jugés.
func (db *DB) AddImportedModel(ctx context.Context, model catalog.Model, at time.Time) (catalog.Outcome, error) {
	outcome := catalog.Added
	err := db.inTx(ctx, "add imported catalog model", func(tx *sql.Tx) error {
		var err error
		outcome, err = judgeImported(ctx, tx, model)
		if err != nil || outcome != catalog.Added {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_models
			(name, version, source, source_ref, digest, title, summary, category, nature, needs_memory, needs_disk, fragment,
			 icon, icon_type, cover, cover_type, imported_at)
			VALUES (?, ?, 'import', NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			model.Name, model.Version, model.Digest, model.Title, model.Summary, model.Category, model.Nature,
			nullableString(model.NeedsMemory), nullableString(model.NeedsDisk), model.Fragment,
			nullableImage(model.Icon), nullableImageType(model.Icon, model.IconType), nullableImage(model.Cover), nullableImageType(model.Cover, model.CoverType), at.Unix())
		return err
	})
	return outcome, err
}

// nullableImage : une image absente reste nulle en base.
func nullableImage(image []byte) any {
	if image == nil {
		return nil
	}
	return image
}

// nullableImageType : le type exact de l'image, nul sans image.
func nullableImageType(image []byte, imageType string) any {
	if image == nil {
		return nil
	}
	return imageType
}
