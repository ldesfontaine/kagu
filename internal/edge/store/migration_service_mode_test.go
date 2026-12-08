package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// migrateBeforeServiceMode joue les migrations d'avant la 062, pose un
// annuaire où chaque cas de la 062 a le sien, puis joue la 062 :
//
//	blog   vps-1  blog-prod  blog/production  run réussi il y a 100 jours -> managed, dossier blog-prod
//	wiki   vps-1  wiki       aucun            label lancé de /srv/apps/wiki -> managed, rangé dans « wiki »
//	cron   vps-1  cron       aucun, choix     run en échec compose_failed -> managed, choix appliqué
//	side   vps-1  side       aucun            label lancé de /opt/side -> observed
//	twin-a vps-2  twin       aucun            run réussi -> observed (même dossier que twin-b)
//	twin-b vps-2  twin       aucun            run réussi -> observed
//	draft  vps-2  draft      aucun            refusé service_dir_missing -> observed
//
// La racine de vps-1 est celle de son agent, /srv/apps ; vps-2 n'a pas
// d'agent : la racine par défaut.
func migrateBeforeServiceMode(t *testing.T, now time.Time) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version < 62 {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	hundredDaysAgo := now.Add(-100 * 24 * time.Hour).Unix()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1), ('m2', 'vps-2', 1)`)
	exec(t, db, `INSERT INTO agents (id, machine_id, public_key, root_dir, enrolled_at) VALUES ('agt_1', 'm1', zeroblob(32), '/srv/apps', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_blog', 'blog', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_blog', 'prj_blog', 'production', 1, 1, 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, environment_id, created_at, updated_at) VALUES
		('svc_blog', 'm1', 'blog', '', 'application', 'compose', 'blog-prod', 'operator', 'env_blog', 1, 1),
		('svc_wiki', 'm1', 'wiki', '', 'application', 'compose', 'wiki', 'operator', NULL, 1, 1),
		('svc_cron', 'm1', 'cron', '', 'application', 'compose', 'cron', 'operator', NULL, 1, 1),
		('svc_side', 'm1', 'side', '', 'application', 'compose', 'side', 'operator', NULL, 1, 1),
		('svc_twin_a', 'm2', 'twin-a', '', 'application', 'compose', 'twin', 'operator', NULL, 1, 1),
		('svc_twin_b', 'm2', 'twin-b', '', 'application', 'compose', 'twin', 'operator', NULL, 1, 1),
		('svc_draft', 'm2', 'draft', '', 'application', 'compose', 'draft', 'operator', NULL, 1, 1)`)
	exec(t, db, `INSERT INTO placement_choices (service_id, former_projects, proposed_project, applied, former_name, created_at)
		VALUES ('svc_cron', '["shop","tools"]', 'shop', 0, '', 1)`)
	exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at) VALUES
		('run_blog', 'docker.deploy', 'vps-1', 'svc_blog', 'succeeded', '', 9, 1, 'operator', ?),
		('run_cron', 'docker.deploy', 'vps-1', 'svc_cron', 'failed', 'compose_failed', 9, 2, 'operator', 5),
		('run_twin_a', 'docker.deploy', 'vps-2', 'svc_twin_a', 'succeeded', '', 9, 3, 'operator', 5),
		('run_twin_b', 'docker.deploy', 'vps-2', 'svc_twin_b', 'succeeded', '', 9, 4, 'operator', 5),
		('run_draft_old', 'docker.deploy', 'vps-2', 'svc_draft', 'succeeded', '', 9, 5, 'operator', 5),
		('run_draft', 'docker.update', 'vps-2', 'svc_draft', 'refused', 'service_dir_missing', 9, 6, 'operator', 6)`, hundredDaysAgo)
	exec(t, db, `INSERT INTO containers (id, machine_id, name, container_id, state, label_service, compose_dir, created_at, first_seen_at, last_seen_at) VALUES
		('c_wiki', 'm1', 'wiki-app-1', 'aaa', 'running', 'svc_wiki', '/srv/apps/wiki', 1, 1, 1),
		('c_side', 'm1', 'side-app-1', 'bbb', 'running', 'svc_side', '/opt/side', 1, 1, 1)`)
	if err := db.apply(ctx, "062_service_mode_life.sql", 62); err != nil {
		t.Fatal(err)
	}
	return db
}

// modeOf rend « mode/life/dossier » du service.
func modeOf(t *testing.T, db *DB, serviceID string) string {
	t.Helper()
	return text(t, db, `SELECT mode || '/' || life || '/' || folder FROM declared_services WHERE id = ?`, serviceID)
}

