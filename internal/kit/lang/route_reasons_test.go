package lang

import (
	"strings"
	"testing"
)

// R-D5-16 (agent) : le refus route_host_reserved se lit à l'écran, dans chaque
// langue, et dit à la personne ce qu'elle peut faire : changer l'hôte. La
// raison est un texte de catalogue de l'action, comme rolled_back_version.
func TestR_D5_16_TheReservedHostReasonIsWritten(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	const key = "action.reason_route_host_reserved"
	for _, code := range Codes() {
		text := catalogs[code].Get(key)
		if strings.HasPrefix(text, "[") {
			t.Errorf("%s: %s is missing", code, key)
			continue
		}
		if code == "fr" && !strings.Contains(strings.ToLower(text), "adresse") {
			t.Errorf("fr: %s = %q: the word of the screen is « adresse » (R-D5-10)", key, text)
		}
		if strings.Contains(text, "{{") {
			t.Errorf("%s: %s keeps a template marker: %q", code, key, text)
		}
	}
}
