package manifest

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// health.test (T06-08) lance aussi une commande dans le conteneur : son
// ajout ou son changement sonne comme command (ARB-19). Le fichier d'apply
// ne porte pas encore health (ticket d'entrée des champs de T06-08,
// ARB-48) : le juge se prouve ici, sur les définitions.
func TestR_C1_11_AHealthTestRaisesTheCommandSignal(t *testing.T) {
	withTest := func(arguments ...string) directory.UnitDefinition {
		return directory.UnitDefinition{Name: "app", Health: &agentwire.ComposeHealth{Test: arguments}}
	}
	cases := []struct {
		name          string
		before, after directory.UnitDefinition
		want          bool
	}{
		{"ajouté", directory.UnitDefinition{Name: "app"}, withTest("curl", "-f", "http://localhost/"), true},
		{"changé", withTest("curl", "-f", "http://localhost/"), withTest("sh", "-c", "id"), true},
		{"inchangé", withTest("curl", "-f", "http://localhost/"), withTest("curl", "-f", "http://localhost/"), false},
		{"retiré", withTest("curl", "-f", "http://localhost/"), directory.UnitDefinition{Name: "app"}, false},
		{"commande retirée", directory.UnitDefinition{Name: "app", Command: []string{"serve"}}, directory.UnitDefinition{Name: "app"}, false},
	}
	for _, c := range cases {
		if _, changed := changedCommand(c.before, c.after); changed != c.want {
			t.Errorf("%s: changed %v, want %v", c.name, changed, c.want)
		}
	}
}
