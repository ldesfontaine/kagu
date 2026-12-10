package lang

import (
	"strings"
	"testing"
)

// T06-26 (PREP-T06-26.md) : l'onglet Variables dit « tiré sur la machine »
// pour un secret birth = generated (D3 §5) ; le libellé vit sous variables.,
// dans chaque catalogue (sa clé est un point ouvert, P11).
func TestR_D3_3_TheTabSaysDrawnOnTheMachine(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	french, english := catalogs[French], catalogs[English]
	var keys []string
	for _, key := range french.Keys() {
		if strings.HasPrefix(key, "variables.") && strings.Contains(french.Get(key), "tiré sur la machine") {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		t.Fatal("no variables.* label says « tiré sur la machine »")
	}
	for _, key := range keys {
		if strings.HasPrefix(english.Get(key), "[") {
			t.Errorf("%s has no English label", key)
		}
	}
}

// R-D3-5 et D3 §6 : le refus secret_would_orphan_data dit quoi faire :
// restaurer le .env depuis une sauvegarde, ou saisir la valeur que la base
// attend. Il ne promet pas de tirer.
func TestR_D3_5_TheOrphanRefusalSaysWhatToDo(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	const key = "action.reason_secret_would_orphan_data"
	expected := map[Code][]string{
		French:  {".env", "restaur", "saisi"},
		English: {".env", "restor", "type"},
	}
	for code, words := range expected {
		text := catalogs[code].Get(key)
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: no %s", code, key)
			continue
		}
		for _, word := range words {
			if !strings.Contains(text, word) {
				t.Errorf("%s %s does not say %q: %q", code, key, word, text)
			}
		}
	}
}
