package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// environmentsBench : vps-1 et vps-2, jiffy (production, preprod) et acme
// (production).
func environmentsBench(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1), ('m2', 'vps-2', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_jiffy', 'jiffy', 1, 1), ('prj_acme', 'acme', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES
		('env_jiffy', 'prj_jiffy', 'production', 1, 1, 1),
		('env_jiffy_pp', 'prj_jiffy', 'preprod', 0, 1, 1),
		('env_acme', 'prj_acme', 'production', 1, 1, 1)`)
	return db
}

func wordpressOn(id, machineID, environmentID string) directory.Service {
	at := time.Unix(1_800_000_000, 0)
	return directory.Service{
		ID: id, MachineID: machineID, Name: "wordpress", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: id, DeclaredBy: directory.ByOperator, EnvironmentID: environmentID,
		Units:     []directory.Unit{{ID: "unit_" + id, ServiceID: id, Name: "app", Kind: directory.UnitContainer, Image: "wordpress"}},
		CreatedAt: at, UpdatedAt: at,
	}
}

// La reprise de poc/integration/poc4_unicite_test.go : trois « wordpress »
// sur vps-1, dans deux projets et deux environnements, entrent ; un quatrième
// dans le même environnement est refusé, par le code et par l'index
// declared_services_placed. Un non rangé ne porte pas le nom d'un rangé de sa
// machine : seul le code le voit.
func TestR_C1_3_ThreeWordpressOnOneMachineAFourthIsRefused(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	for _, service := range []directory.Service{
		wordpressOn("svc_jiffy", "m1", "env_jiffy"),
		wordpressOn("svc_jiffy_pp", "m1", "env_jiffy_pp"),
		wordpressOn("svc_acme", "m1", "env_acme"),
	} {
		if err := db.InsertDeclaredService(ctx, service); err != nil {
			t.Fatalf("%s : %v", service.ID, err)
		}
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_fourth", "m1", "env_jiffy")); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("un quatrième wordpress dans jiffy/production : %v", err)
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, environment_id, created_at, updated_at)
		VALUES ('svc_raw', 'm1', 'wordpress', 'application', 'container', 'operator', 'env_jiffy', 1, 1)`)
	if err == nil || !strings.Contains(err.Error(), "declared_services.environment_id, declared_services.name, declared_services.machine_id") {
		t.Fatalf("l'index declared_services_placed doit refuser le quatrième : %v", err)
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_unplaced", "m1", "")); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("un wordpress non rangé sur vps-1 : %v", err)
	}
	// Deux non rangés du même nom sur une machine : l'index les refuse aussi.
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_wiki', 'm2', 'wiki', 'application', 'container', 'operator', 1, 1)`)
	_, err = db.sql.ExecContext(ctx, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_wiki2', 'm2', 'wiki', 'application', 'container', 'operator', 1, 1)`)
	if err == nil {
		t.Fatal("deux wiki non rangés sur vps-2 ont été acceptés")
	}
	// Un rangé ne prend pas non plus le nom d'un non rangé de sa machine.
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_wiki3", "m2", "env_acme")); err != nil {
		t.Fatal(err)
	}
	wiki := wordpressOn("svc_wiki4", "m2", "env_acme")
	wiki.Name = "wiki"
	if err := db.InsertDeclaredService(ctx, wiki); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("un wiki rangé à côté d'un wiki non rangé : %v", err)
	}
}

// Le même nom dans le même environnement : sur une autre machine, un service
// de plus ; sur la même, refusé, à la création comme au déplacement.
func TestR_OBJ_6_ServiceNameIsUniquePerEnvironmentAndMachine(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_a", "m1", "env_jiffy")); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_b", "m2", "env_jiffy")); err != nil {
		t.Fatalf("le même nom sur une autre machine : %v", err)
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_c", "m1", "env_acme")); err != nil {
		t.Fatal(err)
	}
	moved := wordpressOn("svc_c", "m1", "env_jiffy")
	if err := db.UpdateDeclaredService(ctx, moved); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("déplacé là où son nom est pris : %v", err)
	}
	if got := text(t, db, `SELECT environment_id FROM declared_services WHERE id = 'svc_c'`); got != "env_acme" {
		t.Fatalf("un refus a déplacé le service : %q", got)
	}
}

// Un service n'a qu'un environnement : la colonne est unique, la table des
// liens n'existe plus, et le déplacer le retire de l'ancien.
func TestR_OBJ_2_AServiceHasAtMostOneEnvironment(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if got := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'project_services'`); got != 0 {
		t.Fatal("project_services rangerait un service dans plusieurs projets")
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_a", "m1", "env_jiffy")); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateDeclaredService(ctx, wordpressOn("svc_a", "m1", "env_acme")); err != nil {
		t.Fatal(err)
	}
	jiffy, err := db.GetProject(ctx, "prj_jiffy")
	if err != nil || len(jiffy.ServiceIDs()) != 0 {
		t.Fatalf("jiffy garde le service déplacé : %+v, %v", jiffy, err)
	}
	acme, err := db.GetProject(ctx, "prj_acme")
	if err != nil || len(acme.ServiceIDs()) != 1 {
		t.Fatalf("acme : %+v, %v", acme, err)
	}
}

// Le projet et son principal s'écrivent dans la même transaction : si le
// principal ne s'écrit pas, le projet non plus.
func TestR_OBJ_4_AProjectIsBornWithItsMainEnvironment(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	at := time.Unix(1_800_000_000, 0)
	project := directory.Project{
		ID: "prj_blog", Name: "blog", CreatedAt: at, UpdatedAt: at,
		Environments: []directory.Environment{{ID: "env_blog", Name: "production", Main: true, CreatedAt: at, UpdatedAt: at}},
	}
	if err := db.InsertProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	read, err := db.GetProject(ctx, "prj_blog")
	main, found := read.Main()
	if err != nil || !found || main.ID != "env_blog" || main.Name != "production" || len(read.Environments) != 1 {
		t.Fatalf("projet relu : %+v, %v", read, err)
	}
	// Un principal qui ne s'écrit pas (identifiant déjà pris) : rien n'est écrit.
	broken := directory.Project{
		ID: "prj_shop", Name: "shop", CreatedAt: at, UpdatedAt: at,
		Environments: []directory.Environment{{ID: "env_blog", Name: "production", Main: true, CreatedAt: at, UpdatedAt: at}},
	}
	if err := db.InsertProject(ctx, broken); err == nil {
		t.Fatal("un principal en double a été écrit")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM projects WHERE id = 'prj_shop'`); got != 0 {
		t.Fatal("le projet est resté sans son principal")
	}
}

// Retirer un projet garde ses services, sans environnement ; si l'un d'eux
// heurterait alors le nom d'un autre de sa machine (R-C1-3), rien ne part.
func TestDeleteProject_UnplacesItsServicesUnlessANameClashes(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_jiffy", "m1", "env_jiffy")); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_acme", "m1", "env_acme")); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteProject(ctx, "prj_jiffy"); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("deux wordpress non rangés sur vps-1 : %v", err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM environments WHERE project_id = 'prj_jiffy'`); got != 2 {
		t.Fatal("un refus a retiré des environnements")
	}
	if err := db.DeleteDeclaredService(ctx, "svc_acme"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteProject(ctx, "prj_jiffy"); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM declared_services WHERE id = 'svc_jiffy' AND environment_id IS NULL`); got != 1 {
		t.Fatal("le service doit rester, non rangé")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM environments WHERE project_id = 'prj_jiffy'`); got != 0 {
		t.Fatal("les environnements partent avec le projet")
	}
}
