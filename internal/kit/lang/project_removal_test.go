package lang

import (
	"strings"
	"testing"
)

// R-OBJ-11, R-C1-7 : retirer un projet laisse ses services, non rangés ; le
// vocabulaire réserve « Supprimer » à ce qui ne laisse rien derrière
// (05-vocabulaire). Le geste du projet se dit donc « Retirer », jamais
// « Supprimer », et il ne promet pas que les services « restent dans
// l'annuaire » : ils redeviennent non rangés.
func TestR_OBJ_11_RemovingAProjectIsNeverCalledDeleting(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[Code][]string{
		French:  {"Supprimer", "supprimer", "annuaire"},
		English: {"Delete", "delete", "directory"},
	}
	for code, words := range forbidden {
		catalog := catalogs[code]
		for _, key := range catalog.Keys() {
			if !strings.HasPrefix(key, "project.") {
				continue
			}
			for _, word := range words {
				if strings.Contains(catalog.Get(key), word) {
					t.Errorf("%s %s says %q: %q", code, key, word, catalog.Get(key))
				}
			}
		}
	}
	if got := catalogs[French].Get("project.delete"); got != "Retirer" {
		t.Errorf("fr project.delete = %q, want Retirer", got)
	}
	if got := catalogs[English].Get("project.delete"); got != "Remove" {
		t.Errorf("en project.delete = %q, want Remove", got)
	}
	for _, key := range []string{"project.delete_confirm_one", "project.delete_confirm", "project.delete_confirm_published"} {
		if !strings.Contains(catalogs[French].Get(key), "non rangé") {
			t.Errorf("fr %s does not say the services become unfiled: %q", key, catalogs[French].Get(key))
		}
	}
}
