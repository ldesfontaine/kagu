package directory

import (
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// R-D1-6, R-VIE-5 et ARB-45 : le verrou d'un service se lit une fois (par
// ses appelants, depuis le run ouvert) et ShownStates le rend à chaque
// service qui le porte, aucun autre.
func TestR_VIE_5_OnlyTheLockedServiceOfAMachineIsInProgress(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	machines := []machine.Status{{Machine: machine.Machine{ID: "m1", Agent: machine.Agent{ID: "a1"}, LastSeenAt: now}}}
	first, second := managedService(LifeRunning), managedService(LifeRunning)
	first.ID, first.MachineID = "svc_first", "m1"
	second.ID, second.MachineID = "svc_second", "m1"
	services := []Service{first, second}

	shown := ShownStates(services, nil, machines, now, map[string]bool{"svc_first": true, "svc_inconnu": true})
	if got := shown["svc_first"]; got.State != StateInProgress || !got.Known {
		t.Errorf("service au verrou pris : %+v, want %q", got, StateInProgress)
	}
	if got := shown["svc_second"]; got.State != LifeRunning || !got.Known {
		t.Errorf("service voisin, verrou libre : %+v, want running (R-VIE-5)", got)
	}
	if _, invented := shown["svc_inconnu"]; invented {
		t.Error("un verrou sans service ne crée pas de ligne")
	}

	free := ShownStates(services, nil, machines, now, nil)
	for _, id := range []string{"svc_first", "svc_second"} {
		if got := free[id]; got.State != LifeRunning {
			t.Errorf("%s sans verrou : %q, want running", id, got.State)
		}
	}
}

// Sécurité : un verrou pris ne fait jamais dire « en marche » à une machine
// qui ne signale plus : le mot « en cours » n'est pas le vert.
func TestServiceState_ALockOnAMuteMachineIsNeverRunning(t *testing.T) {
	for _, service := range []Service{observedService(), managedService(LifeRunning)} {
		got, counts := ServiceState(service, []container.Container{runningContainer()}, false, true)
		if counts && got == LifeRunning {
			t.Errorf("%s : machine muette et verrou pris : %q, jamais running", service.Mode, got)
		}
	}
}

// Sécurité : l'état « en cours » ne sort jamais de life ni des conteneurs. Une
// valeur de life qui le porterait (base modifiée à la main) ne montre pas
// « en cours » sans verrou : seul le run ouvert le dit.
func TestServiceState_InProgressComesOnlyFromTheLock(t *testing.T) {
	stray := managedService(Life(StateInProgress))
	if got, _ := ServiceState(stray, nil, true, false); got == StateInProgress {
		t.Fatalf("life=%q sans verrou : %q, seul le verrou dit « en cours »", StateInProgress, got)
	}
	observed := observedService()
	observed.Life = Life(StateInProgress)
	if got, _ := ServiceState(observed, []container.Container{runningContainer()}, true, false); got == StateInProgress {
		t.Fatalf("observé, life=%q sans verrou : %q", StateInProgress, got)
	}
}
