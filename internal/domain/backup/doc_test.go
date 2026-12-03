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

// R-SAUV-2, ARB-74 : le fonctionnement dit ce que la montée fait de
// restic.database sur une machine Kagu installée avant T09-09 : posé si
// l'agent est à jour, sinon rien d'écrit et la ligne à lancer ensuite.
func TestR_SAUV_2_TheUpgradeDocumentSaysWhenTheDatabaseRightIsLaid(t *testing.T) {
	document := strings.Join(strings.Fields(readRepoFile(t, "docs/projet/22-fonctionnement.md")), " ")
	for _, sentence := range []string{
		"Puis `restic.database` est posé sur la machine Kagu installée avant T09-09",
		"seulement si `bin/current` de l'agent vise déjà la version posée",
		"sinon rien n'est écrit et la ligne `sudo kagu agent grant restic.database` est dite, à lancer après la mise à jour de l'agent (R-A3-6)",
		"Déjà posé : rien.",
	} {
		if !strings.Contains(document, sentence) {
			t.Errorf("22-fonctionnement.md ne dit pas : %s", sentence)
		}
	}
}
