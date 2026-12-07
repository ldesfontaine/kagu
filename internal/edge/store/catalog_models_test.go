package store

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/migrations"
)

// Les tests de T08-02 sur la table `catalog_models` (D6 §5, PREP-T08-02.md §5) :
// le schéma seul. Les gestes qui la remplissent (serve relit la bibliothèque)
// ont leurs tests dans internal/edge/server (catalog_sync_test.go).

// migratedFully joue toutes les migrations sur une base neuve.
func migratedFully(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := db.apply(ctx, name, migrationVersion(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return db
}

func catalogColumns(t *testing.T, db *DB) (columns []string, primary map[int]string) {
	t.Helper()
	rows, err := db.sql.Query(`SELECT name, pk FROM pragma_table_info('catalog_models')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	primary = map[int]string{}
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
		if pk > 0 {
			primary[pk] = name
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return columns, primary
}

// D6 §5 : les colonnes de la table, et la clé (nom, version du modèle).
func TestR_D6_4_CatalogModelsHasTheColumnsOfThePlan(t *testing.T) {
	columns, primary := catalogColumns(t, migratedFully(t))
	want := []string{
		"name", "version", "source", "source_ref", "digest", "title", "summary", "category", "nature",
		"needs_memory", "needs_disk", "fragment", "icon", "icon_type", "cover", "cover_type", "imported_at",
	}
	slices.Sort(columns)
	slices.Sort(want)
	if !slices.Equal(columns, want) {
		t.Fatalf("catalog_models columns = %v, want %v", columns, want)
	}
	if primary[1] != "name" || primary[2] != "version" || len(primary) != 2 {
		t.Fatalf("primary key = %v, want (name, version)", primary)
	}
}

const catalogInsert = `INSERT INTO catalog_models (name, version, source, digest, title, summary, category, nature, fragment, imported_at)
	VALUES (?, ?, ?, 'sha256:aa', 'Demo', 'Un modèle.', 'security', 'application', 'units: []', 1)`

func TestR_D6_4_CatalogModelsSourceIsReleaseOrImport(t *testing.T) {
	db := migratedFully(t)
	exec(t, db, catalogInsert, "demo", 1, "release")
	exec(t, db, catalogInsert, "mine", 1, "import")
	for _, source := range []string{"official", "", "Release", "release "} {
		if _, err := db.sql.Exec(catalogInsert, "other", 1, source); err == nil {
			t.Errorf("source %q accepted: the CHECK is open", source)
		}
	}
	if _, err := db.sql.Exec(`INSERT INTO catalog_models (name, version, source, digest, title, summary, category, nature, fragment, imported_at)
		VALUES ('nosource', 1, NULL, 'sha256:aa', 'Demo', '', 'security', 'application', '', 1)`); err == nil {
		t.Error("a NULL source is accepted")
	}
}

// La clé est (nom, version) : une version d'un modèle n'existe qu'une fois,
// quelle qu'en soit la source (R-D6-13 : un modèle importé ne prend pas le
// nom d'un officiel ; la base le dit aussi pour une même version).
func TestR_D6_4_CatalogModelsKeepsOneRowPerNameAndVersion(t *testing.T) {
	db := migratedFully(t)
	exec(t, db, catalogInsert, "demo", 1, "release")
	exec(t, db, catalogInsert, "demo", 2, "release") // une autre version du modèle : une autre ligne
	if _, err := db.sql.Exec(catalogInsert, "demo", 1, "release"); err == nil {
		t.Error("the same (name, version) twice from a release")
	}
	if _, err := db.sql.Exec(catalogInsert, "demo", 1, "import"); err == nil {
		t.Error("the same (name, version) from an import next to a release")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM catalog_models WHERE name = 'demo'`); n != 2 {
		t.Fatalf("rows for demo = %d, want 2", n)
	}
}

// Les colonnes facultatives le restent : un modèle sans icône ni aperçu
// (R-D6-15 vient plus tard), sans besoin déclaré.
func TestR_D6_4_CatalogModelsIconCoverAndNeedsAreOptional(t *testing.T) {
	db := migratedFully(t)
	exec(t, db, catalogInsert, "demo", 1, "release")
	var icon, cover, iconType, coverType, memory, disk, ref any
	if err := db.sql.QueryRow(`SELECT icon, cover, icon_type, cover_type, needs_memory, needs_disk, source_ref FROM catalog_models`).
		Scan(&icon, &cover, &iconType, &coverType, &memory, &disk, &ref); err != nil {
		t.Fatal(err)
	}
	// Une icône et un aperçu s'y rangent en octets.
	exec(t, db, `UPDATE catalog_models SET icon = x'89504e47', icon_type = 'image/png', cover = x'ffd8ff', cover_type = 'image/jpeg'`)
}

// Une logique, une définition : la table ne recopie pas la liste des
// catégories (R-D6-12 : `directory.Categories()` est la seule). Une catégorie
// que le Go ne connaît pas se refuse à la lecture du modèle, pas par un CHECK
// qu'il faudrait tenir à deux endroits.
func TestR_D6_4_CatalogModelsDoesNotRepeatTheListOfCategories(t *testing.T) {
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range files {
		content, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "catalog_models") || !regexp.MustCompile(`CREATE TABLE\s+catalog_models`).Match(content) {
			continue
		}
		found++
		for _, category := range []string{"security", "files", "tools", "web", "application", "storage", "media"} {
			if regexp.MustCompile(`(?i)CHECK[^;]*'` + category + `'`).Match(content) {
				t.Errorf("%s repeats the category %q in a CHECK", file.Name(), category)
			}
		}
	}
	if found != 1 {
		t.Fatalf("%d migrations create catalog_models, want exactly one", found)
	}
}

// Une base d'avant la migration monte sans toucher à ce qu'elle porte : la
// migration n'ajoute que la table.
func TestR_D6_4_TheCatalogMigrationOnlyAddsTheTable(t *testing.T) {
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	var catalogMigration string
	for _, name := range names {
		content, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`CREATE TABLE\s+catalog_models`).Match(content) {
			catalogMigration = name // celles d'après ne se jouent pas : on ne monte que jusqu'à la veille
			break
		}
		if err := db.apply(ctx, name, migrationVersion(name)); err != nil {
			t.Fatal(err)
		}
	}
	if catalogMigration == "" {
		t.Fatal("no migration creates catalog_models")
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	before := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`)
	if err := db.apply(ctx, catalogMigration, migrationVersion(catalogMigration)); err != nil {
		t.Fatal(err)
	}
	if after := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`); after != before+1 {
		t.Fatalf("tables %d -> %d: the migration must add exactly catalog_models", before, after)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM machines`); n != 1 {
		t.Fatalf("machines = %d after the migration", n)
	}
}
