package lang

import (
	"strings"
	"testing"
)

// R-D1-16 : le refus d'un registre local et la question que la personne voit
// se disent dans chaque langue ; en français, les phrases du dossier
// (06-interface §5).
func TestR_D1_16_TheLocalRegistryRefusalIsTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string]string{
		"directory.registry_local":          "Cette image vient d'un registre sur votre machine ou votre réseau",
		"directory.registry_local_question": "Ce registre est sur votre machine ou votre réseau ?",
	}
	for _, code := range Codes() {
		for key, want := range wants {
			text := catalogs[code].Get(key)
			if strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s is missing", code, key)
				continue
			}
			if code == "fr" && !strings.Contains(text, want) {
				t.Errorf("fr: %s = %q, want %q in it", key, text, want)
			}
		}
	}
}
