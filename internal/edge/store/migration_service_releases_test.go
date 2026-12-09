package store

import (
	"context"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
)

// serviceReleasesMigrationSuffix : le test trouve la migration par son
// sujet.
const serviceReleasesMigrationSuffix = "_service_releases.sql"

// migrateBeforeServiceReleases joue les migrations d'avant celle des
// versions, pose un annuaire où chaque cas a le sien, puis la joue :
//
//	blog   managed  running  deux unités, un run réussi il y a 100 jours -> version 1 active
//	wiki   managed  failed   aucun run (purgés)                          -> version 1 active
//	side   observed declared                                             -> aucune version
//	draft  observed declared un run réussi                               -> aucune version

func migrateBeforeServiceReleases(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	releases := ""
	for _, name := range names {
		if strings.HasSuffix(name, serviceReleasesMigrationSuffix) {
			releases = name
		}
	}
	if releases == "" {
		t.Fatal("no migration " + serviceReleasesMigrationSuffix)
	}
	releasesVersion := migrationVersion(releases)
	for _, name := range names {
		if version := migrationVersion(name); version < releasesVersion {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_cloud', 'cloud', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_cloud', 'prj_cloud', 'production', 1, 1, 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, environment_id, mode, life, folder, created_at, updated_at) VALUES
		('svc_blog', 'm1', 'blog', '', 'application', 'compose', 'cloud_blog-production', 'operator', 'env_cloud', 'managed', 'running', 'cloud/blog-production', 1, 1),
		('svc_wiki', 'm1', 'wiki', '', 'application', 'compose', 'wiki', 'operator', 'env_cloud', 'managed', 'failed', 'wiki', 1, 1),
		('svc_side', 'm1', 'side', '', 'application', 'compose', 'side', 'operator', NULL, 'observed', 'declared', '', 1, 1),
		('svc_draft', 'm1', 'draft', '', 'application', 'compose', 'draft', 'operator', NULL, 'observed', 'declared', '', 1, 1)`)
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, image, version, ports, position) VALUES
		('unt_blog_app', 'svc_blog', 'app', 'container', 'ghost', '5.96', '["2368:2368"]', 0),
		('unt_blog_db', 'svc_blog', 'db', 'container', 'mysql', '8.4', '[]', 1),
		('unt_wiki_app', 'svc_wiki', 'app', 'container', 'requarks/wiki', '2.5', '[]', 0)`)
	exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at) VALUES
		('run_blog', 'docker.deploy', 'vps-1', 'svc_blog', 'succeeded', '', 9, 1, 'operator', 5),
		('run_draft', 'docker.deploy', 'vps-1', 'svc_draft', 'succeeded', '', 9, 2, 'operator', 5)`)
	// Le vocabulaire Compose de la 067 entre aussi dans l'instantané.
	// Le dossier de données d'avant la 072 : le même instantané doit le porter.
	exec(t, db, `UPDATE service_units SET env = '{"TZ":"Europe/Paris"}', expose = '["2368"]', depends_on = '["db"]',
		health = '{"test":["CMD","true"]}', data_path = '/var/lib/ghost/content' WHERE id = 'unt_blog_app'`)
	if err := db.apply(ctx, releases, releasesVersion); err != nil {
		t.Fatal(err)
	}
	// Les migrations d'après (la 072 range data_path en dossier) : la lecture
	// du code, qu'on compare à l'instantané, est celle d'aujourd'hui.
	for _, name := range names {
		if version := migrationVersion(name); version > releasesVersion {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db
}

// La migration écrit, pour chaque service géré, une version 1 active, son
// instantané de la déclaration d'aujourd'hui, jugée par « none », écrite par
// « migration » ; aucun run ne la porte. Un service observé n'en a pas, même
// si un vieux run dit qu'il a été déployé (R-D2-8 : jamais les runs).
func TestMigrationServiceReleases_AManagedServiceStartsAtVersionOne(t *testing.T) {
	db := migrateBeforeServiceReleases(t)

	for _, serviceID := range []string{"svc_blog", "svc_wiki"} {
		got := text(t, db, `SELECT group_concat(number || '/' || state || '/' || judged_by || '/' || COALESCE(run_id, '') || '/' || actor_name, ',')
			FROM service_releases WHERE service_id = ?`, serviceID)
		if got != "1/active/none//migration" {
			t.Errorf("%s: %q, want one release 1/active/none, no run, by migration", serviceID, got)
		}
	}
	for _, serviceID := range []string{"svc_side", "svc_draft"} {
		if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ?`, serviceID); n != 0 {
			t.Errorf("%s (observed): %d releases", serviceID, n)
		}
	}
	// L'auteur est dans la liste fermée des acteurs (audit.ActorKinds) : une
	// règle, nommée « migration ».
	if kind := text(t, db, `SELECT actor_kind FROM service_releases WHERE service_id = 'svc_blog'`); kind != "rule" {
		t.Errorf("the migration release actor kind %q, want rule", kind)
	}

	// L'instantané est la déclaration d'aujourd'hui : ses deux unités, leurs
	// images et versions, dans l'ordre déclaré.
	snapshot := text(t, db, `SELECT snapshot FROM service_releases WHERE service_id = 'svc_blog'`)
	app, database := strings.Index(snapshot, `"ghost"`), strings.Index(snapshot, `"mysql"`)
	if app < 0 || database < app || !strings.Contains(snapshot, `"5.96"`) || !strings.Contains(snapshot, `"8.4"`) {
		t.Fatalf("snapshot %s", snapshot)
	}
	if strings.Contains(text(t, db, `SELECT snapshot FROM service_releases WHERE service_id = 'svc_wiki'`), "ghost") {
		t.Fatal("a snapshot carries another service's units")
	}
}

// La lecture figée de la 069 rend, sur une base à la 069, la même
// déclaration que la lecture du code : rien de ce qu'une unité porte à ce
// numéro ne se perd dans l'instantané.
func TestMigrationServiceReleases_TheFrozenReadIsTheDeclarationAt69(t *testing.T) {
	db := migrateBeforeServiceReleases(t)
	for _, serviceID := range []string{"svc_blog", "svc_wiki"} {
		service, err := db.GetDeclaredService(context.Background(), serviceID)
		if err != nil {
			t.Fatal(err)
		}
		want, err := deploy.SnapshotOf(service.Definition(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if serviceID == "svc_blog" && !strings.Contains(string(want), `"dir":"app"`) {
			t.Fatalf("the declaration carries no data folder: %s", want)
		}
		if got := text(t, db, `SELECT snapshot FROM service_releases WHERE service_id = ?`, serviceID); got != string(want) {
			t.Errorf("%s:\n%s\nwant\n%s", serviceID, got, want)
		}
	}
}

// La migration n'écrit que des versions closes : aucune pending (aucun ordre
// n'est en cours pour elle), une active par service géré, rien d'autre.
func TestMigrationServiceReleases_WritesOnlyClosedVersions(t *testing.T) {
	db := migrateBeforeServiceReleases(t)
	if n := count(t, db, `SELECT COUNT(*) FROM service_releases`); n != 2 {
		t.Fatalf("%d releases, want 2", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE state <> 'active' OR settled_at IS NULL`); n != 0 {
		t.Fatalf("%d releases not active or not settled", n)
	}
}
