package lang

import (
	"strings"
	"testing"
)

// R-VIE-4 (PREP T06-20) : l'écran d'une version qui attend une décision est
// écrit dans chaque langue (06-interface.md §5 et §7) : les deux bandeaux,
// les deux boutons, l'étape du premier démarrage, le signal du plan
// d'apply, le verbe service.keep, et la phrase de chaque raison nouvelle de
// l'agent. Les clés de la raison suivent action.reason_<raison> (ARB-19,
// reasonText). [release] porte déjà les versions du binaire : release.keep
// y entre à côté (PREP P11).
func TestR_VIE_4_TheDecisionIsWritten(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	french := map[string]string{
		"service.no_auto_rollback":             "ne revient pas seul",
		"service.decision_data":                "la base ne reviendra pas",
		"release.keep":                         "garder cette version",
		"service.revert_to":                    "revenir à la",
		"step.first_start":                     "premier démarrage",
		"manifest.warn_command":                "",
		"api_token.verb_service_keep":          "",
		"api_token.verb_service_keep_text":     "",
		"action.reason_pre_deploy_failed":      "",
		"action.reason_unhealthy_kept":         "",
		"action.reason_first_start_failed":     "",
		"action.reason_first_deploy_unhealthy": "",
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
		}
	}
}
