package directory_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
)

// deployedOn rend le service « déployé » (QA-24) comme un conteneur de sa
// machine qui porte son label.
func deployedOn(t *testing.T, b *bench, service directory.Service) {
	t.Helper()
	observed := withLabels(composeContainerOf(containerID1, service.Name+"-1", "", "", "traefik/whoami"), service.ID, service.Units[0].Name)
	if err := b.containers.Record(context.Background(), service.MachineID, inventoryOf(observed)); err != nil {
		t.Fatal(err)
	}
}

func mustGet(t *testing.T, b *bench, id string) directory.Service {
	t.Helper()
	found, err := b.db.GetDeclaredService(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// Un service observé reste non rangé tant qu'on ne le range pas ; un geste
// le range, dans un projet qui existe ou dans un projet tapé, créé du même
// geste avec son principal.
func TestR_OBJ_3_AnObservedServiceStaysUnplacedAndIsPlacedInOneGesture(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	whoami := mustCreate(t, b, containerDefinition(remoteID, "whoami", "whoami"))
	if whoami.EnvironmentID != "" {
		t.Fatalf("un service observé déclaré sans projet est rangé : %+v", whoami)
	}
	project := mustCreateProject(t, b, "client-a")
	moved, err := b.directory.MoveService(ctx, whoami.ID, directory.Destination{EnvironmentID: mainOf(t, project)})
	if err != nil || moved.EnvironmentID != mainOf(t, project) || moved.ProjectID != project.ID {
		t.Fatalf("ranger dans client-a : %+v, %v", moved, err)
	}

	grafana := mustCreate(t, b, containerDefinition(remoteID, "grafana", "grafana"))
	moved, err = b.directory.MoveService(ctx, grafana.ID, directory.Destination{ProjectName: "suivi"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := b.db.GetProject(ctx, moved.ProjectID)
	if err != nil || created.Name != "suivi" || len(created.Environments) != 1 || mainOf(t, created) != moved.EnvironmentID {
		t.Fatalf("projet tapé : %+v, %v", created, err)
	}
}

// Ranger nulle part est refusé à un service déployé (R-C1-2) ; un nom pris
// dans l'environnement d'arrivée, sur la même machine, aussi (R-C1-3) ; un
// projet tapé qui existe déjà n'est pas créé deux fois. Aucun refus ne
// déplace le service ni ne crée de projet.
func TestMoveService_RefusalsLeaveTheServiceWhereItIs(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "client-a")
	placed := containerDefinition(remoteID, "whoami", "whoami")
	placed.EnvironmentID = mainOf(t, project)
	whoami := mustCreate(t, b, placed)
	deployedOn(t, b, whoami)
	other := mustCreateProject(t, b, "client-b")
	twin := containerDefinition(remoteID, "whoami", "whoami-b")
	twin.EnvironmentID = mainOf(t, other)
	mustCreate(t, b, twin)

	cases := map[string]struct {
		to   directory.Destination
		want error
	}{
		"nulle part":        {directory.Destination{}, directory.ErrManagedUnplaced},
		"nom pris":          {directory.Destination{EnvironmentID: mainOf(t, other)}, directory.ErrNameTaken},
		"projet existant":   {directory.Destination{ProjectName: "client-b"}, directory.ErrProjectNameTaken},
		"les deux":          {directory.Destination{EnvironmentID: mainOf(t, other), ProjectName: "suivi"}, directory.ErrMoveInvalid},
		"environnement nul": {directory.Destination{EnvironmentID: "env_0000000000000000"}, directory.ErrEnvironmentInvalid},
	}
	for name, c := range cases {
		if _, err := b.directory.MoveService(ctx, whoami.ID, c.to); !errors.Is(err, c.want) {
			t.Errorf("%s : %v, want %v", name, err, c.want)
		}
	}
	if read := mustGet(t, b, whoami.ID); read.EnvironmentID != placed.EnvironmentID {
		t.Fatalf("un refus a déplacé le service : %+v", read)
	}
	if projects, _ := b.db.ListProjects(ctx); len(projects) != 2 {
		t.Fatalf("un refus a créé un projet : %+v", projects)
	}
	if _, err := b.directory.MoveService(ctx, "svc_0000000000000000", directory.Destination{}); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("service inconnu : %v", err)
	}
}

// Retirer un projet qui a un service déployé est refusé, avec la liste ;
// rien ne part.
func TestR_OBJ_11_RemovingAProjectWithManagedServicesIsRefused(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "client-a")
	placed := containerDefinition(remoteID, "whoami", "whoami")
	placed.EnvironmentID = mainOf(t, project)
	whoami := mustCreate(t, b, placed)
	deployedOn(t, b, whoami)

	err := b.directory.DeleteProject(ctx, project.ID)
	var refused *deletion.RefusedError
	if !errors.Is(err, directory.ErrProjectHasManaged) || !errors.As(err, &refused) {
		t.Fatalf("retrait d'un projet qui a un service déployé : %v", err)
	}
	blockers := refused.Plan.Blockers
	if len(blockers) != 1 || blockers[0].Kind != deletion.KindDeployedServices ||
		len(blockers[0].Objects) != 1 || blockers[0].Objects[0].ID != whoami.ID {
		t.Fatalf("la liste du refus : %+v", blockers)
	}
	if _, err := b.db.GetProject(ctx, project.ID); err != nil {
		t.Fatalf("le projet est parti : %v", err)
	}
	if read := mustGet(t, b, whoami.ID); read.EnvironmentID != placed.EnvironmentID {
		t.Fatalf("le service a quitté son projet : %+v", read)
	}
}

// Le plan du retrait d'un projet le dit avant qu'on confirme : un service
// déployé le retient (project.has_managed_services), comme un service
// observé qui, non rangé, porterait le nom d'un autre de sa machine
// (directory.name_taken) ; sinon ses services observés deviennent non rangés,
// le plan les compte, et le retrait les garde.
func TestR_C1_7_AProjectWithAManagedServiceIsNotRemoved(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "client-a")
	inProject := func(name, containerName string) directory.Service {
		definition := containerDefinition(remoteID, name, containerName)
		definition.EnvironmentID = mainOf(t, project)
		return mustCreate(t, b, definition)
	}
	whoami := inProject("whoami", "whoami")
	grafana := inProject("grafana", "grafana")
	deployedOn(t, b, whoami)
	other := mustCreateProject(t, b, "client-b")
	twin := containerDefinition(remoteID, "grafana", "grafana-b")
	twin.EnvironmentID = mainOf(t, other)
	twinService := mustCreate(t, b, twin)

	plan, err := b.directory.DeleteProjectPlan(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.IsBlocked() || len(plan.Blockers) != 2 ||
		plan.Blockers[0].Kind != deletion.KindDeployedServices || plan.Blockers[0].Objects[0].ID != whoami.ID ||
		plan.Blockers[1].Kind != deletion.KindNameClashes || plan.Blockers[1].Objects[0].ID != grafana.ID {
		t.Fatalf("le plan retenu : %+v", plan.Blockers)
	}
	if err := directory.RefuseProjectDeletion(plan); !errors.Is(err, directory.ErrProjectHasManaged) {
		t.Fatalf("le premier refus : %v", err)
	}

	// Le service déployé rangé ailleurs, reste le nom : name_taken.
	if _, err := b.directory.MoveService(ctx, whoami.ID, directory.Destination{ProjectName: "suivi"}); err != nil {
		t.Fatal(err)
	}
	if err := b.directory.DeleteProject(ctx, project.ID); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("un nom pris une fois non rangé : %v", err)
	}

	// Le jumeau retiré, le projet part et grafana reste, non rangé.
	if err := b.directory.DeleteService(ctx, twinService.ID); err != nil {
		t.Fatal(err)
	}
	plan, err = b.directory.DeleteProjectPlan(ctx, project.ID)
	if err != nil || plan.IsBlocked() || len(plan.Detaches) != 1 ||
		plan.Detaches[0].Kind != deletion.KindProjectLinks || plan.Detaches[0].Count != 1 {
		t.Fatalf("le plan dit les services qui deviennent non rangés : %+v, %v", plan, err)
	}
	if err := b.directory.DeleteProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	if read := mustGet(t, b, grafana.ID); read.EnvironmentID != "" {
		t.Fatalf("grafana : %+v", read)
	}
}
