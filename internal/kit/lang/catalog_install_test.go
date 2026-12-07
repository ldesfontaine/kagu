package lang

import (
	"slices"
	"strings"
	"testing"
)

// R-D5-13, R-ADR-6 : chaque refus de « Installer le proxy » dit sa raison à
// l'opérateur, en français et en anglais, et la dit avec le mot du
// vocabulaire (« proxy », jamais « Traefik » dans un refus : le modèle est
// remplaçable). Les clés sont proposées (PREP-T07-01.md §6, P7) ; avec le
// refus, la clé de la fiche de la machine (« Proxy déjà en place »).
func TestR_D5_13_TheInstallRefusalsAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"catalog.proxy_ports_taken", "catalog.proxy_ports_unknown", "catalog.proxy_present",
		"catalog.model_unknown", "catalog.environment_not_base",
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range keys {
			if !slices.Contains(catalog.Keys(), key) || strings.TrimSpace(catalog.Get(key)) == "" {
				t.Errorf("%s has no text for %s", code, key)
			}
		}
		if text := catalog.Get("catalog.proxy_ports_taken"); !strings.Contains(text, "80") || !strings.Contains(text, "443") {
			t.Errorf("%s catalog.proxy_ports_taken = %q: the refusal names the ports", code, text)
		}
	}
	if text := catalogs[French].Get("catalog.proxy_ports_taken"); strings.Contains(strings.ToLower(text), "traefik") {
		t.Errorf("the refusal names a product that the model may replace: %q", text)
	}
}
