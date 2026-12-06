package agentwire

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T06-36 (ARB-48) : un cycle entre les unités d'un service est refusé des
// deux côtés par une seule définition, ici. Les graphes sont dans
// testdata/compose/depends_on/graphs.json : l'annuaire (internal/domain/directory)
// et le rendu du serveur (internal/domain/deploy) lisent les mêmes.

type dependsOnGraph struct {
	Name  string `json:"name"`
	Cycle bool   `json:"cycle"`
	Units []struct {
		Name      string   `json:"name"`
		DependsOn []string `json:"depends_on"`
	} `json:"units"`
}

func readDependsOnGraphs(t *testing.T) []dependsOnGraph {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(composeGoldenDir, "depends_on", "graphs.json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	var graphs []dependsOnGraph
	if err := json.Unmarshal(content, &graphs); err != nil {
		t.Fatal(err)
	}
	return graphs
}

func (g dependsOnGraph) composeUnits() []ComposeUnit {
	units := make([]ComposeUnit, 0, len(g.Units))
	for _, unit := range g.Units {
		units = append(units, ComposeUnit{Name: unit.Name, Image: "nginx:1.27.1", DependsOn: unit.DependsOn})
	}
	return units
}

// R-D1-3 : le rendu refuse un cycle, quel que soit l'endroit où il se
// ferme ; un losange, une chaîne ou deux racines n'en sont pas.
func TestR_D1_3_ADependsOnCycleIsRefusedAtTheRender(t *testing.T) {
	graphs := readDependsOnGraphs(t)
	if len(graphs) < 8 {
		t.Fatalf("the shared graphs are %d", len(graphs))
	}
	for _, graph := range graphs {
		compose, _, err := RenderCompose("blog", "svc_1", graph.composeUnits())
		if graph.Cycle {
			if !errors.Is(err, ErrComposeDependsOn) || compose != nil {
				t.Errorf("%s: %v, want ErrComposeDependsOn and no file\n%s", graph.Name, err, compose)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v, want a rendered file", graph.Name, err)
		}
	}
}

// R-D1-2 : l'agent rend à nouveau ce qu'il relit ; un fichier signé qui
// ferme une boucle est refusé comme tout fichier qui n'est pas le nôtre. La
// dépendance de retour est écrite à la main, à la place exacte où le rendu
// l'écrirait : le témoin (c attend d) est accepté, la boucle (c attend a)
// ne l'est pas, donc le refus vient du cycle et non de la forme.
func TestR_D1_2_TheAgentRefusesAFileThatClosesALoop(t *testing.T) {
	units := []ComposeUnit{
		{Name: "a", Image: "nginx:1.27.1", DependsOn: []string{"b"}},
		{Name: "b", Image: "nginx:1.27.1", DependsOn: []string{"c"}},
		{Name: "c", Image: "nginx:1.27.1"},
		{Name: "d", Image: "nginx:1.27.1"},
	}
	rendered, _, err := RenderCompose("blog", "svc_1", units)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckCompose(string(rendered), "blog", "svc_1", nil, nil); err != nil {
		t.Fatalf("the rendered file is refused: %v", err)
	}
	const labels = "    labels:\n      kagu.service: svc_1\n      kagu.unit: c\n"
	waits := func(target string) string {
		block := "    depends_on:\n      " + target + ":\n        condition: service_started\n"
		if strings.Count(string(rendered), labels) != 1 {
			t.Fatalf("the rendered file changed shape, adapt the replacement:\n%s", rendered)
		}
		return strings.Replace(string(rendered), labels, block+labels, 1)
	}
	if err := CheckCompose(waits("d"), "blog", "svc_1", nil, nil); err != nil {
		t.Fatalf("the control (c waits for d) is refused: %v", err)
	}
	if err := CheckCompose(waits("a"), "blog", "svc_1", nil, nil); !errors.Is(err, ErrComposeNotOurs) {
		t.Fatalf("a file that closes a loop: %v, want ErrComposeNotOurs (bad_order)", err)
	}
}
