package osupdate

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/report"
)

// Snapshot est le dernier relevé d'une machine. ReportedAt est nul tant que
// son agent n'en a envoyé aucun (un agent plus ancien n'en envoie pas).
// SecuritySince et RebootSince sont nuls quand rien n'attend.
type Snapshot struct {
	MachineID     string
	MachineName   string
	ReportedAt    time.Time
	SecuritySince time.Time
	RebootSince   time.Time
	Report
}

// Ce que le composant attend de la base ; le paquet store le fournit.
type Store interface {
	// ReplaceOSUpdates remplace, en une transaction, ce que la machine avait.
	ReplaceOSUpdates(ctx context.Context, machineID string, report Report, at time.Time) error
	// MachineOSUpdates rend le relevé d'une machine ; machine.ErrNotFound si
	// elle n'existe pas.
	MachineOSUpdates(ctx context.Context, machineID string) (Snapshot, error)
	// OSUpdatesOfMachines rend le relevé de chaque machine, nommé, même sans relevé.
	OSUpdatesOfMachines(ctx context.Context) ([]Snapshot, error)
}

// Service est la forme commune des relevés par machine (report.Service).
type Service struct {
	*report.Service[Report, Snapshot]
}

func New(store Store) *Service {
	return &Service{report.New(report.Ports[Report, Snapshot]{
		Replace: store.ReplaceOSUpdates,
		Machine: store.MachineOSUpdates,
		All:     store.OSUpdatesOfMachines,
	})}
}
