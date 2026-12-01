package status

import (
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

// Ce que chaque objet apporte à son composant. Le booléen dit s'il apporte
// quelque chose : un objet nouveau, en pause ou jamais lancé ne dit rien
// de la cible, il ne compte pas.

// Une machine hors ligne est une panne : plus personne ne mesure ni ne
// sonde depuis elle.
func machineState(status machine.Status) (State, bool) {
	if status.Online {
		return StateOperational, true
	}
	return StateDown, true
}

// Ce qu'un service déclaré apporte à son composant : son état
// (directory.ServiceState), dans les mots du visiteur. Celui dont la machine
// ne signale plus (observed faux) est une panne, et elle compte : sinon un
// composant fait de ces seuls services disparaîtrait de la page publique
// pendant la panne. Si c'est le lien entre Kagu et la machine qui est
// coupé, la machine saine passe pour tombée : un incident, ou une sonde
// membre du composant, dit la vérité. Un service dont rien ne dit l'état
// (ses conteneurs n'ont jamais tourné, ou il n'a qu'un binaire, qu'aucun
// agent ne regarde encore) n'apporte rien.
func declaredServiceState(found directory.Service, containersByUnit map[string][]container.Container, observed, busy bool) (State, bool) {
	if !observed {
		return StateDown, true
	}
	containers := []container.Container{}
	for _, unit := range found.Units {
		containers = append(containers, containersByUnit[unit.ID]...)
	}
	state, known := directory.ServiceState(found, containers, observed, busy)
	if !known {
		return StateUnknown, false
	}
	return publicStateOf(state), true
}

// publicStateOf traduit l'état d'un service pour le visiteur : en marche,
// opérationnel ; l'orange (revenu à la version d'avant, attend une décision) et
// le geste en cours (le service se redéploie, il peut ne pas répondre),
// dégradé ; tout ce qui ne sert pas (en échec, arrêté, retiré, jamais
// déployé), une panne : pour le visiteur, il ne répond pas.
func publicStateOf(state directory.State) State {
	switch state {
	case directory.LifeRunning:
		return StateOperational
	case directory.LifeRolledBack, directory.LifeAwaitingDecision, directory.StateInProgress:
		return StateDegraded
	}
	return StateDown
}

// Une tâche en retard ou en échec dégrade : ce qu'elle fait n'est pas
// fait, mais le service, lui, répond encore.
func heartbeatState(found heartbeat.Heartbeat) (State, bool) {
	switch found.Status {
	case heartbeat.StatusLate, heartbeat.StatusFailed:
		return StateDegraded, true
	case heartbeat.StatusOnTime, heartbeat.StatusStarted:
		return StateOperational, true
	}
	return StateUnknown, false
}

// Une sonde hors ligne est une panne. Dégradée, ou en ligne avec un
// certificat à renouveler ou expiré, elle dégrade : la cible répond, on
// ne peut plus prouver à qui on parle, ou plus pour longtemps.
func probeState(found probe.Probe, now time.Time) (State, bool) {
	switch found.Status {
	case probe.StatusDown:
		return StateDown, true
	case probe.StatusDegraded:
		return StateDegraded, true
	case probe.StatusUp:
		if certificateDegrades(found.Certificate, now) {
			return StateDegraded, true
		}
		return StateOperational, true
	}
	return StateUnknown, false
}

// facts est ce que les composants lisent des objets : tout d'un coup,
// rangé par identifiant, pour ne pas relire la base membre par membre.
type facts struct {
	machines map[string]machine.Status
	// Les services de l'annuaire, et pour chaque unité les conteneurs vivants
	// qui lui sont rattachés : un conteneur recréé change d'identifiant, pas
	// d'unité.
	declared         map[string]directory.Service
	containersByUnit map[string][]container.Container
	// Les services dont le verrou est pris : un geste est en cours.
	busy       map[string]bool
	heartbeats map[string]heartbeat.Heartbeat
	probes     map[string]probe.Probe
	now        time.Time
}

// observed dit si la machine signale encore ; une machine inconnue ne le
// fait pas.
func (f facts) observed(machineID string) bool {
	found, ok := f.machines[machineID]
	return ok && machine.Observed(found, f.now)
}

// fill donne à chaque membre son nom et ce qu'il apporte.
func (f facts) fill(member *Member) {
	member.Present = true
	switch member.Kind {
	case KindMachine:
		found, ok := f.machines[member.ID]
		if !ok {
			member.Present = false
			return
		}
		member.Name = found.Name
		member.State, member.Counts = machineState(found)
	case KindService:
		found, ok := f.declared[member.ID]
		if !ok {
			member.Present = false
			return
		}
		member.Name = found.Name
		if found.Title != "" {
			member.Name = found.Title
		}
		member.State, member.Counts = declaredServiceState(found, f.containersByUnit, f.observed(found.MachineID), f.busy[found.ID])
	case KindHeartbeat:
		found, ok := f.heartbeats[member.ID]
		if !ok {
			member.Present = false
			return
		}
		member.Name = found.Name
		member.State, member.Counts = heartbeatState(found)
	case KindProbe:
		found, ok := f.probes[member.ID]
		if !ok {
			member.Present = false
			return
		}
		member.Name = found.Name
		member.State, member.Counts = probeState(found, f.now)
	}
}

// derive rend le pire des objets qui comptent ; Unknown quand aucun ne
// compte.
func derive(members []Member) State {
	states := make([]State, 0, len(members))
	for _, member := range members {
		if member.Present && member.Counts {
			states = append(states, member.State)
		}
	}
	return Worst(states)
}

// override rend l'état imposé par les incidents qui s'appliquent au
// composant : le pire d'entre eux ; Unknown quand aucun ne le touche.
func override(componentID string, open []Incident) State {
	states := []State{}
	for _, incident := range open {
		if !incident.Applies() {
			continue
		}
		for _, touched := range incident.Components {
			if touched.ID == componentID {
				states = append(states, incident.Impact.State())
			}
		}
	}
	return Worst(states)
}

// effective est ce que le public voit : l'incident d'abord, l'état dérivé
// sinon.
func effective(derived, imposed State) State {
	if imposed != StateUnknown {
		return imposed
	}
	return derived
}
