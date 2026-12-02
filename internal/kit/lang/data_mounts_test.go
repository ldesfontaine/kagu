package lang

import (
	"strings"
	"testing"
)

// T06-10 : chaque refus nouveau de l'annuaire et le signal des commandes
// ont leur texte dans chaque langue. Les clés des refus sont une
// proposition (PREP-T06-10.md, P3) ; data_dir_clash et warn_command sont
// celles du dossier.
func TestDataMountsAndCommandKeysAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"directory.data_dir_clash",
		"directory.data_mount_invalid",
		"directory.command_invalid",
		"directory.memory_limit_invalid",
		"manifest.warn_command",
	}
	for _, code := range Codes() {
		for _, key := range keys {
			if text := catalogs[code].Get(key); strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s is missing", code, key)
			}
		}
		// Le signal prend l'objet puis la valeur, comme ses voisins.
		if got, want := strings.Count(catalogs[code].Get("manifest.warn_command"), "%s"),
			strings.Count(catalogs[code].Get("manifest.warn_new_registry"), "%s"); got != want {
			t.Errorf("%s: manifest.warn_command takes %d values, its siblings %d", code, got, want)
		}
	}
}
