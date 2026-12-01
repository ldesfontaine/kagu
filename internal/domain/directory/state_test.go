package directory

import (
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
)

// Les gestes de test de l'état d'un service : un service de chaque mode et des
// conteneurs dans un état donné.

// appUnit est l'unité conteneur du service observé des tests.
const appUnit = "unit_app"

func observedService() Service {
	return Service{ID: "svc_observed", Name: "blog", Mode: ModeObserved, Life: LifeDeclared, Units: []Unit{{ID: appUnit, Name: "app", Kind: UnitContainer}}}
}

func managedService(life Life) Service {
	return Service{ID: "svc_managed", Name: "blog", Mode: ModeManaged, Life: life, Folder: "cloud/blog-production"}
}

func freeService(life Life) Service {
	return Service{ID: "svc_free", Name: "blog", Mode: ModeFree, Life: life, Folder: "cloud/blog-production"}
}

func runningContainer() container.Container {
	return container.Container{ID: "c_run", UnitID: appUnit, State: container.StateRunning, StartedAt: time.Unix(1, 0)}
}

func unhealthyContainer() container.Container {
	found := runningContainer()
	found.Health = container.HealthUnhealthy
	return found
}

func restartingContainer() container.Container {
	return container.Container{ID: "c_restart", UnitID: appUnit, State: container.StateRestarting, RestartCount: 5}
}

// exitedContainer : sorti avec ce code, sans arrêt demandé.
func exitedContainer(code int) container.Container {
	return container.Container{ID: "c_exit", UnitID: appUnit, State: container.StateExited, ExitCode: code}
}

// stoppedContainer : arrêté à la demande (docker stop), code 143.
func stoppedContainer() container.Container {
	return container.Container{ID: "c_stop", UnitID: appUnit, State: container.StateExited, ExitCode: 143, StopRequested: true}
}

// stateCase est une ligne de la table unique : ce que la carte, la page de
// statut et les puces liront tous. unknown : rien ne dit l'état (le booléen
// rendu est faux), want est alors vide.
type stateCase struct {
	name       string
	service    Service
	containers []container.Container
	online     bool
	// busy : le verrou du service est pris (un run ouvert, hors veto).
	busy    bool
	want    State
	unknown bool
}

