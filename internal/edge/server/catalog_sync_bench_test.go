package server

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// catalogDB est une base neuve et une seconde connexion pour y lire, ou y
// poser, ce que le store n'expose pas encore.
type catalogDB struct {
	*store.DB
	raw *sql.DB
}

func openCatalogDB(t *testing.T) *catalogDB {
	t.Helper()
	root, db := storetest.OpenWithStateDir(t)
	raw, err := sql.Open("sqlite", filepath.Join(root.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return &catalogDB{DB: db, raw: raw}
}

// catalogRow est une ligne de catalog_models, telle que les tests la lisent.
type catalogRow struct {
	Name      string
	Version   int
	Source    string
	SourceRef string
	Digest    string
	Title     string
	Category  string
	Nature    string
	Fragment  string
}

// syncCatalog relit la bibliothèque comme le fait serve.
func syncCatalog(t *testing.T, db *catalogDB, library *release.Library) (catalog.Report, error) {
	t.Helper()
	service := catalog.New(library, db.DB, manifest.CatalogRules(), slog.New(slog.DiscardHandler))
	return service.Sync(context.Background())
}

// catalogRows lit catalog_models, triées par nom puis version.
func catalogRows(t *testing.T, db *catalogDB) []catalogRow {
	t.Helper()
	rows, err := db.raw.Query(`SELECT name, version, source, COALESCE(source_ref, ''), digest, title, category, nature, fragment
		FROM catalog_models ORDER BY name, version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var all []catalogRow
	for rows.Next() {
		var row catalogRow
		if err := rows.Scan(&row.Name, &row.Version, &row.Source, &row.SourceRef, &row.Digest, &row.Title, &row.Category, &row.Nature, &row.Fragment); err != nil {
			t.Fatal(err)
		}
		all = append(all, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// importedRow pose une ligne source « import » (T08-05 l'écrira) de source_ref ref.
func importedRow(t *testing.T, db *catalogDB, name string, version int, ref string) {
	t.Helper()
	if _, err := db.raw.Exec(`INSERT INTO catalog_models (name, version, source, source_ref, digest, title, summary, category, nature, fragment, imported_at)
		VALUES (?, ?, 'import', ?, 'sha256:aa', 'Mine', '', 'security', 'application', 'x', 1)`, name, version, ref); err != nil {
		t.Fatal(err)
	}
}