func TestMigration062_PassesDeployedServicesToManaged(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	cases := []struct{ service, mode string }{
		{"svc_blog", "managed/running/blog-prod"},
		{"svc_wiki", "managed/running/wiki"},
		{"svc_cron", "managed/running/cron"},
		// Un label lancé hors de la racine n'est pas un dossier que le
		// déploiement a écrit.
		{"svc_side", "observed/declared/"},
		// Deux services dans le même dossier : l'index les refuserait.
		{"svc_twin_a", "observed/declared/"},
		{"svc_twin_b", "observed/declared/"},
		{"svc_draft", "observed/declared/"},
	}
	for _, c := range cases {
		if got := modeOf(t, db, c.service); got != c.mode {
			t.Errorf("%s: %q, want %q", c.service, got, c.mode)
		}
	}
}

func TestR_OBJ_7_ADeployedServiceKeepsItsFolder(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	ctx := context.Background()
	// Le dossier à un étage et le projet Compose d'avant restent.
	if got := text(t, db, `SELECT folder || '|' || compose_project FROM declared_services WHERE id = 'svc_blog'`); got != "blog-prod|blog-prod" {
		t.Fatalf("svc_blog: %q, want its one-level folder blog-prod", got)
	}
	// Le code d'aujourd'hui lit la base, migrations suivantes jouées.
	applyMigrationsAfter(t, db, 62)
	// Une prise en main de plus ne le recalcule pas.
	if err := db.ManageDeclaredService(ctx, "svc_blog", "blog/blog-production", "blog_blog-production", time.Now()); err != nil {
		t.Fatal(err)
	}
	// Renommé, il garde son dossier : une déclaration n'écrit pas le dossier.
	blog, err := db.GetDeclaredService(ctx, "svc_blog")
	if err != nil {
		t.Fatal(err)
	}
	blog.Name, blog.UpdatedAt = "journal", time.Now()
	if err := db.UpdateDeclaredService(ctx, blog); err != nil {
		t.Fatal(err)
	}
	renamed, err := db.GetDeclaredService(ctx, "svc_blog")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Folder != "blog-prod" || renamed.ComposeProject != "blog-prod" || renamed.Mode != directory.ModeManaged {
		t.Fatalf("after rename: folder %q, compose project %q, mode %q", renamed.Folder, renamed.ComposeProject, renamed.Mode)
	}
	if folder, placed := renamed.PlannedFolder(); !placed || folder != "blog-prod" {
		t.Fatalf("planned folder %q (placed %v), want blog-prod", folder, placed)
	}
}

func TestR_D1_9_NoManagedServiceWithoutEnvironment(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	if got := count(t, db, `SELECT COUNT(*) FROM declared_services WHERE mode IN ('managed', 'free') AND environment_id IS NULL`); got != 0 {
		t.Fatalf("%d managed services without environment", got)
	}
	// Rangés comme au pas 3 de la 061 : un projet à leur nom, son principal.
	for service, want := range map[string]string{"svc_wiki": "wiki/production", "svc_cron": "cron/production", "svc_side": ""} {
		if got := placedIn(t, db, service); got != want {
			t.Errorf("%s placed in %q, want %q", service, got, want)
		}
	}
	// Le choix qui attendait est appliqué, ses anciens projets gardés.
	if got := choiceOf(t, db, "svc_cron"); got != `["shop","tools"]|cron|1|` {
		t.Errorf("svc_cron choice %q", got)
	}
	// Une prise en main refuse un service non rangé, sans rien écrire.
	err := db.ManageDeclaredService(context.Background(), "svc_side", "x/side-production", "x_side-production", time.Now())
	if !errors.Is(err, directory.ErrManagedUnplaced) {
		t.Fatalf("manage an unplaced service: %v", err)
	}
	if got := modeOf(t, db, "svc_side"); got != "observed/declared/" {
		t.Fatalf("svc_side after refusal: %q", got)
	}
}

