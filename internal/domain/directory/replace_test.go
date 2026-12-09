package directory_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// R-OBJ-12 (Q-T09-12-1) : une édition qui nomme une autre machine est refusée,
// sans rien écrire ; la route PUT et apply passent par elle.
func TestR_OBJ_12_AnEditDoesNotMoveTheService(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	created := mustCreate(t, b, composeDefinition(remoteID))
	if _, err := b.directory.UpdateService(ctx, created.ID, composeDefinition(machine.LocalID)); !errors.Is(err, directory.ErrMachineFixed) {
		t.Fatalf("got %v, want %v", err, directory.ErrMachineFixed)
	}
	kept, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil || kept.MachineID != remoteID {
		t.Fatalf("le refus a déplacé le service : %+v, %v", kept, err)
	}
}

// R-OBJ-12 : revenir à une version d'avant le remplacement ne ramène pas le
// service sur la machine perdue.
func TestR_OBJ_12_PuttingBackAVersionKeepsTheMachine(t *testing.T) {
	b := newBench(t)
	created := mustCreate(t, b, composeDefinition(machine.LocalID))
	restored, err := directory.RestoredService(created, composeDefinition(remoteID), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if restored.MachineID != machine.LocalID {
		t.Fatalf("la version remise a déplacé le service sur %s", restored.MachineID)
	}
}

// R-OBJ-12, R-E3-11 : « Remplacer par cette machine » passe les services sur la
// nouvelle, avec leur identifiant, leurs unités et leur dossier ; une machine
// qui a déjà des services ne prend pas la place d'une autre.
func TestR_OBJ_12_ReplaceMachineKeepsIdentityAndFolder(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	project := mustCreateProject(t, b, "client-a")
	definition := composeDefinition(remoteID)
	definition.EnvironmentID = mainOf(t, project)
	created := mustCreate(t, b, definition)
	if _, err := b.directory.ManageService(ctx, created.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	before, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}

	services, err := b.directory.ReplaceMachine(ctx, remoteID, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if len(services) != 1 || services[0].ID != created.ID {
		t.Fatalf("services de la nouvelle machine : %+v", services)
	}
	after := services[0]
	if after.MachineID != machine.LocalID || after.Folder != before.Folder || after.Folder == "" ||
		after.Units[0].ID != before.Units[0].ID || after.ComposeProject != before.ComposeProject {
		t.Fatalf("avant %+v\naprès %+v", before, after)
	}

	// La machine perdue est vide ; une machine qui a des services refuse.
	if _, err := b.directory.ReplaceMachine(ctx, machine.LocalID, remoteID); err != nil {
		t.Fatalf("une machine vide reprend la place : %v", err)
	}
	other := composeDefinition(machine.LocalID)
	other.Name, other.ComposeProject = "autre", "autre"
	mustCreate(t, b, other)
	if _, err := b.directory.ReplaceMachine(ctx, remoteID, machine.LocalID); !errors.Is(err, directory.ErrReplaceByTaken) {
		t.Fatalf("got %v, want %v", err, directory.ErrReplaceByTaken)
	}
}
