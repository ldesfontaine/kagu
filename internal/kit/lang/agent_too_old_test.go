package lang

import (
	"strings"
	"testing"
)

// R-B2-13 : le refus avant envoi dit, dans chaque langue, ce qu'il faut
// faire : mettre à jour l'agent.
func TestR_B2_13_TheTooOldRefusalSaysToUpdateTheAgent(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[Code]string{"fr": "à jour l'agent", "en": "update the agent"}
	for _, code := range Codes() {
		text := catalogs[code].Get("deploy.agent_too_old")
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: deploy.agent_too_old is missing", code)
			continue
		}
		if want, ok := wants[code]; ok && !strings.Contains(strings.ToLower(text), want) {
			t.Errorf("%s: deploy.agent_too_old = %q, want %q in it", code, text, want)
		}
	}
}
