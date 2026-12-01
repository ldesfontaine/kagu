package store

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// unitDataMountsSuffix : le test trouve la migration de T06-10 par son
// sujet, celui que le ticket nomme ; son numéro (072) peut bouger au train.
const unitDataMountsSuffix = "_unit_data_mounts.sql"

// migrateBeforeDataMounts joue les migrations d'avant celle des dossiers,
// pose trois unités telles qu'une base en marche les porte, puis joue la
// migration.
func migrateBeforeDataMounts(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, name := range names {
		if strings.HasSuffix(name, unitDataMountsSuffix) {
			target = name
		}
	}
	if target == "" {
		t.Fatal("no migrations/0xx" + unitDataMountsSuffix)
	}
	targetVersion := migrationVersion(target)
	for _, name := range names {
		if version := migrationVersion(name); version < targetVersion {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'm1', 'blog', '', 'application', 'compose', 'blog', 'operator', 1, 1)`)
	// Une unité à dossier, une sans, et une d'avant dont le nom a une
	// majuscule et un point : son dossier reste ./data/App.v2.
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version, ports, data_path, position)
		VALUES ('unt_app', 'svc_a', 'app', 'container', 'ghost', '5.96.0', '["8080:2368"]', '/var/lib/ghost/content', 0),
		       ('unt_db', 'svc_a', 'db', 'container', 'mysql', '8.4.2', '[]', '', 1),
		       ('unt_old', 'svc_a', 'App.v2', 'container', 'nginx', '1.27.0', '[]', '/usr/share/nginx/html', 2)`)
	if err := db.apply(ctx, target, targetVersion); err != nil {
		t.Fatalf("the migration fails on a base with units: %v", err)
	}
	return db
}

type migratedMount struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  string `json:"dir"`
}

func mountsOfUnit(t *testing.T, db *DB, id string) []migratedMount {
	t.Helper()
	var mounts []migratedMount
	raw := text(t, db, `SELECT data_mounts FROM service_units WHERE id = ?`, id)
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&mounts); err != nil {
		t.Fatalf("%s: data_mounts %q: %v", id, raw, err)
	}
	return mounts
}

// R-VIE-7 : data_path devient un montage, dont le dir est le nom de
// l'unité tel quel (majuscule et point compris) : aucun dossier en place ne
// bouge. Une unité sans dossier a une liste vide, jamais NULL.
func TestR_VIE_7_TheMigrationKeepsEachFolderInPlace(t *testing.T) {
	db := migrateBeforeDataMounts(t)
	mountName := regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	for id, want := range map[string]migratedMount{
		"unt_app": {Path: "/var/lib/ghost/content", Dir: "app"},
		"unt_old": {Path: "/usr/share/nginx/html", Dir: "App.v2"},
	} {
		mounts := mountsOfUnit(t, db, id)
		if len(mounts) != 1 || mounts[0].Path != want.Path || mounts[0].Dir != want.Dir {
			t.Errorf("%s: %+v, want one mount %+v", id, mounts, want)
			continue
		}
		// Le nom du dossier recopié suit la forme d'un nom de dossier ; c'est
		// celui qu'un data_path seul donne (directory.DataPathMount).
		if !mountName.MatchString(mounts[0].Name) || mounts[0].Name != directory.DataPathMount {
			t.Errorf("%s: mount name %q", id, mounts[0].Name)
		}
	}
	if mounts := mountsOfUnit(t, db, "unt_db"); len(mounts) != 0 {
		t.Errorf("a unit without folder: %+v", mounts)
	}
	// Ce qui était là ne bouge pas ; data_path, recopiée, est partie.
	if got := text(t, db, `SELECT name || ' ' || ports FROM service_units WHERE id = 'unt_app'`); got != `app ["8080:2368"]` {
		t.Errorf("name and ports: %q", got)
	}
	if got := count(t, db, `SELECT count(*) FROM pragma_table_info('service_units') WHERE name = 'data_path'`); got != 0 {
		t.Errorf("data_path is still there")
	}
}

// Une unité neuve, sans les champs, porte les valeurs « aucun » : data_mounts
// et command, entrypoint en listes vides, aucune limite de mémoire.
func TestMigrationUnitDataMounts_ANewUnitDefaultsToNone(t *testing.T) {
	db := migrateBeforeDataMounts(t)
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version) VALUES ('unt_new', 'svc_a', 'cache', 'container', 'redis', '7.4')`)
	if got := count(t, db, `SELECT count(*) FROM service_units WHERE id = 'unt_new'
		AND data_mounts = '[]' AND command = '[]' AND entrypoint = '[]' AND memory_limit_mb = 0`); got != 1 {
		t.Fatalf("a new unit without the fields: %d rows with the defaults", got)
	}
	if got := count(t, db, `SELECT count(*) FROM pragma_table_info('service_units')
		WHERE name IN ('data_mounts', 'command', 'entrypoint', 'memory_limit_mb') AND "notnull" = 1`); got != 4 {
		t.Fatalf("%d of the four columns are NOT NULL", got)
	}
}
