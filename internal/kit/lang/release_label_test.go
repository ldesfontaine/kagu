package lang

import (
	"regexp"
	"strings"
	"testing"
)

// Les clés de T06-21, telles que le ticket les nomme. La table [release]
// porte aussi les refus des versions du binaire, que cette garde ne lit pas.
var releaseNameKeys = []string{"release.label", "release.rename", "release.same_tool_version"}

// Ce qui dirait le rang d'une version : un mot de rang ou de numéro, ou un
// nombre collé à « version ».
var rankWords = regexp.MustCompile(`(?i)n°|№|numéro|\brang\b|#|\bnumber\b|\brank\b|\bno\.|\bversion\s*%d|\bv\s*%d`)

// isServiceReleaseKey : les textes de l'onglet Versions (T06-16, sous
// directory) et ceux du nom (T06-21) ; pas ceux des versions du binaire.
func isServiceReleaseKey(key string) bool {
	if strings.HasPrefix(key, "directory.release") {
		return true
	}
	for _, named := range releaseNameKeys {
		if key == named {
			return true
		}
	}
	return false
}

// R-VIE-9 côté catalogues : aucun texte des versions d'un service ne montre
// le rang ; les trois clés du nom existent dans chaque langue, et « réglages
// du » est le mot de la fiche (D2 §2).
func TestR_VIE_9_NoScreenNorCatalogShowsTheRank(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range releaseNameKeys {
			if strings.HasPrefix(catalog.Get(key), "[") {
				t.Errorf("%s: %s is missing", code, key)
			}
		}
		seen := 0
		for _, key := range catalog.Keys() {
			if !isServiceReleaseKey(key) {
				continue
			}
			seen++
			if text := catalog.Get(key); rankWords.MatchString(text) {
				t.Errorf("%s: %s = %q shows a rank", code, key, text)
			}
		}
		if seen == 0 {
			t.Fatalf("%s: no release text found: the guard no longer sees the catalog", code)
		}
	}
	if text := catalogs["fr"].Get("release.same_tool_version"); !strings.Contains(text, "réglages du") {
		t.Errorf("fr: release.same_tool_version = %q, want « réglages du »", text)
	}
}
