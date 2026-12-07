package lang

import (
	"slices"
	"strings"
	"testing"
)

// T07-10, R-ADR-6 : la route à coller et la fiche « Proxy » se disent par le
// catalogue, en français et en anglais. Les clés sont proposées (PREP-T07-10.md
// §2.4). Le texte à coller lui-même ne passe pas par le catalogue : il est
// rendu par internal/fact/proxyroute, sans prose.
func TestR_ADR_6_TheRouteSentencesAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"address.route_title", "address.route_file", "address.route_labels", "address.route_server", "address.route_site",
		"address.route_unknown", "address.route_port_unknown", "address.route_unsafe",
		"address.route_note_loopback", "address.route_note_certificate_nginx", "address.route_note_certificate_caddy",
		"machine.proxy_title", "machine.proxy_in_place",
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range keys {
			if !slices.Contains(catalog.Keys(), key) || strings.TrimSpace(catalog.Get(key)) == "" {
				t.Errorf("%s n'a pas de texte pour %s", code, key)
			}
		}
	}
	if got := catalogs[French].Get("machine.proxy_in_place"); got != "Proxy déjà en place" {
		t.Errorf("machine.proxy_in_place = %q, le libellé de la fiche (D5, B1) est « Proxy déjà en place »", got)
	}
}

// Le vocabulaire d'écran (05-vocabulaire.md) : « mode », « observé », « géré »,
// « libre » ne s'affichent jamais. La route dit « Vérifiée seulement » pour
// l'adresse, jamais « observée ».
func TestR_ADR_6_TheRouteSentencesUseNoForbiddenWord(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"mode", "observé", "observée", "géré", "gérée", "libre"}
	for _, key := range catalogs[French].Keys() {
		if !strings.HasPrefix(key, "address.route_") && key != "machine.proxy_title" && key != "machine.proxy_in_place" {
			continue
		}
		for _, word := range strings.Fields(strings.ToLower(catalogs[French].Get(key))) {
			if slices.Contains(forbidden, strings.Trim(word, ".,;:()«»")) {
				t.Errorf("%s dit %q : %s", key, word, catalogs[French].Get(key))
			}
		}
	}
}
