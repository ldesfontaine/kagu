package lang

import (
	"strings"
	"testing"
)

// Les mots que la destination S3 ajoute à l'écran, dans les deux catalogues.
// Les clés suivent celles d'aujourd'hui : « service.no_backup » est la clé
// no_backup de la section [service], « alert.kind_backup_failed » la clé
// kind_backup_failed de la section [alert].

func TestR_E3_10_TheTilesSayWhyAServiceIsNotBackedUp(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range []string{"service.no_backup", "backup.env_off"} {
			if !hasKey(catalog, key) {
				t.Errorf("%s : la clé %s manque", code, key)
			}
		}
	}
	french := catalogs[Default]
	// Critères 8 et 19 d'E3 : « sans sauvegarde » (à corriger par l'opérateur)
	// et « non sauvegardé, par choix » (un choix, aucune alerte).
	if text := strings.ToLower(french.Get("service.no_backup")); !strings.Contains(text, "sans sauvegarde") {
		t.Errorf("service.no_backup = %q : il dit « sans sauvegarde »", text)
	}
	if text := strings.ToLower(french.Get("backup.env_off")); !strings.Contains(text, "par choix") || !strings.Contains(text, "non sauvegard") {
		t.Errorf("backup.env_off = %q : il dit « non sauvegardé, par choix »", text)
	}
}

// R-E3-7 : l'alerte backup_failed a ses quatre textes (type, fait, cause,
// action) dans les deux langues.
func TestR_E3_7_BackupFailedHasItsFourTexts(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		for _, prefix := range []string{"kind", "fact", "cause", "action"} {
			key := "alert." + prefix + "_backup_failed"
			if !hasKey(catalogs[code], key) {
				t.Errorf("%s : la clé %s manque", code, key)
			}
		}
	}
}

func hasKey(catalog Catalog, key string) bool {
	for _, known := range catalog.Keys() {
		if known == key {
			return true
		}
	}
	return false
}
