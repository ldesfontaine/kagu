package store

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// ARB-45 : « verrou pris » se lit par une seule méthode du store, dont le
// prédicat est celui de l'index action_runs_service_busy. Ces tests la
// comparent à l'index lui-même : pour chaque genre et chaque état, le service
// est « au verrou » si et seulement si un second geste y est refusé.

// openRunKinds : des genres de déploiement, un genre hors DeploymentKinds qui
// porte un service_id (ce que T06-12 ajoutera), et le veto.
func openRunKinds() []agentwire.Kind {
	return []agentwire.Kind{agentwire.KindDockerDeploy, agentwire.KindDockerUpdate, agentwire.KindResticBackup, agentwire.KindDockerRollback}
}

func TestR_D1_6_TheOpenRunReadIsThePredicateOfTheIndex(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	db := openTestDB(t)
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	for kindIndex, kind := range openRunKinds() {
		for stateIndex, state := range action.States() {
			name := fmt.Sprintf("s%dk%d", stateIndex, kindIndex)
			service := declareOneUnit(t, db, found.ID, name)
			id := "run-" + name
			if _, err := db.InsertRun(ctx, serviceRun(id, found, service.ID, kind, at)); err != nil {
				t.Fatal(err)
			}
			if err := db.SetRunState(ctx, id, state, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
			// La lecture d'abord (le geste d'essai tiendrait lui-même le verrou).
			held, err := db.ServicesWithOpenRun(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// L'index répond : un second geste ordinaire est-il refusé ?
			_, refused := db.InsertRun(ctx, serviceRun("probe-"+name, found, service.ID, agentwire.KindDockerUpdate, at.Add(time.Minute)))
			if held[service.ID] != isServiceBusy(refused) {
				t.Errorf("%s/%s : lecture « au verrou » %v, index qui refuse %v", kind, state, held[service.ID], isServiceBusy(refused))
			}
		}
	}
}

// Le critère de l'ARB-45, côté lecture : un run ouvert d'un genre hors
// DeploymentKinds qui porte service_id tient le service ; un docker.rollback
// ouvert ne le tient pas ; un run fini ne le tient plus ; un run sans service
// ne tient aucun service.
func TestR_D1_6_AnOpenRunOfAnyKindHoldsTheServiceExceptTheVeto(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	for _, row := range []struct {
		name string
		kind agentwire.Kind
		// service_id porté ou non.
		withService bool
		state       action.State
		held        bool
	}{
		{"deploy en file", agentwire.KindDockerDeploy, true, action.StateQueued, true},
		{"update accepté", agentwire.KindDockerUpdate, true, action.StateAccepted, true},
		{"genre hors DeploymentKinds, envoyé", agentwire.KindResticBackup, true, action.StateSent, true},
		{"veto ouvert", agentwire.KindDockerRollback, true, action.StateAccepted, false},
		{"deploy réussi", agentwire.KindDockerDeploy, true, action.StateSucceeded, false},
		{"deploy expiré", agentwire.KindDockerDeploy, true, action.StateExpired, false},
		{"ordre sans service", agentwire.KindAgentPing, false, action.StateQueued, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			db := openTestDB(t)
			found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
			if err != nil {
				t.Fatal(err)
			}
			service := declareOneUnit(t, db, found.ID, "web")
			run := serviceRun("run", found, "", row.kind, at)
			if row.withService {
				run.ServiceID = service.ID
			}
			if _, err := db.InsertRun(ctx, run); err != nil {
				t.Fatal(err)
			}
			if err := db.SetRunState(ctx, "run", row.state, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
			held, err := db.ServicesWithOpenRun(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if held[service.ID] != row.held {
				t.Fatalf("service au verrou %v, want %v (%s)", held[service.ID], row.held, row.state)
			}
			if !row.held && len(held) != 0 {
				t.Fatalf("aucun service ne doit être au verrou : %v", held)
			}
		})
	}
}

// Sécurité : un veto ouvert à côté d'un déploiement ne retire pas le verrou
// du déploiement, et un veto seul ne le pose pas (R-VIE-5, l'index ne le tient
// jamais).
func TestR_D1_6_AnOpenVetoNeverHidesTheGestureBesideIt(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	db := openTestDB(t)
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	service := declareOneUnit(t, db, found.ID, "web")
	if _, err := db.InsertRun(ctx, serviceRun("deploy", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, serviceRun("veto", found, service.ID, agentwire.KindDockerRollback, at.Add(time.Second))); err != nil {
		t.Fatalf("le veto passe malgré le verrou : %v", err)
	}
	held, err := db.ServicesWithOpenRun(ctx)
	if err != nil || !held[service.ID] {
		t.Fatalf("déploiement ouvert + veto ouvert : %v, %v ; want au verrou", held, err)
	}
	if err := db.SetRunState(ctx, "deploy", action.StateSucceeded, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if held, _ := db.ServicesWithOpenRun(ctx); held[service.ID] {
		t.Fatal("seul le veto reste ouvert : le service n'est pas au verrou")
	}
}

// ARB-45 : « aucune autre liste d'états ni de genres en Go ». Le prédicat du
// verrou (le veto exclu) s'écrit une fois dans le Go de production : la
// lecture du store. L'index est écrit en SQL, dans la migration.
func TestOneDefinition_TheOpenRunPredicateIsWrittenOnce(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	found := []string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == "web" || entry.Name() == ".git" || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(text), "<> 'docker.rollback'") || strings.Contains(string(text), `<> "docker.rollback"`) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || filepath.Base(found[0]) != "actions.go" {
		t.Fatalf("le prédicat du verrou (action <> 'docker.rollback') s'écrit une fois, dans internal/edge/store/actions.go : %v", found)
	}
}
