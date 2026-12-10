package sshkeys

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
	// ReplaceSSHKeys remplace, en une transaction, tout ce que la machine avait.
	ReplaceSSHKeys(ctx context.Context, machineID string, report Report, at time.Time) error
	// MachineSSHKeys rend le relevé d'une machine ; machine.ErrNotFound si elle
	// n'existe pas.
	MachineSSHKeys(ctx context.Context, machineID string) (Snapshot, error)
	// SSHKeyMatrix rend le relevé de chaque machine, nommé, même sans relevé.
	SSHKeyMatrix(ctx context.Context) ([]Snapshot, error)
}

// Watcher reçoit chaque relevé écrit : le direct s'y branche. nil est toléré.
type Watcher interface {
	SSHKeysChanged(machineID string)
}

// Service est la forme commune des relevés par machine (report.Service) ;
// ce paquet y ajoute le nom de sa lecture de toutes les machines.
type Service struct {
	*report.Service[Report, Snapshot]
}

func New(store Store, logger *slog.Logger) *Service {
	return &Service{report.New(report.Ports[Report, Snapshot]{
		Replace: store.ReplaceSSHKeys,
		Machine: store.MachineSSHKeys,
		All:     store.SSHKeyMatrix,
	})}
}

func (s *Service) SetWatcher(watcher Watcher) {
	if watcher == nil {
		s.OnChange(nil)
		return
	}
	s.OnChange(watcher.SSHKeysChanged)
}

// Matrix rend le relevé de toutes les machines, pour la vue « quelle clé
// ouvre quoi ».
func (s *Service) Matrix(ctx context.Context) ([]Snapshot, error) {
	return s.All(ctx)
}