// oneTable est la table du ticket : tous en marche, un unhealthy, un
// restarting, machine hors ligne ; plus les lignes que D1 §5 et 06 §2
// tranchent, et le verrou pris (FIX-T0605-VERROU, #1067).
func oneTable() []stateCase {
	undeclared := Service{}
	return []stateCase{
		{name: "observé, tous en marche", service: observedService(), containers: []container.Container{runningContainer(), runningContainer()}, online: true, want: LifeRunning},
		{name: "observé, tous arrêtés à la demande", service: observedService(), containers: []container.Container{stoppedContainer(), exitedContainer(0)}, online: true, want: LifeStopped},
		{name: "observé, un sorti en erreur", service: observedService(), containers: []container.Container{runningContainer(), exitedContainer(1)}, online: true, want: LifeFailed},
		{name: "observé, un tué faute de mémoire", service: observedService(), containers: []container.Container{runningContainer(), {ID: "c_oom", UnitID: appUnit, State: container.StateExited, ExitCode: 137, OOMKilled: true}}, online: true, want: LifeFailed},
		{name: "observé, un mort", service: observedService(), containers: []container.Container{{ID: "c_dead", UnitID: appUnit, State: container.StateDead}}, online: true, want: LifeFailed},
		{name: "observé, un unhealthy", service: observedService(), containers: []container.Container{runningContainer(), unhealthyContainer()}, online: true, want: LifeFailed},
		{name: "observé, un restarting", service: observedService(), containers: []container.Container{runningContainer(), restartingContainer()}, online: true, want: LifeFailed},
		{name: "observé, machine hors ligne", service: observedService(), containers: []container.Container{runningContainer()}, online: false, unknown: true},
		{name: "observé, sans conteneur", service: observedService(), online: true, want: LifeStopped},
		{name: "observé, jamais démarré", service: observedService(), containers: []container.Container{{ID: "c_created", UnitID: appUnit, State: container.StateCreated}}, online: true, unknown: true},
		{name: "observé, en marche et arrêté à la demande", service: observedService(), containers: []container.Container{runningContainer(), stoppedContainer()}, online: true, want: LifeStopped},
		{name: "non déclaré, en marche", service: undeclared, containers: []container.Container{runningContainer()}, online: true, want: LifeRunning},
		{name: "non déclaré, un unhealthy", service: undeclared, containers: []container.Container{unhealthyContainer()}, online: true, want: LifeFailed},
		{name: "non déclaré, sans conteneur", service: undeclared, online: true, unknown: true},
		{name: "géré en marche", service: managedService(LifeRunning), containers: []container.Container{runningContainer()}, online: true, want: LifeRunning},
		{name: "géré revenu en arrière", service: managedService(LifeRolledBack), containers: []container.Container{runningContainer()}, online: true, want: LifeRolledBack},
		{name: "géré en attente de décision", service: managedService(LifeAwaitingDecision), containers: []container.Container{runningContainer()}, online: true, want: LifeAwaitingDecision},
		{name: "géré en échec", service: managedService(LifeFailed), containers: []container.Container{exitedContainer(1)}, online: true, want: LifeFailed},
		{name: "géré arrêté", service: managedService(LifeStopped), online: true, want: LifeStopped},
		{name: "géré retiré", service: managedService(LifeRemoved), online: true, want: LifeRemoved},
		{name: "géré déclaré", service: managedService(LifeDeclared), online: true, want: LifeDeclared},
		{name: "libre en marche", service: freeService(LifeRunning), containers: []container.Container{runningContainer()}, online: true, want: LifeRunning},
		// Life seul pour un géré (B-7, arrivée du ticket) : un conteneur
		// tombé après le déploiement ne change pas la puce. Écart avec
		// 14-essais (geste 2 bis) signalé à Lucas.
		{name: "géré, un conteneur sorti en erreur", service: managedService(LifeRunning), containers: []container.Container{exitedContainer(1)}, online: true, want: LifeRunning},
		{name: "géré, machine hors ligne", service: managedService(LifeRunning), containers: []container.Container{runningContainer()}, online: false, unknown: true},
		// Verrou pris (R-D1-6) : le geste en cours est ce que le service
		// montre, quel que soit ce que Life ou les conteneurs disaient.
		{name: "verrou pris, observé en marche", service: observedService(), containers: []container.Container{runningContainer()}, online: true, busy: true, want: StateInProgress},
		{name: "verrou pris, observé sans conteneur", service: observedService(), online: true, busy: true, want: StateInProgress},
		{name: "verrou pris, géré en marche", service: managedService(LifeRunning), containers: []container.Container{runningContainer()}, online: true, busy: true, want: StateInProgress},
		{name: "verrou pris, géré en échec", service: managedService(LifeFailed), containers: []container.Container{exitedContainer(1)}, online: true, busy: true, want: StateInProgress},
		{name: "verrou pris, géré déclaré (premier Déployer)", service: managedService(LifeDeclared), online: true, busy: true, want: StateInProgress},
		{name: "verrou pris, libre en marche", service: freeService(LifeRunning), containers: []container.Container{runningContainer()}, online: true, busy: true, want: StateInProgress},
	}
}

// La table unique (B-7, X-2) : chaque ligne donne un état, celui que la carte,
// la page de statut et les puces traduiront. La parité des lecteurs est
// tenue de bout en bout par TestServiceState_TheMapAndTheStatusPageReadOneState
// (internal/edge/server) : directory ne peut importer ni status (famille
// view) ni netmap, qui l'appellent.
func TestServiceState_OneTableForEveryReader(t *testing.T) {
	for _, row := range oneTable() {
		t.Run(row.name, func(t *testing.T) {
			got, known := ServiceState(row.service, row.containers, row.online, row.busy)
			if got != row.want || known == row.unknown {
				t.Fatalf("ServiceState = %q, %v ; want %q, %v", got, known, row.want, !row.unknown)
			}
		})
	}
}

