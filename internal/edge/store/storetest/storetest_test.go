package storetest

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	_ "modernc.org/sqlite"
)

// schemaOf lit ce qui définit la base : ses objets et les migrations notées.
func schemaOf(t *testing.T, dir string) []string {
	t.Helper()
	handle, err := sql.Open("sqlite", "file:"+filepath.Join(dir, brand.DatabaseFile)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	var lines []string
	for _, query := range []string{
		`SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`,
		`SELECT 'migration ' || version FROM schema_migrations ORDER BY version`,
	} {
		rows, err := handle.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return lines
}

// R-FLAKY-SERVER-DELAI : la base copiée d'un modèle migré une fois est la
// même que celle que toutes les migrations viennent de jouer.
func TestR_FLAKY_SERVER_DELAI_ACopiedBaseIsTheFreshlyMigratedOne(t *testing.T) {
	copied := t.TempDir()
	copiedRoot, err := os.OpenRoot(copied)
	if err != nil {
		t.Fatal(err)
	}
	defer copiedRoot.Close()
	if err := copyMigratedState(copiedRoot); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(copiedRoot.FS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != brand.DatabaseFile {
			t.Errorf("unexpected file in the copied state: %s", entry.Name())
		}
	}
	fresh := t.TempDir()
	root, err := os.OpenRoot(fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	db, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	want, got := schemaOf(t, fresh), schemaOf(t, copied)
	if len(want) < 10 {
		t.Fatalf("the fresh base looks empty: %d lines", len(want))
	}
	if !slices.Equal(want, got) {
		t.Fatalf("the copied base differs from the freshly migrated one")
	}
}
