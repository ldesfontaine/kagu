package lang

import "testing"

// R-B2-13 : le refus avant envoi dit, dans chaque langue, ce qu'il faut
// faire : mettre à jour l'agent.
func TestR_B2_13_TheTooOldRefusalSaysToUpdateTheAgent(t *testing.T) {
	assertWrittenInEachLanguage(t, "deploy.agent_too_old", map[Code]string{"fr": "à jour l'agent", "en": "update the agent"})
}