// R-MODE-7 : un service lancé à la main et un service géré portent les mêmes
// états. Ce que les conteneurs d'un service observé disent donne l'état que
// life donne à un service géré ou libre, mot pour mot.
func TestR_MODE_7_AnObservedAndAManagedServiceShareTheirStates(t *testing.T) {
	pairs := []struct {
		name       string
		containers []container.Container
		life       Life
	}{
		{"en marche", []container.Container{runningContainer(), runningContainer()}, LifeRunning},
		{"arrêté", []container.Container{stoppedContainer()}, LifeStopped},
		{"en échec", []container.Container{runningContainer(), exitedContainer(1)}, LifeFailed},
	}
	for _, pair := range pairs {
		t.Run(pair.name, func(t *testing.T) {
			observed, observedCounts := ServiceState(observedService(), pair.containers, true, false)
			managed, managedCounts := ServiceState(managedService(pair.life), nil, true, false)
			free, freeCounts := ServiceState(freeService(pair.life), nil, true, false)
			if observed == "" || observed != managed || managed != free || !observedCounts || !managedCounts || !freeCounts {
				t.Fatalf("observé %q (%v), géré %q (%v), libre %q (%v) : un seul état attendu", observed, observedCounts, managed, managedCounts, free, freeCounts)
			}
			if string(observed) != string(pair.life) {
				t.Fatalf("observé %q, want le mot de life %q", observed, pair.life)
			}
		})
	}
}

// R-MODE-7 et D1 §5 : un service observé « ne porte aucun autre état » que
// en marche, arrêté, en échec. Aucun relevé de conteneurs ne lui donne un
// état de déploiement.
func TestR_MODE_7_AnObservedServiceNeverCarriesADeploymentState(t *testing.T) {
	singles := []container.Container{
		runningContainer(), unhealthyContainer(), restartingContainer(), stoppedContainer(),
		exitedContainer(0), exitedContainer(1), exitedContainer(137),
		{ID: "c_created", UnitID: appUnit, State: container.StateCreated}, {ID: "c_paused", UnitID: appUnit, State: container.StatePaused},
		{ID: "c_dead", UnitID: appUnit, State: container.StateDead},
	}
	allowed := []State{LifeRunning, LifeStopped, LifeFailed}
	for _, first := range singles {
		for _, second := range singles {
			for _, online := range []bool{true, false} {
				got, counts := ServiceState(observedService(), []container.Container{first, second}, online, false)
				if counts && !slices.Contains(allowed, got) {
					t.Errorf("observé %s + %s (en ligne %v) : %q, hors de %v", first.State, second.State, online, got, allowed)
				}
			}
		}
	}
	// La garde voit quelque chose : un relevé simple a un état qui compte.
	if got, counts := ServiceState(observedService(), []container.Container{runningContainer()}, true, false); !counts || got != LifeRunning {
		t.Fatalf("observé en marche : %q, %v", got, counts)
	}
}

// Sécurité : la colonne life d'un service observé n'est écrite par aucun
// déploiement (D1 §5). Une valeur restée là (base modifiée à la main,
// migration ratée) ne masque pas un conteneur en échec.
func TestServiceState_AnObservedServiceIgnoresAStrayLife(t *testing.T) {
	stray := observedService()
	stray.Life = LifeRunning
	got, counts := ServiceState(stray, []container.Container{exitedContainer(1)}, true, false)
	if got != LifeFailed || !counts {
		t.Fatalf("observé avec life=running et un conteneur en erreur : %q, %v ; want failed", got, counts)
	}
	stray.Life = LifeRolledBack
	if got, _ := ServiceState(stray, []container.Container{runningContainer()}, true, false); got != LifeRunning {
		t.Fatalf("observé avec life=rolled_back et tout en marche : %q ; want running", got)
	}
}

