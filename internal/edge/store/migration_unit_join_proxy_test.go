package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// joinProxyMigrationSuffix : le test trouve la migration de T06-11 par son
// sujet, celui que le ticket nomme ; son numéro peut changer au train.
const joinProxyMigrationSuffix = "_unit_join_proxy.sql"

// migrateBeforeJoinProxy joue les migrations d'avant celle de join_proxy,
// pose une unité telle qu'une base en marche la porte, puis joue la migration.
func migrateBeforeJoinProxy(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, name := range names {
		if strings.HasSuffix(name, joinProxyMigrationSuffix) {
			target = name
		}
	}
	if target == "" {
		t.Fatal("no migration ends with " + joinProxyMigrationSuffix)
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
		VALUES ('unt_app', 'svc_a', 'app', 'container', 'ghost', '5.96.0', '["2368"]', '/var/lib/ghost/content')`)
	if err := db.apply(ctx, target, targetVersion); err != nil {
		t.Fatalf("the migration fails on a base with a unit: %v", err)
	}
	return db
}

// Une unité d'avant T06-11 ne rejoint aucun réseau : elle rend les octets
// d'aujourd'hui (R-D1-5). D5 pose le champ (04-modele-donnees.md:83, 0/1).
func TestMigrationJoinProxy_AnExistingUnitDoesNotJoin(t *testing.T) {
	db := migrateBeforeJoinProxy(t)
	if got := text(t, db, `SELECT join_proxy FROM service_units WHERE id = 'unt_app'`); got != "0" {
		t.Errorf("join_proxy = %q, want 0", got)
	}
	if got := text(t, db, `SELECT ports || ' ' || data_path FROM service_units WHERE id = 'unt_app'`); got != `["2368"] /var/lib/ghost/content` {
		t.Errorf("ports and data path: %q", got)
	}
}

// La colonne est NOT NULL, 0 par défaut, et n'admet que 0 ou 1.
func TestMigrationJoinProxy_TheColumnIsABoolean(t *testing.T) {
	db := migrateBeforeJoinProxy(t)
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version) VALUES ('unt_db', 'svc_a', 'db', 'container', 'mariadb', '11.4')`)
	if got := count(t, db, `SELECT count(*) FROM service_units WHERE id = 'unt_db' AND join_proxy = 0`); got != 1 {
		t.Fatalf("a new unit: %d rows with join_proxy = 0", got)
	}
	if got := count(t, db, `SELECT count(*) FROM pragma_table_info('service_units') WHERE name = 'join_proxy' AND "notnull" = 1`); got != 1 {
		t.Fatal("join_proxy is not NOT NULL")
	}
	for _, value := range []string{"2", "-1", "NULL"} {
		if _, err := db.sql.ExecContext(context.Background(), `UPDATE service_units SET join_proxy = `+value+` WHERE id = 'unt_db'`); err == nil {
			t.Errorf("join_proxy = %s accepted", value)
		}
	}
}

// Le champ s'écrit et se relit : une unité qui rejoint le réseau le rejoint
// encore au rendu suivant.
func TestDirectoryUnits_JoinProxyRoundTrips(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	token := issueToken(t, db, "vps", "", now)
	enrolled, err := db.Enroll(ctx, ident.HashToken(token), candidate(t), newAgent(t, now), now)
	if err != nil {
		t.Fatal(err)
	}
	app := directory.Unit{
		ID: "unit_0123456789abcdef", ServiceID: "svc_0123456789abcdef", Name: "app", Kind: directory.UnitContainer,
		Image: "ghost", Version: "5.96.0", JoinProxy: true,
	}
	service := directory.Service{
		ID: "svc_0123456789abcdef", MachineID: enrolled.ID, Name: "blog", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "blog", DeclaredBy: directory.ByOperator, CreatedAt: now, UpdatedAt: now,
		Units: []directory.Unit{app, {ID: "unit_fedcba9876543210", ServiceID: "svc_0123456789abcdef", Name: "db", Kind: directory.UnitContainer, Image: "mariadb", Version: "11.4"}},
	}
	if err := db.InsertDeclaredService(ctx, service); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT count(*) FROM service_units WHERE join_proxy = 1`); got != 1 {
		t.Fatalf("%d units join the proxy network, want 1 (app)", got)
	}
	read, err := db.GetUnit(ctx, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !read.JoinProxy {
		t.Error("app read back without join_proxy")
	}
	other, err := db.GetUnit(ctx, "unit_fedcba9876543210")
	if err != nil {
		t.Fatal(err)
	}
	if other.JoinProxy {
		t.Error("db read back with join_proxy")
	}
}
