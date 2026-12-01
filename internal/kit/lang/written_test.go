package lang

import (
	"strings"
	"testing"
)

// assertWrittenInEachLanguage : la clé existe dans chaque catalogue, et son
// texte porte, en minuscules, les mots attendus d'une langue qui en a.
func assertWrittenInEachLanguage(t *testing.T, key string, wants map[Code]string) {
	t.Helper()
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		text := catalogs[code].Get(key)
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: %s is missing", code, key)
			continue
		}
		if want, ok := wants[code]; ok && !strings.Contains(strings.ToLower(text), want) {
			t.Errorf("%s: %s = %q, want %q in it", code, key, text, want)
		}
	}
}
