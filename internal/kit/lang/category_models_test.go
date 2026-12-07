package lang

import (
	"regexp"
	"strings"
	"testing"
)

// R-D6-12 : `rg -n 'category_(files|web|tools|security)' internal/kit/lang`
// ne trouve qu'une famille de clés, `directory.category_*`. Le filtre du
// catalogue lit ces libellés ; il n'a pas les siens.
var modelCategoryKey = regexp.MustCompile(`(^|\.)category_(files|web|tools|security)$`)

func TestR_D6_12_OneFamilyOfCategoryKeys(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		found := map[string]bool{}
		for _, key := range catalog.Keys() {
			if !modelCategoryKey.MatchString(key) {
				continue
			}
			if !strings.HasPrefix(key, "directory.category_") {
				t.Errorf("%s : %s est une seconde famille de libellés de catégorie", code, key)
			}
			found[key] = true
		}
		for _, name := range []string{"files", "web", "tools", "security"} {
			key := "directory.category_" + name
			if !found[key] {
				t.Errorf("%s : %s manque", code, key)
			} else if strings.TrimSpace(catalog.Get(key)) == "" {
				t.Errorf("%s : %s est vide", code, key)
			}
		}
	}
}

// Chaque langue a ses deux libellés de plus, dits autrement que la clé.
func TestR_D6_12_TheTwoNewLabelsAreTranslated(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		for _, name := range []string{"files", "tools"} {
			key := "directory.category_" + name
			if label := catalogs[code].Get(key); label == "" || label == key {
				t.Errorf("%s : %s sans libellé (%q)", code, key, label)
			}
		}
	}
}
