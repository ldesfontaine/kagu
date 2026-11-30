package machine

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// presenceCase est une ligne de la table de parité : le même fichier est joué
// côté Go (ici) et côté écran
// (web/src/lib/machines.test.ts).
type presenceCase struct {
	Name     string `json:"case"`
	Agent    string `json:"agent"`
	Stream   bool   `json:"stream"`
	Presence string `json:"presence"`
	Tone     string `json:"tone"`
}

// loadPresenceCases lit la table de parité de la présence.
func loadPresenceCases(t testing.TB, path string) []presenceCase {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []presenceCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// StatusOfpresenceCase bâtit la machine que décrit une ligne de la table.
func StatusOfpresenceCase(t testing.TB, found presenceCase) Status {
	t.Helper()
	status := Status{Machine: Machine{ID: "m1"}, Online: found.Stream}
	switch found.Agent {
	case "none":
	case "active":
		status.Agent = Agent{ID: "a1"}
	case "revoked":
		status.Agent = Agent{ID: "a1", RevokedAt: time.Unix(1, 0)}
	default:
		t.Fatalf("unknown agent %q", found.Agent)
	}
	return status
}

func TestR_ARB19_N8_PresenceParity(t *testing.T) {
	for _, found := range loadPresenceCases(t, "testdata/presence_parity.json") {
		t.Run(found.Name, func(t *testing.T) {
			if got := StatusOfpresenceCase(t, found).PresenceState(); string(got) != found.Presence {
				t.Fatalf("presence %q, want %q", got, found.Presence)
			}
		})
	}
}
