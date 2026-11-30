package schedule_test

import (
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/schedule"
)

// La règle ne dépend pas de l'heure choisie : la même table tient à 3 h (la
// nuit par défaut), à 2 h (l'ancienne nuit de restic), à minuit et à 23 h.
func TestDaily_Due(t *testing.T) {
	paris := time.FixedZone("CEST", 2*3600)
	for _, hour := range []int{3, 2, 0, 23} {
		night := schedule.Daily(hour)
		threshold := func(day int) time.Time { return time.Date(2026, 10, day, hour, 0, 0, 0, paris) }
		cases := []struct {
			name     string
			now      time.Time
			last     time.Time
			wantDue  bool
			wantNext time.Time
		}{
			{"never attempted", threshold(21).Add(7 * time.Hour), time.Time{}, true, threshold(21).Add(7 * time.Hour)},
			{"before the hour, yesterday's night done", threshold(21).Add(-time.Hour), threshold(20).Add(10 * time.Minute), false, threshold(21)},
			{"before the hour, yesterday's night missed", threshold(21).Add(-time.Hour), threshold(19).Add(10 * time.Minute), true, threshold(21).Add(-time.Hour)},
			{"server off at the hour, back later", threshold(21).Add(5 * time.Hour), threshold(20).Add(15 * time.Minute), true, threshold(21).Add(5 * time.Hour)},
			{"the hour sharp", threshold(21), threshold(21), false, threshold(22)},
			{"attempted one minute before the hour", threshold(21).Add(10 * time.Minute), threshold(21).Add(-time.Minute), true, threshold(21).Add(10 * time.Minute)},
			{"a manual run after the hour counts", threshold(21).Add(10 * time.Hour), threshold(21).Add(9 * time.Hour), false, threshold(22)},
		}
		for _, c := range cases {
			if got := night.Due(c.now, c.last); got != c.wantDue {
				t.Errorf("%d h, %s: due %t, want %t", hour, c.name, got, c.wantDue)
			}
			if got := night.Next(c.now, c.last); !got.Equal(c.wantNext) {
				t.Errorf("%d h, %s: next %s, want %s", hour, c.name, got, c.wantNext)
			}
		}
	}
}

// Le jour du changement d'heure, 3 h reste 3 h sur l'horloge du serveur : la
// nuit suivante vient 23 heures après la précédente, pas 24.
func TestDaily_FollowsTheWallClockAcrossADaylightChange(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no tzdata")
	}
	night := schedule.Daily(3)
	changeDay := time.Date(2026, 3, 29, 3, 10, 0, 0, zone)
	if !night.Due(changeDay, time.Date(2026, 3, 28, 3, 10, 0, 0, zone)) {
		t.Error("after 3 a.m. on the day the clocks change, the night is due")
	}
	if night.Due(changeDay, time.Date(2026, 3, 29, 3, 5, 0, 0, zone)) {
		t.Error("already attempted that night")
	}
	dayBefore := time.Date(2026, 3, 28, 10, 0, 0, 0, zone)
	next := night.Next(dayBefore, time.Date(2026, 3, 28, 3, 5, 0, 0, zone))
	if want := time.Date(2026, 3, 29, 3, 0, 0, 0, zone); !next.Equal(want) {
		t.Errorf("next night %s, want %s", next, want)
	}
}
