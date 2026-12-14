package diagnosis

import (
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Online : l'état de la machine tel que l'écran le lit (machine.PresenceState),
// et l'âge de son dernier signal (R-G1-2). Une machine hors ligne n'est
// jamais montrée en marche : son état est offline, avec l'âge.
type Online struct {
	State string `json:"state"`
	// Signal : observed, ou not_observed tant que l'agent n'a rien envoyé.
	Signal       string    `json:"signal"`
	LastSignalAt time.Time `json:"last_signal_at,omitzero"`
	AgeSeconds   *int64    `json:"age_seconds"`
	// Fresh : le serveur a des nouvelles fraîches (machine.Observed).
	Fresh bool `json:"fresh"`
}

func onlineOf(found machine.Status, now time.Time) Online {
	online := Online{
		State:        string(found.PresenceState()),
		Signal:       StateNotObserved,
		LastSignalAt: found.LastSeenAt.UTC(),
		AgeSeconds:   ageSeconds(found.LastSeenAt, now),
		Fresh:        machine.Observed(found, now),
	}
	if !found.LastSeenAt.IsZero() {
		online.Signal = StateObserved
	}
	return online
}
