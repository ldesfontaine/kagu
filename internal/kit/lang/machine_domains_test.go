package lang

import (
	"slices"
	"strings"
	"testing"
)

// T07-06 : les phrases du domaine de base et du nom public existent dans les
// deux catalogues (06-interface.md:599, :616-617, :467). Le serveur rend la clé
// et ses arguments, l'écran traduit : une clé absente s'afficherait telle
// quelle. Les clés marquées « proposée » sont celles de PREP-T07-06 §2.
func TestR_D5_6_TheBaseDomainSentencesAreInBothCatalogs(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"machine.base_domain_taken",           // 06-interface.md:599
		"machine.base_domain_set",             // 06-interface.md:616
		"machine.public_name",                 // 06-interface.md:617
		"machine.public_name_set",             // 06-interface.md:617
		"home.step_base_domain",               // 06-interface.md:467
		"machine.base_domain_invalid",         // proposée
		"machine.public_name_invalid",         // proposée
		"base_domain.generic_needs_interface", // ticket
		"address.todo_cname_record",           // proposée
		"address.todo_base_domain_cname",      // proposée
		"address.todo_base_domain_a",          // proposée
	}
	for _, code := range Codes() {
		for _, key := range keys {
			if !slices.Contains(catalogs[code].Keys(), key) {
				t.Errorf("%s : la clé %q n'a pas de phrase", code, key)
			}
		}
	}
}

// Le vocabulaire d'écran (05-vocabulaire.md:26-27) : « domaine de base » et
// « nom public » ; « nom d'hôte » est réservé à ce que la machine dit d'elle.
func TestR_D5_22_ThePublicNameIsNeverCalledAHostname(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	french := catalogs["fr"]
	for _, key := range []string{"machine.public_name", "machine.public_name_set", "machine.public_name_invalid"} {
		if !slices.Contains(french.Keys(), key) {
			t.Errorf("%s : pas de phrase", key)
			continue
		}
		text := french.Get(key)
		if strings.Contains(text, "nom d'hôte") {
			t.Errorf("%s dit « nom d'hôte » : %q", key, text)
		}
	}
	if got := french.Get("machine.base_domain_set"); got != "Donner un domaine de base" {
		t.Errorf("machine.base_domain_set : %q", got)
	}
}
