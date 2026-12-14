package directory_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Un projet créé avec « prod » dans « Environnement » n'a qu'un
// environnement, prod, principal : pas de production vide à côté. Sans nom
// tapé, c'est « production ».
func TestR_C1_1_ANewProjectHasOnlyItsMainEnvironment(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	created, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "blog", Environment: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	read, err := b.db.GetProject(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Environments) != 1 || read.Environments[0].Name != "prod" || !read.Environments[0].Main {
		t.Fatalf("environnements de blog : %+v", read.Environments)
	}
	plain := mustCreateProject(t, b, "shop")
	if len(plain.Environments) != 1 || plain.Environments[0].Name != directory.MainEnvironmentName || !plain.Environments[0].Main {
		t.Fatalf("environnements de shop : %+v", plain.Environments)
	}
}

// Un projet naît avec son principal : CreateProject l'écrit avec lui, et un
// environnement refusé n'écrit pas le projet.
func TestR_OBJ_4_AProjectIsBornWithItsMainEnvironment(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	created := mustCreateProject(t, b, "blog")
	if _, found := created.Main(); !found {
		t.Fatalf("projet sans principal : %+v", created)
	}
	if _, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "shop", Environment: "pre-prod"}); err == nil {
		t.Fatal("un environnement refusé a laissé créer le projet")
	}
	projects, err := b.db.ListProjects(ctx)
	if err != nil || len(projects) != 1 {
		t.Fatalf("projets : %+v, %v", projects, err)
	}
}

// Renommer un projet n'écrit que dans la base : ses services gardent leur nom,
// leur projet Compose et leur environnement, et aucun rattachement de
// conteneur ne se relance.
func TestR_C1_4_RenamingAProjectWritesOnlyTheDatabase(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "client-a")
	definition := composeDefinition(remoteID)
	definition.EnvironmentID = mainOf(t, project)
	created := mustCreate(t, b, definition)
	spy := &rematchSpy{}
	b.directory.SetRematcher(spy)

	renamed, err := b.directory.UpdateProject(ctx, project.ID, directory.ProjectDefinition{Name: "client-b"})
	if err != nil || renamed.Name != "client-b" || mainOf(t, renamed) != mainOf(t, project) {
		t.Fatalf("renommé : %+v, %v", renamed, err)
	}
	read, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Name != created.Name || read.ComposeProject != created.ComposeProject || read.EnvironmentID != created.EnvironmentID {
		t.Fatalf("le service a bougé : %+v", read)
	}
	if len(spy.machines) != 0 {
		t.Fatalf("renommer un projet a relancé le rattachement : %v", spy.machines)
	}
}

// R-C1-13 : un projet Client_A ou de 25 caractères, un service de 22, un
// environnement pre-prod ou de 17 sont refusés avec la clé de leur règle. Un
// nom gardé n'est pas rejugé (QA-25) : un service au nom d'avant se modifie
// sans être renommé, mais ne se renomme pas en un autre nom long.
func TestR_C1_13_ShortNamesAreRefusedWithTheRule(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	refused := []struct {
		name  string
		write func() error
		key   string
	}{
		{"projet Client_A", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "Client_A"})
			return err
		}, "project.name_invalid"},
		{"projet client_a", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "client_a"})
			return err
		}, "project.name_invalid"},
		{"projet de 25", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: strings.Repeat("p", 25)})
			return err
		}, "project.name_invalid"},
		{"projet qui finit par un tiret", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "client-"})
			return err
		}, "project.name_invalid"},
		{"environnement pre-prod", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "blog", Environment: "pre-prod"})
			return err
		}, "project.environment_name_invalid"},
		{"environnement de 17", func() error {
			_, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "blog", Environment: strings.Repeat("e", 17)})
			return err
		}, "project.environment_name_invalid"},
		{"service de 22", func() error {
			definition := composeDefinition(remoteID)
			definition.Name = strings.Repeat("s", 22)
			_, err := b.directory.CreateService(ctx, definition)
			return err
		}, "directory.name_invalid"},
		{"service my_app", func() error {
			definition := composeDefinition(remoteID)
			definition.Name = "my_app"
			_, err := b.directory.CreateService(ctx, definition)
			return err
		}, "directory.name_invalid"},
	}
	for _, c := range refused {
		key, _ := refusal.KeyOf(c.write())
		if key != c.key {
			t.Errorf("%s : clé %q, attendu %q", c.name, key, c.key)
		}
	}
	if _, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: strings.Repeat("p", 24), Environment: strings.Repeat("e", 16)}); err != nil {
		t.Fatalf("24 et 16 caractères : %v", err)
	}
	definition := composeDefinition(remoteID)
	definition.Name = strings.Repeat("s", 21)
	definition.ComposeProject = "short"
	mustCreate(t, b, definition)

	// Un nom d'avant (« _ », 30 caractères) écrit avant la règle.
	legacy := composeDefinition(remoteID)
	legacy.Name = "my_very_long_service_name_here"
	legacy.ComposeProject = "legacy"
	created := mustCreate(t, b, composeDefinition(remoteID))
	if err := b.directory.DeleteService(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	stored := created
	stored.Name, stored.ComposeProject = legacy.Name, legacy.ComposeProject
	if err := b.db.InsertDeclaredService(ctx, stored); err != nil {
		t.Fatal(err)
	}
	legacy.Title = "Titre changé"
	if _, err := b.directory.UpdateService(ctx, stored.ID, legacy); err != nil {
		t.Fatalf("un nom gardé est rejugé : %v", err)
	}
	legacy.Name = "my_other_long_service_name"
	if _, err := b.directory.UpdateService(ctx, stored.ID, legacy); !errors.Is(err, directory.ErrNameInvalid) {
		t.Fatalf("renommé en un nom long : %v", err)
	}
}

