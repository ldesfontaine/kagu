package lang

import (
	"strings"
	"testing"
)

// R-D1-16 : le refus d'un registre local se dit dans chaque langue ; en
// français, c'est la question que la personne voit avant de confirmer.
func TestR_D1_16_TheLocalRegistryRefusalIsTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[Code]string{"fr": "ta machine ou ton réseau"}
	for _, code := range Codes() {
		text := catalogs[code].Get("directory.registry_local")
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: directory.registry_local is missing", code)
			continue
		}
		if want, ok := wants[code]; ok && !strings.Contains(text, want) {
			t.Errorf("%s: directory.registry_local = %q, want %q in it", code, text, want)
		}
	}
}
