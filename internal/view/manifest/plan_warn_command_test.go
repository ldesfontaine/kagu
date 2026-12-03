package manifest_test

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// manifest.warn_command (ARB-19, R-C1-11, W-M8) : la clé du signal des
// commandes, écrite en toutes lettres pour que le test tienne la clé.
const keyWarnCommand = "manifest.warn_command"

// wikiAppPorts : la ligne de l'unité app du service wiki (compose) dans
// l'export du banc ; un champ s'ajoute juste après.
const wikiAppPorts = "                ports: [\"8080:3000/tcp\", \"80\"]\n"

// withAppField ajoute une ligne à l'unité app de wiki.
func withAppField(t *testing.T, b *bench, exported, field string) (string, manifest.Plan) {
	t.Helper()
	text := replaceOnce(t, exported, wikiAppPorts, wikiAppPorts+"                "+field+"\n")
	plan := b.plan(t, text, false)
	if !plan.Applicable() {
		t.Fatalf("%s: problems %v", field, problemKeys(plan))
	}
	return text, plan
}

func commandWarnings(plan manifest.Plan) []string {
	found := []string{}
	for _, warning := range plan.Warnings {
		if warning.Key == keyWarnCommand {
			found = append(found, string(warning.Kind)+"/"+warning.Name)
		}
	}
	return found
}

// R-C1-11 (ARB-19) : command et entrypoint ajoutés ou changés font passer
// manifest.warn_command en tête du plan, sur le service qui les porte ; le
// même fichier rejoué, sans changement, ne crie pas.
func TestR_C1_11_ACommandRaisesItsSignal(t *testing.T) {
	for _, field := range []string{`command: ["node", "server.js"]`, `entrypoint: ["/sbin/tini", "--"]`} {
		t.Run(field, func(t *testing.T) {
			b, exported := seeded(t)
			text, plan := withAppField(t, b, exported, field)
			if got := commandWarnings(plan); !slices.Equal(got, []string{"service/docs/production/wiki"}) {
				t.Fatalf("added: %v (all: %v)", got, warningLines(plan))
			}
			b.apply(t, text, false)
			again := string(b.export(t))
			if got := commandWarnings(b.plan(t, again, false)); len(got) != 0 {
				t.Fatalf("an unchanged command raises %v", got)
			}
			// L'export écrit les arguments à sa façon : seul le texte change.
			var changed string
			if field == `command: ["node", "server.js"]` {
				changed = replaceOnce(t, again, "server.js", "evil.js")
			} else {
				changed = replaceOnce(t, again, "/sbin/tini", "/tmp/x")
			}
			if got := commandWarnings(b.plan(t, changed, false)); !slices.Equal(got, []string{"service/docs/production/wiki"}) {
				t.Fatalf("changed: %v", got)
			}
		})
	}
}

// Le signal des commandes passe après ceux des dépôts (nouveau, puis local),
// dans l'ordre de C1 (W-M8).
func TestR_C1_11_TheCommandSignalComesAfterTheNewRegistry(t *testing.T) {
	keys := manifest.WarningKeys()
	command := slices.Index(keys, keyWarnCommand)
	if command != slices.Index(keys, manifest.KeyWarnRegistryLocal)+1 ||
		slices.Index(keys, manifest.KeyWarnRegistryLocal) != slices.Index(keys, manifest.KeyWarnNewRegistry)+1 || command > slices.Index(keys, manifest.KeyWarnProbePrivate) {
		t.Fatalf("order %v", keys)
	}
}