// Les runs partent à 90 jours : après la migration, le mode et la vie disent
// « déployé ».
func TestMigration062_AServiceThatRanHundredDaysAgoStaysManaged(t *testing.T) {
	now := time.Now()
	db := migrateBeforeServiceMode(t, now)
	applyMigrationsAfter(t, db, 62)
	ctx := context.Background()
	if err := db.PurgeRuns(ctx, now.Add(-action.Retention)); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM action_runs WHERE service_id = 'svc_blog'`); got != 0 {
		t.Fatalf("the run of 100 days is still there: %d", got)
	}
	blog, err := db.GetDeclaredService(ctx, "svc_blog")
	if err != nil {
		t.Fatal(err)
	}
	if blog.Mode != directory.ModeManaged || blog.Life != directory.LifeRunning {
		t.Fatalf("svc_blog: mode %q, life %q", blog.Mode, blog.Life)
	}
}

func TestR_D1_1_ModeIsObservedManagedOrFree(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	// Un service naît observé, la base admet les trois modes et refuse tout
	// autre mot.
	if got := modeOf(t, db, "svc_draft"); got != "observed/declared/" {
		t.Fatalf("a new service is %q", got)
	}
	if _, err := db.sql.Exec(`UPDATE declared_services SET mode = 'adopted' WHERE id = 'svc_draft'`); err == nil {
		t.Fatal("mode adopted accepted")
	}
	if _, err := db.sql.Exec(`UPDATE declared_services SET life = 'deployed' WHERE id = 'svc_draft'`); err == nil {
		t.Fatal("life deployed accepted")
	}
	for _, mode := range []directory.Mode{directory.ModeObserved, directory.ModeManaged, directory.ModeFree} {
		exec(t, db, `UPDATE declared_services SET mode = ?, environment_id = 'env_blog' WHERE id = 'svc_draft'`, string(mode))
	}
	for _, life := range []directory.Life{directory.LifeDeclared, directory.LifeRunning, directory.LifeRolledBack, directory.LifeFailed,
		directory.LifeAwaitingDecision, directory.LifeStopped, directory.LifeRemoved} {
		exec(t, db, `UPDATE declared_services SET life = ? WHERE id = 'svc_draft'`, string(life))
	}
}

// Deux écritures directes sur le même (machine, dossier) : l'index refuse la
// seconde (R-OBJ-7) ; un service observé n'a pas de dossier à lui.
func TestDeclaredServicesFolder_RefusesASecondServiceOnTheSameFolder(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	// Le code d'aujourd'hui lit la base, migrations suivantes jouées.
	applyMigrationsAfter(t, db, 62)
	ctx := context.Background()
	exec(t, db, `UPDATE declared_services SET folder = 'twin' WHERE id IN ('svc_twin_a', 'svc_twin_b')`)
	exec(t, db, `UPDATE declared_services SET mode = 'managed', environment_id = 'env_blog' WHERE id = 'svc_twin_a'`)
	if _, err := db.sql.Exec(`UPDATE declared_services SET mode = 'free', environment_id = 'env_blog' WHERE id = 'svc_twin_b'`); !isUniqueViolation(err) {
		t.Fatalf("second service on vps-2:twin: %v", err)
	}
	// Par la prise en main : la clé du refus.
	exec(t, db, `UPDATE declared_services SET environment_id = 'env_blog' WHERE id = 'svc_draft'`)
	err := db.ManageDeclaredService(ctx, "svc_draft", "twin", "draft", time.Now())
	if !errors.Is(err, directory.ErrFolderTaken) {
		t.Fatalf("manage on a taken folder: %v", err)
	}
	// Le même dossier sur une autre machine est libre.
	exec(t, db, `UPDATE declared_services SET mode = 'managed', folder = 'twin', environment_id = 'env_blog' WHERE id = 'svc_side'`)
}

// R-D1-7, ARB-40 : le dossier d'un projet n'est jamais celui d'un service.
// svc_wiki, déployé avant la 062, garde le dossier « wiki » sur vps-1 : un
// service du projet « wiki » n'y est pas pris en main (rien d'écrit, dossier
// non figé) ; sur vps-2, le même nom est libre, et deux services d'un même
// projet y partagent son dossier.
func TestR_D1_7_AProjectFolderIsNeverAServiceFolder(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	// Le code d'aujourd'hui lit la base, migrations suivantes jouées.
	applyMigrationsAfter(t, db, 62)
	ctx := context.Background()
	if got := modeOf(t, db, "svc_wiki"); got != "managed/running/wiki" {
		t.Fatalf("svc_wiki is %q", got)
	}
	// Le projet « wiki » est celui où la 062 a rangé svc_wiki.
	environment := text(t, db, `SELECT e.id FROM environments e JOIN projects p ON p.id = e.project_id WHERE p.name = 'wiki'`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, environment_id, created_at, updated_at) VALUES
		('svc_wordpress', 'm1', 'wordpress', '', 'application', 'compose', 'wordpress', 'operator', ?, 1, 1),
		('svc_mate', 'm2', 'mate', '', 'application', 'compose', 'mate', 'operator', ?, 1, 1)`, environment, environment)
	exec(t, db, `UPDATE declared_services SET environment_id = ? WHERE id = 'svc_draft'`, environment)

	err := db.ManageDeclaredService(ctx, "svc_wordpress", "wiki/wordpress-production", "wiki_wordpress-production", time.Now())
	if key, _ := refusal.KeyOf(err); !errors.Is(err, directory.ErrProjectFolderTaken) || key != "directory.project_folder_taken" || !refusal.IsConflict(err) {
		t.Fatalf("a project in the folder of a service: %v (key %q)", err, key)
	}
	if got := modeOf(t, db, "svc_wordpress"); got != "observed/declared/" {
		t.Fatalf("the refused service was written: %q", got)
	}
	if got := text(t, db, `SELECT compose_project FROM declared_services WHERE id = 'svc_wordpress'`); got != "wordpress" {
		t.Fatalf("the refused service changed its compose project: %q", got)
	}

	for _, id := range []string{"svc_draft", "svc_mate"} {
		folder := "wiki/" + strings.TrimPrefix(id, "svc_") + "-production"
		if err := db.ManageDeclaredService(ctx, id, folder, agentwire.ComposeProjectOf(folder), time.Now()); err != nil {
			t.Fatalf("%s on another machine: %v", id, err)
		}
		if got := modeOf(t, db, id); got != "managed/declared/"+folder {
			t.Fatalf("%s is %q", id, got)
		}
	}
}

