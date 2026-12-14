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

// Alerter ouvre et ferme les deux alertes de l'entretien, une par machine.
type Alerter interface {
	SecurityPending(ctx context.Context, machineID, machineName string, count int, since time.Time)
	SecurityCleared(ctx context.Context, machineID string)
	RebootPending(ctx context.Context, machineID, machineName string, since time.Time)
	RebootCleared(ctx context.Context, machineID string)
}

// Service est la forme commune des relevés par machine (report.Service), et
// juge les deux alertes de l'entretien à chaque relevé reçu.
type Service struct {
	*report.Service[Report, Snapshot]
	alerter Alerter
	now     func() time.Time
}

func New(store Store) *Service {
	return &Service{
		Service: report.New(report.Ports[Report, Snapshot]{
			Replace: store.ReplaceOSUpdates,
			Machine: store.MachineOSUpdates,
			All:     store.OSUpdatesOfMachines,
		}),
		now: time.Now,
	}
}

// SetAlerter branche les alertes ; sans elles, rien ne s'ouvre.
func (s *Service) SetAlerter(alerter Alerter) {
	s.alerter = alerter
}

func (s *Service) SetClock(now func() time.Time) {
	s.now = now
	s.Service.SetClock(now)
}

// Record garde le relevé, puis juge les alertes de la machine.
func (s *Service) Record(ctx context.Context, machineID string, report Report) error {
	if err := s.Service.Record(ctx, machineID, report); err != nil {
		return err
	}
	return s.review(ctx, machineID)
}

// review ouvre ou ferme les alertes d'après le relevé qui vient d'être gardé.
// Un relevé qui n'est pas observé (pas d'apt, apt en échec, listes trop
// vieilles) ne ferme rien et n'ouvre rien : un relevé qui manque n'est pas un
// relevé à zéro (R-E1-6). Une machine muette n'arrive jamais ici : son alerte
// reste ouverte.
func (s *Service) review(ctx context.Context, machineID string) error {
	if s.alerter == nil {
		return nil
	}
	snapshot, err := s.Machine(ctx, machineID)
	if err != nil {
		return err
	}
	now := s.now()
	if snapshot.StateAt(now) != StateObserved {
		return nil
	}
	switch waited := waitedLongEnough(snapshot.SecuritySince, now); {
	case snapshot.SecuritySince.IsZero():
		s.alerter.SecurityCleared(ctx, machineID)
	case waited:
		s.alerter.SecurityPending(ctx, machineID, snapshot.MachineName, snapshot.Security, snapshot.SecuritySince)
	}
	switch waited := waitedLongEnough(snapshot.RebootSince, now); {
	case snapshot.RebootSince.IsZero():
		s.alerter.RebootCleared(ctx, machineID)
	case waited:
		s.alerter.RebootPending(ctx, machineID, snapshot.MachineName, snapshot.RebootSince)
	}
	return nil
}

func waitedLongEnough(since, now time.Time) bool {
	return !since.IsZero() && now.Sub(since) >= AlertAfter
}
