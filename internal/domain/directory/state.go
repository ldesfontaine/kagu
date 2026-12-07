package directory

import (
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// State est l'état qu'un service montre (B-7, 06 §2) : les mots de Life,
// qu'ils viennent de life (service géré ou libre) ou de ses conteneurs
// (service lancé à la main), et « en cours » quand le verrou est pris. Un
// seul jeu de mots pour tous (R-MODE-7).
type State = Life

// StateInProgress : un geste tient le verrou du service (R-D1-6). Seul le
// verrou le dit : aucune vie ni aucun conteneur ne le porte.
const StateInProgress State = "in_progress"

// ServiceState est le seul calcul de l'état d'un service : la carte, la page
// de statut, les puces et la liste « à traiter » le traduisent dans leurs
// mots. Life pour un service géré ou libre ; ses conteneurs pour les autres,
// un mode inconnu compris. Le booléen est faux quand rien ne dit l'état : la
// machine ne signale plus (machine.Observed), ou aucun conteneur ne compte.
// Un service sans unité déclarée (un conteneur que l'annuaire ne connaît
// pas) se lit sur ses conteneurs à plat. Le verrou pris (busy, lu par
// l'appelant depuis le run ouvert du service) l'emporte sur tout état d'une
// machine qui signale ; sur une machine muette, rien ne se dit.
func ServiceState(service Service, containers []container.Container, machineObserved, busy bool) (State, bool) {
	if !machineObserved {
		return "", false
	}
	if busy {
		return StateInProgress, true
	}
	if service.HasFolder() {
		if service.Life == StateInProgress {
			return "", false
		}
		return service.Life, true
	}
	states := []State{}
	for _, unit := range unitContainers(service, containers) {
		if state, counts := unitState(unit); counts {
			states = append(states, state)
		}
	}
	if len(states) == 0 {
		return "", false
	}
	return Worst(states), true
}

// unitContainers range les conteneurs par unité conteneur du service ; sans
// unité conteneur, ils ne forment qu'un groupe. Une unité déclarée garde son
// groupe même vide : c'est un conteneur qui manque.
func unitContainers(service Service, containers []container.Container) [][]container.Container {
	groups := [][]container.Container{}
	for _, unit := range service.Units {
		if unit.Kind != UnitContainer {
			continue
		}
		group := []container.Container{}
		for _, found := range containers {
			if found.UnitID == unit.ID {
				group = append(group, found)
			}
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 && len(containers) > 0 {
		groups = append(groups, containers)
	}
	return groups
}

// unitState : le pire de ses conteneurs (D1 §5). Une unité sans conteneur
// vivant est arrêtée ; celle dont les conteneurs n'ont jamais tourné ne
// compte pas.
func unitState(containers []container.Container) (State, bool) {
	living := 0
	states := []State{}
	for _, found := range containers {
		if found.IsArchived() {
			continue
		}
		living++
		if state, counts := judgeContainer(found); counts {
			states = append(states, state)
		}
	}
	if living == 0 {
		return LifeStopped, true
	}
	if len(states) == 0 {
		return "", false
	}
	return Worst(states), true
}

// judgeContainer : un conteneur qui va mal (container.NeedsAttention : sorti
// en erreur, mort, qui redémarre, santé mauvaise) est en échec ; un conteneur
// qui tourne est en marche ; tout autre état, un état que Docker ne dit pas
// compris, est un arrêt. Créé sans avoir tourné, il ne dit rien.
func judgeContainer(found container.Container) (State, bool) {
	switch {
	case found.State == container.StateCreated:
		return "", false
	case container.NeedsAttention(found):
		return LifeFailed, true
	case found.State == container.StateRunning:
		return LifeRunning, true
	}
	return LifeStopped, true
}

// worstFirst range les états du pire au moins grave (06 §2) : le rouge,
// l'orange (une personne doit trancher avant un retour déjà fait), le gris,
// le vert.
// « En cours » vient après le gris : un geste qui avance n'est pas un état
// qui demande un regard.
var worstFirst = []State{LifeFailed, LifeAwaitingDecision, LifeRolledBack, LifeStopped, LifeRemoved, LifeDeclared, StateInProgress, LifeRunning}

// Worst rend le pire des états d'un groupe de services ; vide pour un groupe
// vide. Un état hors de la liste ne l'emporte sur aucun.
func Worst(states []State) State {
	worst := State("")
	for _, state := range states {
		if worst == "" || gravity(state) < gravity(worst) {
			worst = state
		}
	}
	return worst
}

func gravity(state State) int {
	if index := slices.Index(worstFirst, state); index >= 0 {
		return index
	}
	return len(worstFirst)
}

// Shown est l'état d'un service tel qu'un écran le lit ; Known faux quand
// rien ne le dit.
type Shown struct {
	State State
	Known bool
	// La marque de la carte (R-MODE-7, G-18), calculée ici et nulle part
	// ailleurs : l'écran ne la recalcule pas.
	Mark Mark
}

// Mark est la marque d'un service (G-18) : « non géré », un service observé
// dont des conteneurs tournent (lancé à la main : « Prendre en main ») ;
// « libre », un service libre ; vide sinon (géré, ou déclaré sans rien qui
// tourne : « Déployer »).
type Mark string

const (
	MarkNone      Mark = ""
	MarkUnmanaged Mark = "unmanaged"
	MarkFree      Mark = "free"
)

// MarkOf rend la marque d'un service, avec ses conteneurs vivants rattachés.
func MarkOf(service Service, attached []container.Container) Mark {
	switch {
	case service.Mode == ModeFree:
		return MarkFree
	case service.Mode == ModeObserved && len(attached) > 0:
		return MarkUnmanaged
	}
	return MarkNone
}

// ShownStates rend l'état de chaque service d'une liste, avec les conteneurs
// vivants qui lui sont rattachés et la présence de sa machine
// (machine.Observed) : la lecture que partagent l'API de l'annuaire et la
// liste « à traiter ». busy est l'ensemble des services dont le verrou est
// pris ; un identifiant qu'aucun service ne porte n'y change rien.
func ShownStates(services []Service, containers []container.Container, machines []machine.Status, now time.Time, busy map[string]bool) map[string]Shown {
	observed := map[string]bool{}
	for _, status := range machines {
		observed[status.ID] = machine.Observed(status, now)
	}
	attached := map[string][]container.Container{}
	for _, found := range containers {
		if !found.IsArchived() && found.DeclaredServiceID != "" {
			attached[found.DeclaredServiceID] = append(attached[found.DeclaredServiceID], found)
		}
	}
	shown := make(map[string]Shown, len(services))
	for _, service := range services {
		state, known := ServiceState(service, attached[service.ID], observed[service.MachineID], busy[service.ID])
		shown[service.ID] = Shown{State: state, Known: known, Mark: MarkOf(service, attached[service.ID])}
	}
	return shown
}
