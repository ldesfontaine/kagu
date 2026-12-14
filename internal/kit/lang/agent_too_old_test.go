package lang

import "testing"

// R-B2-13 : le refus avant envoi dit, dans chaque langue, ce qu'il faut
// faire : mettre à jour l'agent.
func TestR_B2_13_TheTooOldRefusalSaysToUpdateTheAgent(t *testing.T) {
	assertWrittenInEachLanguage(t, "deploy.agent_too_old", map[Code]string{"fr": "à jour l'agent", "en": "update the agent"})
}

// R-C2-10 : le refus de retrait d'un environnement dit, dans chaque langue,
// qu'un service retiré se purge aussi, et la liste le répète.
func TestR_C2_10_TheEnvironmentRefusalSaysToRemoveThenPurge(t *testing.T) {
	assertWrittenInEachLanguage(t, "environment.has_started_services", map[Code]string{"fr": "retirez puis purgez", "en": "remove then purge"})
	assertWrittenInEachLanguage(t, "deletion.kind_started_services", map[Code]string{"fr": "retirer puis purger", "en": "remove then purge"})
	assertWrittenInEachLanguage(t, "deletion.kind_started_services_one", map[Code]string{"fr": "retirer puis purger", "en": "remove then purge"})
}
