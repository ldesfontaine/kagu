package lang

import (
	"strings"
	"testing"
)

// R-D2-14 : la fenêtre « Revenir » est écrite dans chaque
// langue : son titre, ses deux choix, la note sur les données, la raison du
// second choix grisé jusqu'à l'étape 9, et le refus d'une version en échec.
// Les mots sont ceux de 06-interface.md §7 ; la raison du grisé est propre à
// l'étape 6, T09-15 la remplace.
func TestR_D2_14_TheRevertWindowIsWritten(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	french := map[string]string{
		"service.revert":                 "revenir à cette version",
		"service.revert_to":              "revenir à la",
		"service.revert_title":           "revenir à la",
		"service.revert_data":            "data/",
		"service.revert_keep_data":       "garder les données d'aujourd'hui",
		"service.revert_with_data":       "revenir aussi aux données d'avant",
		"service.revert_with_data_later": "restauration en place",
		"deploy.release_failed":          "échec",
	}
	for _, code := range Codes() {
		for key, want := range french {
			text := catalogs[code].Get(key)
			if strings.HasPrefix(text, "[") {
				t.Errorf("%s: %s is missing", code, key)
				continue
			}
			if code == "fr" && !strings.Contains(strings.ToLower(text), want) {
				t.Errorf("fr: %s = %q, want %q in it", key, text, want)
			}
			// Le %s est le nom montré de la version (29.0.4), pas une date.
			if code == "fr" && strings.Contains(strings.ToLower(text), "version du") {
				t.Errorf("fr: %s = %q, the name is not a date", key, text)
			}
		}
	}
}
