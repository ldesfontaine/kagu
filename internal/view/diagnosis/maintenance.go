package diagnosis

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
)

// Maintenance résume l'entretien (E1) : l'état que le relevé permet
// d'affirmer, et les comptes seulement quand il est observed. Sans relevé
// d'entretien, l'état est not_observed ; jamais « à jour » (R-G1-6, R-E1-5).
type Maintenance struct {
	State          string    `json:"state"`
	CollectedAt    time.Time `json:"collected_at,omitzero"`
	AgeSeconds     *int64    `json:"age_seconds"`
	Pending        *int      `json:"pending"`
	Security       *int      `json:"security"`
	RebootRequired *bool     `json:"reboot_required"`
}

func maintenanceOf(ctx context.Context, sources Sources, found machine.Status) (Maintenance, error) {
	snapshot, err := sources.OSUpdates.Machine(ctx, found.ID)
	if err != nil {
		return Maintenance{}, err
	}
	state := snapshot.StateAt(sources.Now)
	maintenance := Maintenance{
		State:       string(state),
		CollectedAt: snapshot.ReportedAt.UTC(),
		AgeSeconds:  ageSeconds(snapshot.ReportedAt, sources.Now),
	}
	if snapshot.KernelKnown() {
		reboot := snapshot.RebootExpected()
		maintenance.RebootRequired = &reboot
	}
	if state == osupdate.StateObserved {
		maintenance.Pending, maintenance.Security = &snapshot.Pending, &snapshot.Security
	}
	return maintenance, nil
}
