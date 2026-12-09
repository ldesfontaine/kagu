package store

import (
	"context"
	"strings"
	"testing"
)

// envHelpMigrationSuffix : le numéro se prend à la PR (T06-08, T06-16,
// T06-24 en prennent avant) ; le test trouve la migration par son sujet.
const envHelpMigrationSuffix = "_env_help.sql"

// migrateBeforeEnvHelp joue les migrations d'avant service_units.env_help,
// pose une unité telle qu'une base en marche la porte, puis joue la
// migration.
func migrateBeforeEnvHelp(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, name := range names {
		if strings.HasSuffix(name, envHelpMigrationSuffix) {
			target = name
		}
	}
	if target == "" {
		t.Fatal("PREP T06-30 : migrations/0NN" + envHelpMigrationSuffix + " absente (service_units.env_help, 04 §83)")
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
		VALUES ('svc_a', 'm1', 'site', '', 'application', 'compose', 'site', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version)
		VALUES ('unt_app', 'svc_a', 'app', 'container', 'ghcr.io/moi/app', '1.4')`)
	if err := db.apply(ctx, target, targetVersion); err != nil {
		t.Fatalf("the migration fails on a base with a unit: %v", err)
	}
	return db
}

// R-D3-12, 04 §83 : env_help est un objet JSON, '{}' pour une unité d'avant
// comme pour une neuve, jamais NULL ; la base refuse ce qui n'est pas un
// objet.
func TestMigrationEnvHelp_AUnitHasAnEmptyHelpObject(t *testing.T) {
	db := migrateBeforeEnvHelp(t)
	if got := text(t, db, `SELECT env_help FROM service_units WHERE id = 'unt_app'`); got != "{}" {
		t.Fatalf("env_help of an existing unit = %q, want {}", got)
	}
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version) VALUES ('unt_db', 'svc_a', 'db', 'container', 'postgres', '16.4')`)
	if got := count(t, db, `SELECT COUNT(*) FROM service_units WHERE id = 'unt_db' AND env_help = '{}'`); got != 1 {
		t.Fatal("a new unit has no empty help object")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM pragma_table_info('service_units') WHERE name = 'env_help' AND "notnull" = 1`); got != 1 {
		t.Fatal("env_help is not NOT NULL")
	}
	exec(t, db, `UPDATE service_units SET env_help = '{"APP_URL":"Adresse publique du site"}' WHERE id = 'unt_app'`)
	for _, refused := range []string{`'[]'`, `'pas du json'`, `'"une phrase"'`, `NULL`} {
		if _, err := db.sql.Exec(`UPDATE service_units SET env_help = ` + refused + ` WHERE id = 'unt_db'`); err == nil {
			t.Errorf("env_help = %s accepted", refused)
		}
	}
}
