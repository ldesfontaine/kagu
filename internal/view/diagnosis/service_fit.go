package diagnosis

import (
	"encoding/json"
	"slices"
)

// MaxServiceBytes est la taille au-delà de laquelle le dossier d'un service
// est coupé (R-G1-5) : ce qu'une IA lit d'un coup sans se noyer.
const MaxServiceBytes = 32 << 10

// withoutThirdPartyText rend le dossier sans les textes de
// ServiceThirdPartyFields, chacun dit withheld. Le dossier reçu n'est pas
// modifié.
func (d ServiceDocument) withoutThirdPartyText() ServiceDocument {
	held := func(run *Run) *Run {
		if run == nil {
			return nil
		}
		copied := *run
		copied.Output = Output{State: StateWithheld}
		return &copied
	}
	d.Gesture.Run, d.Gesture.Failure = held(d.Gesture.Run), held(d.Gesture.Failure)
	steps := make([]StepLine, 0, len(d.Gesture.Steps))
	for _, line := range d.Gesture.Steps {
		line.Detail = ""
		steps = append(steps, line)
	}
	d.Gesture.Steps = steps
	runs := make([]Run, 0, len(d.Orders.Runs))
	for _, run := range d.Orders.Runs {
		run.Output = Output{State: StateWithheld}
		runs = append(runs, run)
	}
	d.Orders.Runs = runs
	return d
}

// fit tient le dossier à MaxServiceBytes en retirant, dans l'ordre : les
// ordres anciens, les extraits plus anciens que le dernier, la santé des
// unités, les alertes ouvertes. Le dernier échec et son extrait restent
// toujours (la personne, ou l'IA, vient les lire) ; si le reste ne suffit pas,
// seule la tête de leur sortie part. `truncated` nomme ce qui a été coupé,
// dans l'ordre de la coupe.
func (d ServiceDocument) fit() ServiceDocument {
	if d.Orders.More {
		d.cut(SectionOrders)
	}
	cuts := []struct {
		section string
		apply   func(*ServiceDocument) bool
	}{
		{SectionOrders, (*ServiceDocument).dropOrders},
		{SectionOlderLogs, (*ServiceDocument).dropOlderLogs},
		{SectionHealth, (*ServiceDocument).dropHealth},
		{SectionAlerts, (*ServiceDocument).dropAlerts},
		{SectionOutput, (*ServiceDocument).trimOutputs},
	}
	for _, step := range cuts {
		if d.size() <= MaxServiceBytes {
			break
		}
		if step.apply(&d) {
			d.cut(step.section)
		}
	}
	return d
}

// cut note qu'une section est coupée, une fois.
func (d *ServiceDocument) cut(section string) {
	if !slices.Contains(d.Truncated, section) {
		d.Truncated = append(slices.Clone(d.Truncated), section)
	}
}

// size : la taille du document tel que l'API le rend.
func (d ServiceDocument) size() int {
	written, err := json.Marshal(d)
	if err != nil {
		return 0
	}
	return len(written)
}

// Chaque coupe dit si elle a retiré quelque chose.

func (d *ServiceDocument) dropOrders() bool {
	dropped := len(d.Orders.Runs) > 0
	d.Orders.Runs = []Run{}
	return dropped
}

// dropOlderLogs ne garde que les extraits du dernier échec : ceux pris à
// l'instant du plus récent (Captures va du plus récent au plus ancien).
func (d *ServiceDocument) dropOlderLogs() bool {
	kept := d.Logs.Captures
	for index, each := range d.Logs.Captures {
		if !each.CapturedAt.Equal(d.Logs.Captures[0].CapturedAt) {
			kept = d.Logs.Captures[:index]
			break
		}
	}
	dropped := len(kept) < len(d.Logs.Captures)
	d.Logs.Captures = slices.Clone(kept)
	return dropped
}

func (d *ServiceDocument) dropHealth() bool {
	dropped := len(d.Health.Units) > 0
	d.Health.Units = []HealthLine{}
	return dropped
}

func (d *ServiceDocument) dropAlerts() bool {
	dropped := len(d.Alerts.Open) > 0
	d.Alerts.Open = []AlertLine{}
	return dropped
}

// trimOutputs : dernier recours, la tête de la sortie du dernier geste et du
// dernier échec part, par moitiés, jusqu'à ce que le dossier tienne ; leur
// fin reste, et un seul extrait (le plus récent).
func (d *ServiceDocument) trimOutputs() bool {
	trimmed := false
	if len(d.Logs.Captures) > 1 {
		d.Logs.Captures, trimmed = d.Logs.Captures[:1:1], true
	}
	for _, run := range []**Run{&d.Gesture.Run, &d.Gesture.Failure} {
		if *run == nil {
			continue
		}
		copied := **run
		*run = &copied
		for d.size() > MaxServiceBytes && len(copied.Output.Lines) > 1 {
			copied.Output.Lines, trimmed = slices.Clone(copied.Output.Lines[len(copied.Output.Lines)/2:]), true
		}
	}
	return trimmed
}
