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
// quand la machine ne l'a pas dit, withheld quand le lecteur ne le reçoit
// pas.
type Field struct {
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

// ThirdParty nomme un champ du document dont le texte vient d'ailleurs, et la
// source de la liste d'A4 sous laquelle il sortira marqué (T11-02). Tant que
// la marque n'existe pas, un jeton ne reçoit pas ces champs : la personne les
// lit.
type ThirdParty struct {
	Path   string
	Source string
}

// ThirdPartyFields : les champs de tiers du dossier d'une machine.
var ThirdPartyFields = []ThirdParty{
	{Path: "subject.hostname", Source: "host_name"},
	{Path: "subject.os", Source: "host_name"},
	{Path: "subject.agent_version", Source: "host_name"},
	{Path: "orders.runs[].output", Source: "command_output"},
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

// WithoutThirdPartyText rend le document sans les textes de ThirdPartyFields,
// chacun dit withheld : ce qu'un jeton reçoit tant que la marque non fiable
// n'existe pas. Le document reçu n'est pas modifié.
func (d Document) WithoutThirdPartyText() Document {
	withheld := Field{State: StateWithheld}
	d.Subject.Hostname, d.Subject.OS, d.Subject.AgentVersion = withheld, withheld, withheld
	runs := make([]Run, 0, len(d.Orders.Runs))
	for _, run := range d.Orders.Runs {
		run.Output = Output{State: StateWithheld}
		runs = append(runs, run)
	}
	d.Orders.Runs = runs
	return d
}
