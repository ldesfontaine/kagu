package lang

import (
	"strings"
	"testing"
)

// T06-31 (ARB-19) : le signal d'un fichier déclaré qui cite un secret a son
// texte dans chaque langue, et prend l'objet puis la valeur, comme ses
// voisins. La clé est celle du dossier (06-interface.md, C1 §5).
func TestFileSecretSignalIsTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		text := catalogs[code].Get("manifest.warn_file_secret")
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: manifest.warn_file_secret is missing", code)
			continue
		}
		if got, want := strings.Count(text, "%s"), strings.Count(catalogs[code].Get("manifest.warn_new_registry"), "%s"); got != want {
			t.Errorf("%s: manifest.warn_file_secret takes %d values, its siblings %d", code, got, want)
		}
	}
}
