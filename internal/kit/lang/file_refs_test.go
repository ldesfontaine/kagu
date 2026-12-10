package lang

import (
	"strings"
	"testing"
)

// T06-33 (PREP-T06-33.md) : les deux refus des références ont leur phrase
// dans chaque catalogue. directory.file_ref_unknown dit que le nom cité doit
// être une variable secrète du service ; action.reason_variable_missing dit
// que la valeur manque au .env de la machine, et quoi faire.
func TestR_D4_5_BothReferenceRefusalsAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]map[Code][]string{
		// Pas la forme {{…}} : un catalogue n'écrit aucune accolade
		// (lang.go, expand), P10.
		"directory.file_ref_unknown": {
			French:  {"variable secrète"},
			English: {"secret variable"},
		},
		"action.reason_variable_missing": {
			French:  {".env", "valeur"},
			English: {".env", "value"},
		},
	}
	for key, byCode := range expected {
		for code, words := range byCode {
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
}
