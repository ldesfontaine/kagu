package store

import (
	"context"
	"strings"
	"testing"
)

// releaseLabelMigrationSuffix : le test trouve la migration de T06-21 par
// son sujet, pas par son numéro.
const releaseLabelMigrationSuffix = "_release_label.sql"

// Trois instantanés de blog, sous la forme de directory.ServiceDefinition
// (balises snake_case, T06-16) : l'unité principale est la première.
const (
	blogSnapshot595   = `{"name":"blog","origin":"compose","units":[{"name":"app","image":"ghost","version":"5.95","ports":["2368:2368"]},{"name":"db","image":"mysql","version":"8.4"}]}`
	blogSnapshot596   = `{"name":"blog","origin":"compose","units":[{"name":"app","image":"ghost","version":"5.96","ports":["2368:2368"]},{"name":"db","image":"mysql","version":"8.4"}]}`
	blogSnapshotTuned = `{"name":"blog","origin":"compose","units":[{"name":"app","image":"ghost","version":"5.96","ports":["2369:2368"]},{"name":"db","image":"mysql","version":"8.4"}]}`
	// Une unité épinglée par empreinte seule : aucune étiquette à lire.
	pinnedSnapshot = `{"name":"pinned","origin":"compose","units":[{"name":"app","image":"ghost","version":"","digest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}]}`
)

// migrateBeforeReleaseLabel joue les migrations d'avant celle du nom, pose
// un service à trois versions et un service épinglé, puis la joue :
//
//	blog   1 superseded  ghost:5.95            -> label 5.95
//	blog   2 superseded  ghost:5.96            -> label 5.96
//	blog   3 active      ghost:5.96, autre port -> label 5.96
//	pinned 1 active      ghost@sha256 sans tag  -> label vide
//
// more pose d'autres versions avant la migration.
func migrateBeforeReleaseLabel(t *testing.T, more ...func(db *DB)) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	label := ""
	for _, name := range names {
		if strings.HasSuffix(name, releaseLabelMigrationSuffix) {
			label = name
		}
	}
	if label == "" {
		t.Fatal("no migration " + releaseLabelMigrationSuffix)
	}
	labelVersion := migrationVersion(label)
	for _, name := range names {
		if version := migrationVersion(name); version < labelVersion {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_cloud', 'cloud', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_cloud', 'prj_cloud', 'production', 1, 1, 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, environment_id, mode, life, folder, created_at, updated_at) VALUES
		('svc_blog', 'm1', 'blog', '', 'application', 'compose', 'blog', 'operator', 'env_cloud', 'managed', 'running', 'blog', 1, 1),
		('svc_pinned', 'm1', 'pinned', '', 'application', 'compose', 'pinned', 'operator', 'env_cloud', 'managed', 'running', 'pinned', 1, 1)`)
	exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, snapshot, actor_kind, actor_name, requested_at, settled_at) VALUES
		('rel_1', 'svc_blog', 1, 'superseded', ?, 'operator', 'lucas', 10, 11),
		('rel_2', 'svc_blog', 2, 'superseded', ?, 'operator', 'lucas', 20, 21),
		('rel_3', 'svc_blog', 3, 'active', ?, 'operator', 'lucas', 30, 31),
		('rel_p', 'svc_pinned', 1, 'active', ?, 'rule', 'migration', 5, 5)`,
		blogSnapshot595, blogSnapshot596, blogSnapshotTuned, pinnedSnapshot)
	for _, write := range more {
		write(db)
	}
	if err := db.apply(ctx, label, labelVersion); err != nil {
		t.Fatal(err)
	}
	return db
}

// La migration remplit le nom des versions existantes depuis leur
// instantané : l'étiquette de l'unité principale (D2 §9, ligne 8). Le rang,
// l'état et l'instantané ne bougent pas ; deux versions peuvent porter le
// même nom (aucune unicité).
func TestMigrationReleaseLabel_FillsTheNameFromTheSnapshot(t *testing.T) {
	db := migrateBeforeReleaseLabel(t)
	got := text(t, db, `SELECT group_concat(number || '/' || state || '/' || label, ',')
		FROM (SELECT * FROM service_releases WHERE service_id = 'svc_blog' ORDER BY number)`)
	if got != "1/superseded/5.95,2/superseded/5.96,3/active/5.96" {
		t.Fatalf("blog releases %q", got)
	}
	if snapshot := text(t, db, `SELECT snapshot FROM service_releases WHERE id = 'rel_3'`); snapshot != blogSnapshotTuned {
		t.Errorf("the migration rewrote a snapshot: %s", snapshot)
	}
	// Sans étiquette, la migration passe quand même ; le nom reste vide.
	if label := text(t, db, `SELECT label FROM service_releases WHERE id = 'rel_p'`); label != "" {
		t.Errorf("pinned release label %q, want none", label)
	}
}

// La borne vit dans la base aussi (CHECK) : 64 caractères, comptés en
// caractères et non en octets (X-26) ; 65 sont refusés.
func TestMigrationReleaseLabel_TheColumnCountsCharacters(t *testing.T) {
	db := migrateBeforeReleaseLabel(t)
	ctx := context.Background()
	accents := strings.Repeat("é", 64)
	if _, err := db.sql.ExecContext(ctx, `UPDATE service_releases SET label = ? WHERE id = 'rel_1'`, accents); err != nil {
		t.Errorf("64 characters (128 bytes) refused by the column: %v", err)
	}
	if _, err := db.sql.ExecContext(ctx, `UPDATE service_releases SET label = ? WHERE id = 'rel_1'`, strings.Repeat("a", 65)); err == nil {
		t.Error("65 characters accepted by the column")
	}
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO service_releases (id, service_id, number, state, snapshot, actor_kind, requested_at)
		VALUES ('rel_4', 'svc_blog', 4, 'failed', '{}', 'operator', 40)`); err != nil {
		t.Errorf("a release written without a label (column default): %v", err)
	}
}

// Un instantané illisible (pas du JSON, ou des unités d'un autre type) ne
// bloque pas la montée (R-B2-3) : sa version garde le nom vide, les versions
// lisibles du même service reçoivent le leur.
func TestMigrationReleaseLabel_AnUnreadableSnapshotLeavesTheNameEmpty(t *testing.T) {
	db := migrateBeforeReleaseLabel(t, func(db *DB) {
		exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, snapshot, actor_kind, actor_name, requested_at, settled_at) VALUES
			('rel_bad', 'svc_blog', 4, 'failed', 'not json', 'operator', 'lucas', 40, 41),
			('rel_typed', 'svc_blog', 5, 'failed', '{"name":"blog","units":"ghost:5.97"}', 'operator', 'lucas', 50, 51)`)
	})
	if n := count(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, releaseLabelMigration); n != 1 {
		t.Fatalf("migration %d noted %d times", releaseLabelMigration, n)
	}
	got := text(t, db, `SELECT group_concat(id || '=' || label, ',')
		FROM (SELECT * FROM service_releases WHERE service_id = 'svc_blog' ORDER BY number)`)
	if got != "rel_1=5.95,rel_2=5.96,rel_3=5.96,rel_bad=,rel_typed=" {
		t.Fatalf("blog releases %q", got)
	}
}
