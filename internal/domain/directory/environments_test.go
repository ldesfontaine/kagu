package directory_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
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