// Sécurité : un mode inconnu (base modifiée, valeur d'une version future) ne
// vaut pas « géré » : life ne s'y lit pas, ce sont les conteneurs qui parlent.
func TestServiceState_AnUnknownModeReadsTheContainers(t *testing.T) {
	odd := observedService()
	odd.Mode = "adopted"
	odd.Life = LifeRunning
	if got, _ := ServiceState(odd, []container.Container{exitedContainer(1)}, true, false); got == LifeRunning {
		t.Fatalf("mode inconnu avec life=running et un conteneur en erreur : %q, jamais running", got)
	}
}

// Sécurité : un état de conteneur que Docker ne dit pas (rapport d'un agent
// fautif ou hostile, texte borné mais non fiable) n'est jamais « en marche ».
func TestServiceState_AnUnknownContainerStateIsNeverRunning(t *testing.T) {
	for _, odd := range []container.State{"", "Running", "running ", "bogus\x1b[2J"} {
		got, counts := ServiceState(observedService(), []container.Container{{ID: "c_odd", UnitID: appUnit, State: odd}}, true, false)
		if counts && got == LifeRunning {
			t.Errorf("état %q : running", odd)
		}
	}
}

// Sécurité : un conteneur archivé (détruit) ne dit plus rien de ce qui tourne,
// même si sa dernière fiche disait « running ».
func TestServiceState_AnArchivedContainerIsNeverRunning(t *testing.T) {
	gone := runningContainer()
	gone.ArchivedAt = time.Unix(2, 0)
	got, counts := ServiceState(observedService(), []container.Container{gone}, true, false)
	if counts && got == LifeRunning {
		t.Fatalf("seul conteneur archivé : %q, jamais running", got)
	}
}

// Sécurité : une machine muette ne dit plus ce qui tourne. Ses derniers
// conteneurs « running » ne font pas un service « en marche » (la carte
// disait inconnu, la page de statut panne : aucun des deux ne disait en
// marche) : rien ne dit l'état.
func TestServiceState_AMuteMachineIsNeverRunning(t *testing.T) {
	got, counts := ServiceState(observedService(), []container.Container{runningContainer(), runningContainer()}, false, false)
	if counts && got == LifeRunning {
		t.Fatalf("machine muette : %q, jamais running", got)
	}
}

// Worst : le pire d'un groupe (C4). « En échec » (rouge, 06 §2) l'emporte,
// l'ordre de la liste ne compte pas, un seul état est son propre pire ;
// l'orange passe avant le gris, le gris avant le vert.
func TestWorst_FailedWinsWhateverTheOrder(t *testing.T) {
	all := []State{LifeDeclared, LifeRunning, LifeRolledBack, LifeFailed, LifeAwaitingDecision, LifeStopped, LifeRemoved}
	for _, state := range all {
		if got := Worst([]State{state}); got != state {
			t.Errorf("Worst([%q]) = %q", state, got)
		}
	}
	for shift := range all {
		rotated := append(slices.Clone(all[shift:]), all[:shift]...)
		if got := Worst(rotated); got != LifeFailed {
			t.Errorf("Worst(%v) = %q, want failed", rotated, got)
		}
	}
	reversed := slices.Clone(all)
	slices.Reverse(reversed)
	if Worst(all) != Worst(reversed) {
		t.Errorf("Worst dépend de l'ordre : %q puis %q", Worst(all), Worst(reversed))
	}
	// L'orange avant le gris, le gris avant le vert ; rien pour un groupe vide.
	if got := Worst([]State{LifeRunning, LifeStopped, LifeRolledBack}); got != LifeRolledBack {
		t.Errorf("Worst(running, stopped, rolled_back) = %q", got)
	}
	if got := Worst([]State{LifeRunning, LifeStopped}); got != LifeStopped {
		t.Errorf("Worst(running, stopped) = %q", got)
	}
	if got := Worst(nil); got != "" {
		t.Errorf("Worst(vide) = %q", got)
	}
}
