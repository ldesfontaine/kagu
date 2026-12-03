package directory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Les graphes de agentwire (testdata/compose/depends_on/graphs.json) : le
// cycle n'a qu'une définition, celle d'agentwire ; l'annuaire l'appelle.
var dependsOnGraphs = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "depends_on", "graphs.json")

type dependsOnCase struct {
	Name  string `json:"name"`
	Cycle bool   `json:"cycle"`
	Units []struct {
		Name      string   `json:"name"`
		DependsOn []string `json:"depends_on"`
	} `json:"units"`
}

func readDependsOnCases(t *testing.T) []dependsOnCase {
	t.Helper()
	content, err := os.ReadFile(dependsOnGraphs) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	var cases []dependsOnCase
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// R-D1-3 (ARB-48) : à la déclaration, un cycle entre les unités d'un service
// est refusé directory.depends_on_invalid, comme le rendu le refuse
// (ErrComposeDependsOn) : même graphes, même verdict.
func TestR_D1_3_ADependsOnCycleIsRefusedAtTheDeclaration(t *testing.T) {
	for _, c := range readDependsOnCases(t) {
		definition := composeDefinition()
		definition.Units = nil
		for _, unit := range c.Units {
			definition.Units = append(definition.Units, UnitDefinition{Name: unit.Name, Image: "ghcr.io/exemple/" + unit.Name, Version: "1.0", DependsOn: unit.DependsOn})
		}
		err := definition.Complete().Validate()
		key, _ := refusal.KeyOf(err)
		if c.Cycle && key != keyDependsOnInvalid {
			t.Errorf("%s: %v (key %q), want %s", c.Name, err, key, keyDependsOnInvalid)
		}
		if !c.Cycle && err != nil {
			t.Errorf("%s: %v, want none", c.Name, err)
		}
	}
}

// Un seul lien de plus ferme la boucle : le service sans ce lien est
// accepté (témoin), le même avec lui est refusé.
func TestR_D1_3_OneMoreLinkThatClosesTheLoopIsTheOnlyRefusal(t *testing.T) {
	definition := composeDefinition()
	definition.Units[0].DependsOn = []string{"db"}
	if err := definition.Complete().Validate(); err != nil {
		t.Fatalf("the control (app waits for db): %v", err)
	}
	definition.Units[1].DependsOn = []string{"app"}
	err := definition.Complete().Validate()
	if key, _ := refusal.KeyOf(err); key != keyDependsOnInvalid {
		t.Fatalf("db waits for app too: %v (key %q), want %s", err, key, keyDependsOnInvalid)
	}
}
