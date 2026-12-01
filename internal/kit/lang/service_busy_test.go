package lang

import "testing"

// R-D1-6 : le refus du verrou par service se dit dans chaque langue, avec
// les mots de la fiche (« un geste est en cours sur ce service »).
func TestR_D1_6_TheBusyRefusalIsWritten(t *testing.T) {
	assertWrittenInEachLanguage(t, "deploy.service_busy", map[Code]string{"fr": "un geste est en cours sur ce service", "en": "in progress on this service"})
}
