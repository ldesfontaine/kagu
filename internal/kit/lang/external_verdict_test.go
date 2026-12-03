package lang

import (
	"regexp"
	"strings"
	"testing"
)

// Les mots du verdict de « Tester » et du réglage à faire chez le fournisseur,
// dans les deux catalogues (T09-07, textes de ARB-67 § 3.4).

// Les issues du témoin qui font un `locked = 0` (verdict.go) : une phrase chacune.
var unlockedReasons = []string{"versions_off", "version_deletable", "versions_unreadable", "inconclusive"}

func witnessKeys() []string {
	keys := []string{
		"backup.external_provider_setup",   // le réglage à faire AVANT le test
		"backup.external_locked",           // « verrouillé pour cette machine »
		"backup.external_locked_retention", // la durée n'est pas vérifiée
		"backup.external_unlocked",         // la bande, verdict « non »
		"backup.external_unchecked",        // la bande, verdict absent
		"backup.external_scoped",
		"backup.external_scope_unchecked",
		"backup.external_source_add",
		"backup.external_source_add_text",
		"restic.destination_single_machine", // fermée : ce qui est en jeu, ce qu'il faut faire
		"restic.destination_same_credential",
		"restic.destination_write_refused",
	}
	for _, reason := range unlockedReasons {
		keys = append(keys, "backup.external_unlocked_"+reason)
	}
	return keys
}

// R-E3-12, R-SAUV-8 : chaque phrase du verdict existe dans les deux langues.
func TestR_SAUV_8_TheVerdictHasItsWordsInBothLanguages(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		for _, key := range witnessKeys() {
			if !hasKey(catalogs[code], key) {
				t.Errorf("%s : la clé %s manque", code, key)
			}
		}
	}
}

// R-E3-14, R-SAUV-9 (ARB-67) : une destination fermée dit ce qui est en jeu
// (une machine prise effacerait les sauvegardes des autres), qu'elle est
// fermée, qu'il faut révoquer les identifiants chez le fournisseur, et les
// deux sorties (une par machine, ou des identifiants bornés par machine).
func TestR_E3_14_TheSingleMachineTextSaysWhatIsAtStakeAndTheWaysOut(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(catalogs[Default].Get("restic.destination_single_machine"))
	for _, wanted := range []string{"effacerait", "fermée", "révoquez", "une par machine", "bornés par machine"} {
		if !strings.Contains(text, wanted) {
			t.Errorf("restic.destination_single_machine = %q : il dit %q", text, wanted)
		}
	}
}

// R-E3-15 (ARB-67) : le verrou éprouvé ne dit rien de la durée ; l'écran le
// dit à côté du verdict et rappelle les 30 jours.
func TestR_E3_15_TheRetentionIsSaidUnchecked(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(catalogs[Default].Get("backup.external_locked_retention"))
	for _, wanted := range []string{"n'est pas vérifiée", "30 jours"} {
		if !strings.Contains(text, wanted) {
			t.Errorf("backup.external_locked_retention = %q : il dit %q", text, wanted)
		}
	}
}

// R-E3-15 : le réglage à faire chez le fournisseur se dit AVANT le test : les
// versions actives, une rétention d'au moins 30 jours (Object Lock en mode
// conformité, ou rétention des versions non courantes), et des identifiants de
// source sans le droit d'effacer une version ni de changer la rétention.
func TestR_E3_15_TheProviderSetupIsToldBeforeTheTest(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(catalogs[Default].Get("backup.external_provider_setup"))
	for _, wanted := range []string{"versions", "30 jours", "conformité", "effacer une version"} {
		if !strings.Contains(text, wanted) {
			t.Errorf("backup.external_provider_setup = %q : il dit %q", text, wanted)
		}
	}
}

// R-SAUV-8 : la bande orange ne dit pas « mode », « observé », « géré » ou
// « libre » (vocabulaire d'écran de 05-vocabulaire.md), et chaque phrase tient
// en une ligne.
func TestR_SAUV_8_TheVerdictTextsUseTheScreenVocabulary(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`(?i)\b(mode|observé|observée|géré|gérée|libre|nœud de contrôle|parc|palier)\b`)
	// Le réglage du fournisseur pourrait citer son « mode » de rétention, qui
	// n'est pas le mode d'une machine : seul ce texte en aurait le droit.
	providerTerm := regexp.MustCompile(`(?i)\b(observé|observée|géré|gérée|libre|nœud de contrôle|parc|palier)\b`)
	for _, code := range Codes() {
		for _, key := range witnessKeys() {
			if !hasKey(catalogs[code], key) {
				continue
			}
			text := catalogs[code].Get(key)
			banned := forbidden
			if key == "backup.external_provider_setup" {
				banned = providerTerm
			}
			if code == Default && banned.MatchString(text) {
				t.Errorf("%s = %q : un mot qui ne s'affiche jamais (%s)", key, text, banned.FindString(text))
			}
			if strings.Contains(text, "\n") {
				t.Errorf("%s tient sur plusieurs lignes", key)
			}
		}
	}
}
