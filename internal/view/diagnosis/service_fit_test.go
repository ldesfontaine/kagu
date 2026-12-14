package diagnosis

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func bulkyRun(id string, lines int) Run {
	run := Run{ID: id, State: "failed", Output: Output{State: StateObserved}}
	for index := range lines {
		run.Output.Lines = append(run.Output.Lines, OutputLine{Text: fmt.Sprintf("%s %03d %s", id, index, strings.Repeat("z", 200))})
	}
	return run
}

func bulkyDocument() ServiceDocument {
	last, failure := bulkyRun("last", 300), bulkyRun("failure", 300)
	document := ServiceDocument{
		Schema:    Schema,
		Gesture:   ServiceGesture{State: GestureIdle, Run: &last, Failure: &failure, Steps: []StepLine{}},
		Orders:    Orders{State: StateObserved, Runs: []Run{bulkyRun("old", 20)}},
		Health:    Health{State: StateObserved, Units: []HealthLine{{Unit: "app", State: "running"}}},
		Alerts:    Alerts{State: StateObserved, Open: []AlertLine{{ID: 1, Kind: "service_rolled_back"}}},
		Logs:      Logs{State: StateObserved},
		Truncated: []string{},
	}
	for index := range 3 {
		document.Logs.Captures = append(document.Logs.Captures, Capture{
			Unit: "app", CapturedAt: time.Unix(int64(1000-index), 0), Lines: []string{fmt.Sprintf("capture %d", index), strings.Repeat("y", 8000)},
		})
	}
	return document
}

// Même quand le reste ne suffit pas, le dossier tient à MaxServiceBytes : les
// sections partent dans l'ordre de la règle, puis la tête de la sortie ; le
// dernier échec garde sa fin et l'extrait du dernier échec reste.
func TestServiceFit_CutsInTheOrderOfTheRuleAndKeepsTheLastFailure(t *testing.T) {
	document := bulkyDocument()
	if document.size() < 100<<10 {
		t.Fatalf("le banc doit dépasser 100 Kio : %d", document.size())
	}

	fitted := document.fit()

	if fitted.size() > MaxServiceBytes {
		t.Fatalf("%d octets, %d au plus", fitted.size(), MaxServiceBytes)
	}
	want := []string{SectionOrders, SectionOlderLogs, SectionHealth, SectionAlerts, SectionOutput}
	if !slices.Equal(fitted.Truncated, want) {
		t.Errorf("truncated %v, attendu %v", fitted.Truncated, want)
	}
	if len(fitted.Logs.Captures) != 1 || fitted.Logs.Captures[0].Lines[0] != "capture 0" {
		t.Errorf("l'extrait le plus récent reste : %+v", fitted.Logs.Captures)
	}
	lines := fitted.Gesture.Failure.Output.Lines
	if len(lines) == 0 || !strings.HasPrefix(lines[len(lines)-1].Text, "failure 299") {
		t.Errorf("la fin de la sortie du dernier échec reste : %d lignes", len(lines))
	}
	if len(document.Gesture.Failure.Output.Lines) != 300 || len(document.Logs.Captures) != 3 {
		t.Errorf("le dossier reçu est modifié")
	}
}

// Un dossier qui tient n'est pas touché, et ne nomme rien.
func TestServiceFit_LeavesASmallDocumentAlone(t *testing.T) {
	document := ServiceDocument{Schema: Schema, Orders: Orders{State: StateObserved, Runs: []Run{}}, Truncated: []string{}}
	if fitted := document.fit(); len(fitted.Truncated) != 0 {
		t.Errorf("truncated %v", fitted.Truncated)
	}
}

// Le dossier rendu à un jeton ne garde aucun texte de tiers, et l'original
// n'est pas modifié.
func TestServiceWithoutThirdPartyText_DoesNotTouchTheOriginal(t *testing.T) {
	document := bulkyDocument()
	document.Gesture.Steps = []StepLine{{Key: "step.x", Detail: "secret?"}}

	held := document.withoutThirdPartyText()

	if held.Gesture.Run.Output.State != StateWithheld || held.Gesture.Failure.Output.State != StateWithheld ||
		held.Gesture.Steps[0].Detail != "" || held.Orders.Runs[0].Output.State != StateWithheld {
		t.Errorf("rendu à un jeton : %+v", held.Gesture)
	}
	if len(document.Gesture.Run.Output.Lines) != 300 || document.Gesture.Steps[0].Detail != "secret?" {
		t.Errorf("l'original est modifié")
	}
}
