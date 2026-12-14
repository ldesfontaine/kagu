package diagnosis

import "github.com/ldesfontaine/kagu/internal/fact/machine"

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

// Field est un texte qui peut manquer : observed et son texte, not_observed
// quand la machine ne l'a pas dit.
type Field struct {
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

func subjectOf(found machine.Status) Subject {
	return Subject{
		ID:           found.ID,
		Name:         found.Name,
		Labels:       Labels{Role: string(found.Role)},
		Hostname:     fieldOf(found.Hostname),
		OS:           fieldOf(found.OS),
		AgentVersion: fieldOf(found.Agent.Version),
	}
}

func fieldOf(text string) Field {
	if text == "" {
		return Field{State: StateNotObserved}
	}
	return Field{State: StateObserved, Text: text}
}
