package deploy_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Les graphes d'agentwire : l'annuaire et le rendu du serveur lisent les
// mêmes (testdata/compose/depends_on/graphs.json).
var dependsOnGraphs = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "depends_on", "graphs.json")

// R-D1-3 (ARB-48) : une déclaration qui a échappé à la validation (annuaire
// écrit avant T06-36, base éditée) et qui ferme une boucle ne se rend pas :
// le serveur refuse avec la clé de l'annuaire, aucun fichier ne part. Le
// refus vient d'agentwire (ErrComposeDependsOn), pas d'un second juge.
func TestR_D1_3_ADependsOnCycleIsRefusedAtTheServerRender(t *testing.T) {
	content, err := os.ReadFile(dependsOnGraphs) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string `json:"name"`
		Cycle bool   `json:"cycle"`
		Units []struct {
			Name      string   `json:"name"`
			DependsOn []string `json:"depends_on"`
		} `json:"units"`
	}
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		service := nextcloud()
		service.Units = nil
		for _, unit := range c.Units {
			service.Units = append(service.Units, directory.Unit{
				Name: unit.Name, Kind: directory.UnitContainer, Image: "nginx", Version: "1.27", DependsOn: unit.DependsOn,
			})
		}
		compose, _, err := deploy.Render(service, "")
		if !c.Cycle {
			if err != nil {
				t.Errorf("%s: %v, want a rendered file", c.Name, err)
			}
			continue
		}
		if key, _ := refusal.KeyOf(err); !errors.Is(err, directory.ErrDependsOnInvalid) || key != "directory.depends_on_invalid" || compose != nil {
			t.Errorf("%s: %v (key %q)\n%s", c.Name, err, key, compose)
		}
	}
}