// La déclaration refuse un projet Compose déjà pris par un service géré de
// la machine ; sur une autre machine, il est libre.
func TestDeclaration_RefusesTheComposeProjectOfAManagedService(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	// L'écriture est celle du code d'aujourd'hui : elle veut le schéma entier.
	applyMigrationsAfter(t, db, 62)
	ctx := context.Background()
	copycat := directory.Service{
		ID: "svc_copy", MachineID: "m1", Name: "copy", Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: "blog-prod", DeclaredBy: directory.ByOperator, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.InsertDeclaredService(ctx, copycat); !errors.Is(err, directory.ErrComposeProjectTaken) {
		t.Fatalf("compose project of a managed service: %v", err)
	}
	// Le projet d'un service observé reste partageable, comme avant (028).
	copycat.ComposeProject = "side"
	if err := db.InsertDeclaredService(ctx, copycat); err != nil {
		t.Fatalf("compose project of an observed service: %v", err)
	}
	copycat.ID, copycat.MachineID, copycat.ComposeProject = "svc_copy2", "m2", "blog-prod"
	if err := db.InsertDeclaredService(ctx, copycat); err != nil {
		t.Fatalf("compose project of another machine: %v", err)
	}
}

// La vie ne se pose que sur un service géré ou libre : un service observé
// tire son état de ses conteneurs (R-D1-1).
func TestSetDeclaredServiceLife_TouchesOnlyAServiceWithItsFolder(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	// Le code d'aujourd'hui lit la base, migrations suivantes jouées.
	applyMigrationsAfter(t, db, 62)
	ctx := context.Background()
	for service, want := range map[string]bool{"svc_blog": true, "svc_side": false, "svc_absent": false} {
		changed, err := db.SetDeclaredServiceLife(ctx, service, directory.LifeFailed)
		if err != nil || changed != want {
			t.Errorf("%s: changed %v %v, want %v", service, changed, err, want)
		}
	}
	if got := modeOf(t, db, "svc_side"); got != "observed/declared/" {
		t.Fatalf("an observed service got a life: %q", got)
	}
	if changed, err := db.SetDeclaredServiceLife(ctx, "svc_blog", directory.LifeFailed); err != nil || changed {
		t.Fatalf("the same life twice: %v %v", changed, err)
	}
}

// R-D1-9 tenu aussi par la base : un service géré ou libre a un environnement.
func TestR_D1_9_TheBaseRefusesAManagedServiceWithoutEnvironment(t *testing.T) {
	db := migrateBeforeServiceMode(t, time.Now())
	for _, mode := range []directory.Mode{directory.ModeManaged, directory.ModeFree} {
		if _, err := db.sql.Exec(`UPDATE declared_services SET mode = ?, environment_id = NULL WHERE id = 'svc_side'`, string(mode)); err == nil {
			t.Errorf("mode %s accepted without environment", mode)
		}
	}
	if got := modeOf(t, db, "svc_side"); got != "observed/declared/" {
		t.Fatalf("svc_side after refusals: %q", got)
	}
}
