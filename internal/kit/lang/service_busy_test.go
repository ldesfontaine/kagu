package lang

import (
	"strings"
	"testing"
)

// R-D1-6 : le refus du verrou par service se dit dans chaque langue, avec
// les mots de la fiche (« un geste est en cours sur ce service »).
func TestR_D1_6_TheBusyRefusalIsWritten(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[Code]string{"fr": "un geste est en cours sur ce service", "en": "in progress on this service"}
	for _, code := range Codes() {
		text := catalogs[code].Get("deploy.service_busy")
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: deploy.service_busy is missing", code)
			continue
		}
		if want, ok := wants[code]; ok && !strings.Contains(strings.ToLower(text), want) {
			t.Errorf("%s: deploy.service_busy = %q, want %q in it", code, text, want)
		}
	}
}
