package lang

import (
	"strings"
	"testing"
)

// R-D2-11 (étape 6) : l'écran d'un échec dit sa bande et sa première sortie,
// dans chaque langue. Les deux autres sorties (fail.terminal, fail.agent)
// n'ont pas encore de fiche livrée : aucune clé, rien à afficher (D2 §9).
func TestR_D2_11_TheFirstExitIsWritten(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// Les mots de 06-interface.md §6 et §7, en français.
	french := map[string]string{
		"fail.why":             "voir pourquoi",
		"service.first_failed": "la première version n'a pas tenu",
		"service.rolled_back":  "n'a pas tenu",
	}
	for _, code := range Codes() {
		for key, want := range french {
			text := catalogs[code].Get(key)
			if strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s is missing", code, key)
				continue
			}
			if code == "fr" && !strings.Contains(strings.ToLower(text), want) {
				t.Errorf("fr: %s = %q, want %q in it", key, text, want)
			}
		}
		for _, later := range []string{"fail.terminal", "fail.agent"} {
			if text := catalogs[code].Get(later); !strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s = %q, but its sheet is not delivered yet (D2 §9)", code, later, text)
			}
		}
	}
}
