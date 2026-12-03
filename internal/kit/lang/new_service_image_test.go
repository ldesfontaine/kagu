package lang

import (
	"strings"
	"testing"
)

// T06-13 : « Sans proxy, le service n'est joignable que par le port publié »
// (R-ADR-3, service.port_only : le port, puis la machine).
func TestR_ADR_3_WithoutProxyTheScreenSaysPortOnly(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		text := catalogs[code].Get("service.port_only")
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: service.port_only is missing", code)
			continue
		}
		if got := strings.Count(text, "%"); got != 2 {
			t.Errorf("%s: service.port_only takes %d values, want 2 (port, machine): %q", code, got, text)
		}
	}
}

// Piège du ticket : l'exemple de port ne propose plus 8080:80, le port de
// serve (R-D1-11) ; il reste valable (shape.Port) et loin de 8080.
func TestR_D1_11_NoPortExampleSuggests8080(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		for _, key := range []string{"directory.unit_ports_placeholder", "directory.unit_ports_help", "directory.ports_invalid"} {
			if text := catalogs[code].Get(key); strings.Contains(text, "8080") {
				t.Errorf("%s: %s still suggests 8080: %q", code, key, text)
			}
		}
	}
}
