package manifest_test

import (
	"context"
	"strings"
	"testing"
)

// R-D3-12 : l'aide d'un réglage est une clé de l'unité du fichier d'apply
// (env_help) : l'export l'écrit, relu il ne change rien, et un fichier qui la
// change est un changement. Sans elle, un apply effacerait l'aide que « Coller
// un .env » a posée.
func TestR_D3_12_TheHelpOfASettingSurvivesAnExportAndIsAChangeWhenItMoves(t *testing.T) {
	b := newBench(t)
	b.seed(t, false)
	definition := b.withFields(t)
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].EnvHelp = map[string]string{"APP_URL": "Adresse publique du site"}
		}
	}
	if _, err := b.directory.UpdateService(context.Background(), wikiID, definition); err != nil {
		t.Fatal(err)
	}
	exported := string(b.export(t))
	app := wikiUnits(t, exported)["app"]
	help, _ := app["env_help"].(map[string]any)
	if help["APP_URL"] != "Adresse publique du site" {
		t.Fatalf("env_help %#v:\n%s", app["env_help"], exported)
	}
	if plan := b.plan(t, exported, false); len(plan.Problems) > 0 || len(plan.Changes) > 0 {
		t.Fatalf("the export must read back as a no-op: problems %+v, changes %v", plan.Problems, changeLabels(plan))
	}

	changed := strings.Replace(exported, "Adresse publique du site", "Une autre phrase", 1)
	if plan := b.plan(t, changed, false); len(plan.Changes) == 0 {
		t.Fatal("a changed help is not a change")
	}
}
