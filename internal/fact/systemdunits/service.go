package systemdunits

import (
	"context"
	"log/slog"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/report"
)

// Snapshot est le dernier relevé d'une machine. ReportedAt est nul tant que
// son agent n'en a envoyé aucun (un agent plus ancien n'en envoie pas).
type Snapshot struct {
	MachineID   string
	MachineName string
	ReportedAt  time.Time
	Report
}

// Ce que le composant attend de la base ; le paquet store le fournit.
type Store interface {
	// ReplaceSystemdUnits remplace, en une transaction, tout ce que la machine avait.
	ReplaceSystemdUnits(ctx context.Context, machineID string, report Report, at time.Time) error
	// MachineSystemdUnits rend le relevé d'une machine ; machine.ErrNotFound si
	// elle n'existe pas.
	MachineSystemdUnits(ctx context.Context, machineID string) (Snapshot, error)
	// SystemdUnitsOfMachines rend le relevé de chaque machine, nommé, même sans relevé.
	SystemdUnitsOfMachines(ctx context.Context) ([]Snapshot, error)
}

// Watcher reçoit chaque relevé écrit : le direct s'y branche. nil est toléré.
type Watcher interface {
	SystemdUnitsChanged(machineID string)
}

// Service est la forme commune des relevés par machine (report.Service) ;
// sa lecture de toutes les machines s'appelle All.
type Service struct {
	*report.Service[Report, Snapshot]
}

func New(store Store, logger *slog.Logger) *Service {
	return &Service{report.New(report.Ports[Report, Snapshot]{
		Replace: store.ReplaceSystemdUnits,
		Machine: store.MachineSystemdUnits,
		All:     store.SystemdUnitsOfMachines,
	})}
}

func (s *Service) SetWatcher(watcher Watcher) {
	if watcher == nil {
		s.OnChange(nil)
		return
	}
	s.OnChange(watcher.SystemdUnitsChanged)
}
