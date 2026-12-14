package diagnosis

import (
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// SetCustom : les droits que l'agent tient ne sont aucun des jeux.
const SetCustom = "custom"

// Rights : les droits que l'agent a rapportés de son fichier, leurs
// échéances, et ceux qui ne s'exercent pas sur la machine, avec la raison que
// l'agent a donnée. Le dossier nomme ce qui manque ; la ligne qui le pose est
// un geste de la personne, il ne la porte pas (R-G1-8).
type Rights struct {
	State         string          `json:"state"`
	Set           string          `json:"set,omitempty"`
	ReportedAt    time.Time       `json:"reported_at,omitzero"`
	AgeSeconds    *int64          `json:"age_seconds"`
	Held          []HeldRight     `json:"held"`
	Unexercisable []Unexercisable `json:"unexercisable"`
}

// HeldRight : un droit porté, avec son échéance quand il en a une.
type HeldRight struct {
	Name  string    `json:"name"`
	Until time.Time `json:"until,omitzero"`
}

// Unexercisable : un droit porté qui ne peut pas s'exercer, et pourquoi.
type Unexercisable struct {
	Right  string `json:"right"`
	Reason string `json:"reason"`
}

// rightsOf : sans agent actif, ou tant qu'il n'a pas rapporté ses droits,
// aucun droit n'est observé.
func rightsOf(agent machine.Agent, now time.Time) Rights {
	if !agent.IsActive() || agent.ReportedAt.IsZero() {
		return Rights{State: StateNotObserved, Held: []HeldRight{}, Unexercisable: []Unexercisable{}}
	}
	rights := Rights{
		State:         StateObserved,
		ReportedAt:    agent.ReportedAt.UTC(),
		AgeSeconds:    ageSeconds(agent.ReportedAt, now),
		Held:          []HeldRight{},
		Unexercisable: []Unexercisable{},
	}
	set, isSet := agentpolicy.SetOf(agent.Capabilities, agent.RightsUntil)
	switch {
	case agent.PolicySource == agentpolicy.SourceRefused:
		rights.Set = agentpolicy.SourceRefused
	case isSet:
		rights.Set = string(set)
	default:
		rights.Set = SetCustom
	}
	end := action.OrderEnd(now)
	for _, capability := range agent.Capabilities {
		rights.Held = append(rights.Held, HeldRight{Name: capability.Name, Until: agent.RightsUntil[capability.Name].UTC()})
		if fit := agent.Fit(capability.Name, "", end); fit.State == agentpolicy.FitUnavailable {
			rights.Unexercisable = append(rights.Unexercisable, Unexercisable{Right: capability.Name, Reason: fit.Reason})
		}
	}
	return rights
}
