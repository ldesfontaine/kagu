package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

const (
	// Un constat qu'aucun passage n'a rafraîchi depuis un mois parle d'une
	// image que la machine n'a plus.
	CheckRetention = 30 * 24 * time.Hour
	purgePeriod    = 24 * time.Hour
)

// Ce que le composant attend de la base ; le package store le fournit.
type Store interface {
	ListContainers(ctx context.Context, machineID string) ([]container.Container, error)
	// ApplyImageChecks écrase le constat de chaque (machine, image).
	ApplyImageChecks(ctx context.Context, checks []Check) error
	// ListImageChecks rend les constats d'une machine ; de toutes si vide.
	ListImageChecks(ctx context.Context, machineID string) ([]Check, error)
	PurgeImageChecks(ctx context.Context, before time.Time) error
}

// Commander pousse les exclusions à l'agent d'une machine par son flux ;
// il refuse quand elle est hors ligne.
type Commander interface {
	AssignImages(machineID string, assignment Assignment) error
}

// Assignable reçoit les exclusions : la boucle de l'agent, qui les tient de
// sa commande.
type Assignable interface {
	Assign(assignment Assignment)
}

// Watcher reçoit chaque changement visible : le direct s'y branche. Un
// constat change une ligne de conteneur, le sujet est le leur.
type Watcher interface {
	ContainersChanged(machineID string)
}

// Service est le composant côté serveur : il écrit les constats, et dit aux
// agents quoi ne pas interroger, d'après la politique des unités de l'annuaire.
type Service struct {
	store   Store
	watcher Watcher
	auditor *audit.Recorder
	logger  *slog.Logger
	now     func() time.Time

	mu        sync.RWMutex
	commander Commander
}

func New(store Store, logger *slog.Logger) *Service {
	return &Service{store: store, logger: logger, now: time.Now}
}

func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

func (s *Service) SetWatcher(watcher Watcher) {
	s.watcher = watcher
}

func (s *Service) SetAuditor(auditor *audit.Recorder) {
	s.auditor = auditor
}

func (s *Service) SetCommander(commander Commander) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commander = commander
}

// Record écrit ce qu'une machine a constaté sur ses images. Le rapport
// entier est refusé dès qu'un résultat est hors de ce qu'un agent peut
// avoir vu.
func (s *Service) Record(ctx context.Context, machineID string, report Report) error {
	if report.IsEmpty() {
		return nil
	}
	if err := validate(report, s.now()); err != nil {
		return err
	}
	checks := make([]Check, 0, len(report.Results))
	for _, result := range report.Results {
		checks = append(checks, checkOf(machineID, result))
	}
	if err := s.store.ApplyImageChecks(ctx, checks); err != nil {
		return err
	}
	if s.watcher != nil {
		s.watcher.ContainersChanged(machineID)
	}
	return nil
}

// Assign dit à une machine les images à ne jamais interroger : celles
// des conteneurs dont l'unité est en politique « ignore ». Une machine hors ligne le recevra à sa prochaine
// connexion, qui commence par là.
func (s *Service) Assign(ctx context.Context, machineID string) {
	if err := s.assign(ctx, machineID, false); err != nil {
		s.logger.Debug("assign image checks", "machine_id", machineID, "error", err)
	}
}

// CheckNow demande à une machine de vérifier toutes ses images sans
// attendre la cadence ; la demande s'écrit au journal.
func (s *Service) CheckNow(ctx context.Context, machineID string) error {
	if err := s.assign(ctx, machineID, true); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.MachineUpdatesCheck, ObjectID: machineID})
	return nil
}

func (s *Service) assign(ctx context.Context, machineID string, now bool) error {
	containers, err := s.store.ListContainers(ctx, machineID)
	if err != nil {
		return err
	}
	assignment := Assignment{Now: now}
	for _, found := range containers {
		if found.UpdatePolicy == container.PolicyIgnore && !found.IsArchived() {
			assignment.Excluded = append(assignment.Excluded, found.Image)
		}
	}
	s.mu.RLock()
	commander := s.commander
	s.mu.RUnlock()
	if commander == nil {
		return machine.ErrOffline
	}
	if err := commander.AssignImages(machineID, assignment); err != nil {
		return fmt.Errorf("assign images: %w", err)
	}
	return nil
}

// Checks rend les constats d'une machine, ou de toutes, par image.
func (s *Service) Checks(ctx context.Context, machineID string) (map[string]Check, error) {
	checks, err := s.store.ListImageChecks(ctx, machineID)
	if err != nil {
		return nil, err
	}
	byImage := make(map[string]Check, len(checks))
	for _, check := range checks {
		byImage[keyOf(check.MachineID, check.Image)] = check
	}
	return byImage, nil
}

// keyOf est la clé d'un constat dans ce que Checks rend.
func keyOf(machineID, image string) string {
	return machineID + " " + image
}

// CheckFor rend le constat qui vaut pour une fiche, s'il y en a un.
func CheckFor(checks map[string]Check, found container.Container) (Check, bool) {
	check, ok := checks[keyOf(found.MachineID, found.Image)]
	return check, ok
}

func (s *Service) Purge(ctx context.Context) error {
	return s.store.PurgeImageChecks(ctx, s.now().Add(-CheckRetention))
}

// Watch est la boucle de fond : la purge au départ puis une fois par jour.
func (s *Service) Watch(ctx context.Context) {
	s.purge(ctx)
	ticker := time.NewTicker(purgePeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.purge(ctx)
		}
	}
}

func (s *Service) purge(ctx context.Context) {
	if err := s.Purge(ctx); err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Warn("purge image checks", "error", err)
	}
}