// stagingOf ajoute « staging » au projet et rend son identifiant.
func stagingOf(t *testing.T, b *bench, project directory.Project) directory.Environment {
	t.Helper()
	created, err := b.directory.CreateEnvironment(context.Background(), project.ID, "staging")
	if err != nil {
		t.Fatal(err)
	}
	return created
}

// declaredIn déclare un service de ce nom dans l'environnement, géré mais
// jamais déployé : sa vie est « declared ».
func declaredIn(t *testing.T, b *bench, environmentID, name string) directory.Service {
	t.Helper()
	definition := composeDefinition(remoteID)
	definition.Name = name
	definition.ComposeProject = name
	definition.EnvironmentID = environmentID
	created := mustCreate(t, b, definition)
	if err := b.db.ManageDeclaredService(context.Background(), created.ID, "blog/"+name+"-staging", "blog_"+name+"-staging", testNow); err != nil {
		t.Fatal(err)
	}
	return created
}

// R-C1-1 : un environnement ajouté n'est jamais le principal, et le principal
// ne se retire pas : le refus porte la clé, le projet garde le même.
func TestR_C1_1_TheMainEnvironmentIsNeverRemoved(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	staging := stagingOf(t, b, project)
	if staging.Main {
		t.Fatalf("un environnement ajouté est principal : %+v", staging)
	}
	main := mainOf(t, project)

	if err := b.directory.DeleteEnvironment(ctx, main); !errors.Is(err, directory.ErrMainEnvironment) || refusalKey(err) != "environment.main_kept" {
		t.Fatalf("retirer le principal : %v", err)
	}
	if _, err := b.directory.DeleteEnvironmentPlan(ctx, main); !errors.Is(err, directory.ErrMainEnvironment) {
		t.Fatalf("le plan du principal : %v", err)
	}
	read, err := b.db.GetProject(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mainOf(t, read) != main || len(read.Environments) != 2 {
		t.Fatalf("le principal a bougé : %+v", read.Environments)
	}
	for _, environment := range read.Environments {
		if environment.Main != (environment.ID == main) {
			t.Fatalf("deux principaux, ou aucun : %+v", read.Environments)
		}
	}
}

// R-C2-10 : un environnement non déployé part avec ses déclarations gérées ;
// ses services observés restent, non rangés ; le plan le dit avant.
func TestR_C2_10_AnUndeployedEnvironmentLeavesWithItsDeclarations(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	staging := stagingOf(t, b, project)
	declared := declaredIn(t, b, staging.ID, "nextcloud")
	observedDefinition := composeDefinition(remoteID)
	observedDefinition.Name = "wiki"
	observedDefinition.ComposeProject = "wiki"
	observedDefinition.EnvironmentID = staging.ID
	observed := mustCreate(t, b, observedDefinition)

	plan, err := b.directory.DeleteEnvironmentPlan(ctx, staging.ID)
	if err != nil || plan.IsBlocked() {
		t.Fatalf("plan : %+v, %v", plan, err)
	}
	if len(plan.Removes) == 0 || plan.Removes[0].Kind != deletion.KindDeclaredServices || plan.Removes[0].Count != 1 {
		t.Fatalf("le plan ne dit pas la déclaration qui part : %+v", plan.Removes)
	}
	if len(plan.Detaches) != 1 || plan.Detaches[0].Kind != deletion.KindProjectLinks || plan.Detaches[0].Count != 1 {
		t.Fatalf("le plan ne dit pas le service qui reste : %+v", plan.Detaches)
	}

	if err := b.directory.DeleteEnvironment(ctx, staging.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.GetDeclaredService(ctx, declared.ID); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("la déclaration n'est pas partie : %v", err)
	}
	kept, err := b.db.GetDeclaredService(ctx, observed.ID)
	if err != nil || kept.EnvironmentID != "" {
		t.Fatalf("le service observé : %+v, %v", kept, err)
	}
	read, err := b.db.GetProject(ctx, project.ID)
	if err != nil || len(read.Environments) != 1 || read.Environments[0].ID != mainOf(t, project) {
		t.Fatalf("environnements : %+v, %v", read.Environments, err)
	}
}

// R-C2-10, le piège : le refus se juge service par service, avant d'écrire.
// Un seul service qui a quitté « declared » retient l'environnement ; le
// refus le nomme seul, et ni l'environnement ni l'autre déclaration ne
// bougent.
func TestR_C2_10_AnEnvironmentWithAStartedServiceIsRefusedWithTheList(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	staging := stagingOf(t, b, project)
	idle := declaredIn(t, b, staging.ID, "wiki")
	started := declaredIn(t, b, staging.ID, "nextcloud")
	if changed, err := b.db.SetDeclaredServiceLife(ctx, started.ID, directory.LifeRunning); err != nil || !changed {
		t.Fatalf("vie : %v, %v", changed, err)
	}

	err := b.directory.DeleteEnvironment(ctx, staging.ID)
	var refused *deletion.RefusedError
	if !errors.Is(err, directory.ErrEnvironmentHasStarted) || !errors.As(err, &refused) || refusalKey(err) != "environment.has_started_services" {
		t.Fatalf("retirer : %v", err)
	}
	blocker := refused.Plan.Blockers[0]
	if blocker.Kind != deletion.KindStartedServices || len(blocker.Objects) != 1 || blocker.Objects[0].ID != started.ID {
		t.Fatalf("la liste du refus : %+v", refused.Plan.Blockers)
	}
	for _, id := range []string{idle.ID, started.ID} {
		if _, err := b.db.GetDeclaredService(ctx, id); err != nil {
			t.Fatalf("le refus a écrit : %v", err)
		}
	}
	if _, _, err := directory.EnvironmentOf(mustListProjects(t, b), staging.ID); err != nil {
		t.Fatalf("l'environnement est parti : %v", err)
	}
	// Le plan lu à part dit la même chose : il reste retenu.
	plan, err := b.directory.DeleteEnvironmentPlan(ctx, staging.ID)
	if err != nil || !plan.IsBlocked() {
		t.Fatalf("le plan doit rester retenu : %+v, %v", plan, err)
	}
}

func mustListProjects(t *testing.T, b *bench) []directory.Project {
	t.Helper()
	projects, err := b.db.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return projects
}

// Ajouter un environnement : un nom juste et libre, dans un projet qui existe.
func TestCreateEnvironmentJudgesTheNameAndTheProject(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	stagingOf(t, b, project)

	refused := []struct {
		name    string
		project string
		given   string
		key     string
	}{
		{"nom avec tiret", project.ID, "pre-prod", "project.environment_name_invalid"},
		{"nom vide", project.ID, "", "project.environment_name_invalid"},
		{"nom de 17", project.ID, strings.Repeat("e", 17), "project.environment_name_invalid"},
		{"nom déjà pris", project.ID, "staging", "environment.name_taken"},
		{"le nom du principal", project.ID, directory.MainEnvironmentName, "environment.name_taken"},
	}
	for _, c := range refused {
		_, err := b.directory.CreateEnvironment(ctx, c.project, c.given)
		if err == nil || refusalKey(err) != c.key {
			t.Errorf("%s : %v (clé %q)", c.name, err, refusalKey(err))
		}
	}
	if _, err := b.directory.CreateEnvironment(ctx, "prj_missing", "preprod"); !errors.Is(err, directory.ErrProjectNotFound) {
		t.Fatalf("projet inconnu : %v", err)
	}
	if read, err := b.db.GetProject(ctx, project.ID); err != nil || len(read.Environments) != 2 {
		t.Fatalf("un refus a écrit : %+v, %v", read.Environments, err)
	}
}

// R-C2-10 : un service retiré mais non purgé retient l'environnement ; le
// refus le nomme et dit de retirer puis purger.
func TestR_C2_10_ARemovedButNotPurgedServiceHoldsTheEnvironmentAndIsNamed(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "blog")
	staging := stagingOf(t, b, project)
	removed := declaredIn(t, b, staging.ID, "wiki")
	if changed, err := b.db.SetDeclaredServiceLife(ctx, removed.ID, directory.LifeRemoved); err != nil || !changed {
		t.Fatalf("vie : %v, %v", changed, err)
	}

	err := b.directory.DeleteEnvironment(ctx, staging.ID)
	var refused *deletion.RefusedError
	if !errors.As(err, &refused) || refusalKey(err) != "environment.has_started_services" {
		t.Fatalf("retirer : %v", err)
	}
	blocker := refused.Plan.Blockers[0]
	if blocker.Kind != deletion.KindStartedServices || len(blocker.Objects) != 1 || blocker.Objects[0].ID != removed.ID {
		t.Fatalf("le service retiré doit être nommé : %+v", refused.Plan.Blockers)
	}
	if !strings.Contains(err.Error(), "remove then purge") {
		t.Fatalf("le refus doit dire retirer puis purger : %v", err)
	}
}
