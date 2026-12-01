package store

import (
	"context"
	"strings"
	"testing"
)

// unitFieldsMigrationSuffix : le test trouve la migration de T06-08 par son
// sujet, celui que le ticket nomme, pas par son numéro.
const unitFieldsMigrationSuffix = "_unit_env_expose_health.sql"

// migrateBeforeUnitFields joue les migrations d'avant celle des quatre
// champs, pose une unité telle qu'une base en marche la porte, puis joue la
// migration.
func migrateBeforeUnitFields(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, name := range names {
		if strings.HasSuffix(name, unitFieldsMigrationSuffix) {
			target = name
		}
	}
	if target == "" {
		t.Fatal("no migrations/0xx" + unitFieldsMigrationSuffix)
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
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version, ports, data_path)
		VALUES ('unt_app', 'svc_a', 'app', 'container', 'ghost', '5.96.0', '["8080:2368"]', '/var/lib/ghost/content')`)
	if err := db.apply(ctx, target, targetVersion); err != nil {
		t.Fatalf("the migration fails on a base with a unit: %v", err)
	}
	return db
}

// Une unité d'avant T06-08 n'a aucun des quatre champs : vides, elle rend
// les octets d'aujourd'hui (R-D1-5). Les formes sont celles de
// 04-modele-donnees.md : env objet JSON, expose et depends_on listes JSON,
// health texte (vide : aucun contrôle).
func TestMigrationUnitFields_AnExistingUnitHasNoNewField(t *testing.T) {
	db := migrateBeforeUnitFields(t)
	for column, want := range map[string]string{"env": "{}", "expose": "[]", "depends_on": "[]", "health": ""} {
		if got := text(t, db, `SELECT `+column+` FROM service_units WHERE id = 'unt_app'`); got != want {
			t.Errorf("%s = %q, want %q", column, got, want)
		}
	}
	// Ce qui était là ne bouge pas.
	if got := text(t, db, `SELECT ports || ' ' || data_path FROM service_units WHERE id = 'unt_app'`); got != `["8080:2368"] /var/lib/ghost/content` {
		t.Errorf("ports and data path: %q", got)
	}
}

// Une unité neuve sans les quatre champs les a vides aussi : la base ne
// porte jamais NULL, que le rendu lirait autrement que « aucun ».
func TestMigrationUnitFields_ANewUnitDefaultsToNone(t *testing.T) {
	db := migrateBeforeUnitFields(t)
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version) VALUES ('unt_db', 'svc_a', 'db', 'container', 'mysql', '8.4.2')`)
	if got := count(t, db, `SELECT count(*) FROM service_units WHERE id = 'unt_db' AND env = '{}' AND expose = '[]' AND depends_on = '[]' AND health = ''`); got != 1 {
		t.Fatalf("a new unit without the fields: %d rows with the defaults", got)
	}
	if got := count(t, db, `SELECT count(*) FROM pragma_table_info('service_units') WHERE name IN ('env', 'expose', 'depends_on', 'health') AND "notnull" = 1`); got != 4 {
		t.Fatalf("%d of the four columns are NOT NULL", got)
	}
}
