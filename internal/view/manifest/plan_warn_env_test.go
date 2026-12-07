package manifest_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// envSecretLines rend les signaux de noms de secret du plan, « objet nom ».
func envSecretLines(plan manifest.Plan) []string {
	found := []string{}
	for _, warning := range plan.Warnings {
		if warning.Key == manifest.KeyWarnEnvSecret {
			found = append(found, warning.Name+" "+warning.Value)
		}
	}
	return found
}

// FIX-DEC-ENV-SECRET (ARB-62 §3.3, R-SEC-8) : une clé d'env qui sent le
// secret est acceptée et signalée, sans sa valeur ; TZ ne dit rien ; rejouée
// telle quelle, elle ne sonne plus, changée, elle sonne.
func TestR_SEC_8_AnEnvKeyThatSmellsSecretIsSignalledNotRefused(t *testing.T) {
	b, exported := seeded(t)
	const value = "hunter2-do-not-leak"
	withEnv := func(env string) string {
		return replaceOnce(t, exported, wikiAppPorts, wikiAppPorts+"                env:\n"+env)
	}

	plan := b.plan(t, withEnv("                  POSTGRES_PASSWORD: "+value+"\n                  TZ: Europe/Paris\n"), false)
	if !plan.Applicable() {
		t.Fatalf("the declaration is refused: %v", problemKeys(plan))
	}
	if got := envSecretLines(plan); !slices.Equal(got, []string{"docs/production/wiki POSTGRES_PASSWORD"}) {
		t.Fatalf("signals %v (all: %v)", got, warningLines(plan))
	}
	if strings.Contains(strings.Join(warningLines(plan), "\n"), value) {
		t.Fatal("the warning carries the value")
	}

	calm := b.plan(t, withEnv("                  TZ: Europe/Paris\n"), false)
	if got := envSecretLines(calm); len(got) != 0 {
		t.Fatalf("TZ raises %v", got)
	}

	text := withEnv("                  POSTGRES_PASSWORD: " + value + "\n")
	b.apply(t, text, false)
	again := string(b.export(t))
	if got := envSecretLines(b.plan(t, again, false)); len(got) != 0 {
		t.Fatalf("an unchanged variable raises %v", got)
	}
	changed := replaceOnce(t, again, value, "another-value")
	if got := envSecretLines(b.plan(t, changed, false)); len(got) != 1 {
		t.Fatalf("a changed value raises %v", got)
	}
}
