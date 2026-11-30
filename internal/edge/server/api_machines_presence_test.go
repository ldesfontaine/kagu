package server

import (
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// L'API rend l'état que machine.Status.PresenceState juge, sans le recalculer :
// les mêmes six cas que la table de parité (internal/fact/machine/testdata).
func TestR_ARB19_N8_MachinesAPIRendersThePresenceState(t *testing.T) {
	active := machine.Agent{ID: "a1"}
	revoked := machine.Agent{ID: "a1", RevokedAt: time.Unix(1, 0)}
	cases := []struct {
		status machine.Status
		want   string
	}{
		{machine.Status{}, "unexpected"},
		{machine.Status{Online: true}, "unexpected"},
		{machine.Status{Machine: machine.Machine{Agent: revoked}}, "archived"},
		{machine.Status{Machine: machine.Machine{Agent: revoked}, Online: true}, "archived"},
		{machine.Status{Machine: machine.Machine{Agent: active}}, "offline"},
		{machine.Status{Machine: machine.Machine{Agent: active}, Online: true}, "online"},
	}
	for _, found := range cases {
		if got := machineToJSON(found.status, time.Unix(2, 0)).Presence; got != found.want {
			t.Errorf("presence %q, want %q for %+v", got, found.want, found.status)
		}
	}
}
