package backup_test

import (
	"os"
	"strings"
	"testing"
)

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile("../../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// R-SAUV-2 : une archive de la base reste désormais sur la machine Kagu, dans
// le dossier de l'agent ; le paquet, le README et le fonctionnement le disent.
func TestR_SAUV_2_TheDocumentsSayAnArchiveStaysOnTheKaguMachine(t *testing.T) {
	for _, stale := range []struct{ file, text string }{
		{"internal/domain/backup/doc.go", "Il ne garde aucune sauvegarde sur la machine Kagu"},
		{"README.md", "`serve` n'en garde aucune copie"},
		{"docs/projet/22-fonctionnement.md", "Il n'en garde aucune"},
	} {
		if strings.Contains(strings.Join(strings.Fields(readRepoFile(t, stale.file)), " "), stale.text) {
			t.Errorf("%s dit encore « %s »", stale.file, stale.text)
		}
	}
	for _, file := range []string{"README.md", "docs/projet/22-fonctionnement.md"} {
		if !strings.Contains(readRepoFile(t, file), "database-backups") {
			t.Errorf("%s ne nomme pas le dossier des archives de la base (database-backups)", file)
		}
	}
}
