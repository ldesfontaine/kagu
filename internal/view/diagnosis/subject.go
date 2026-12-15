package diagnosis

import (
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Subject : la machine. Son nom est celui que la personne a posé ; le nom
// d'hôte, le système et la version de l'agent viennent de la machine
// elle-même : ce sont des champs de tiers (R-G1-4).
type Subject struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Labels       Labels `json:"labels"`
	Hostname     Field  `json:"hostname"`
	OS           Field  `json:"os"`
	AgentVersion Field  `json:"agent_version"`
}

// Labels : ce que la personne a dit de la machine.
type Labels struct {
	Role string `json:"role"`
}

// Field est un texte de tiers qui peut manquer : observed et son texte
// marqué, not_observed quand la machine ne l'a pas dit.
type Field struct {
	State string          `json:"state"`
	Text  *untrusted.Text `json:"text,omitempty"`
}

func subjectOf(found machine.Status, catalog lang.Catalog) Subject {
	return Subject{
		ID:           found.ID,
		Name:         found.Name,
		Labels:       Labels{Role: string(found.Role)},
		Hostname:     fieldOf(found.Hostname, catalog),
		OS:           fieldOf(found.OS, catalog),
		AgentVersion: fieldOf(found.Agent.Version, catalog),
	}
}

// fieldOf : ce que la machine dit d'elle-même sort sous la source host_name
// (R-G1-4).
func fieldOf(text string, catalog lang.Catalog) Field {
	if text == "" {
		return Field{State: StateNotObserved}
	}
	return Field{State: StateObserved, Text: markedIfAny(untrusted.HostName, text, catalog)}
}
