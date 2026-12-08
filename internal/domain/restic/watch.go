package restic

import (
	"context"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const watchPeriod = 15 * time.Minute

// Watch est la boucle de fond : toutes les quinze minutes, une sauvegarde
// est-elle due ? Un serveur arrêté à l'heure de la nuit rattrape à son retour.
func (s *Service) Watch(ctx context.Context) {
	defer s.WaitBackground()
	ticker := time.NewTicker(watchPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RunIfDue(ctx)
			s.Supervise(ctx)
		}
	}
}

// RunIfDue mène un passage : les sauvegardes dues, une file par source, les
// sauvegardes d'une source l'une après l'autre (elles partagent un dépôt par
// cible), puis la rétention de chaque dépôt sauvegardé. Un seul passage à la
// fois ; celui qui arrive pendant qu'un autre
// court ne fait rien, le suivant rattrapera.
func (s *Service) RunIfDue(ctx context.Context) {
	if !s.passing.TryLock() {
		return
	}
	defer s.passing.Unlock()
	// Un service déclaré depuis la nuit dernière entre d'office au plan.
	if err := s.SyncPlan(ctx); err != nil {
		s.logger.Error("sync external plan", "error", err)
	}
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		s.logger.Error("list restic backups", "error", err)
		return
	}
	now := s.now()
	bySource := map[string][]Backup{}
	var sources []string
	for _, candidate := range backups {
		if !s.night.Due(now, candidate.LastAttemptAt) {
			continue
		}
		if _, seen := bySource[candidate.SourceMachineID]; !seen {
			sources = append(sources, candidate.SourceMachineID)
		}
		bySource[candidate.SourceMachineID] = append(bySource[candidate.SourceMachineID], candidate)
	}
	// Une règle du serveur l'a décidé, pas l'opérateur.
	passCtx := audit.WithActor(ctx, audit.Rule("restic"))
	var lanes sync.WaitGroup
	var mu sync.Mutex
	saved := []Backup{}
	for _, source := range sources {
		lanes.Add(1)
		go func() {
			defer lanes.Done()
			succeeded := s.runLane(passCtx, bySource[source])
			mu.Lock()
			saved = append(saved, succeeded...)
			mu.Unlock()
		}()
	}
	lanes.Wait()
	// Les sauvegardes de la nuit finies, la cible purge chaque dépôt qui a
	// reçu un instantané.
	s.retainAfterNight(passCtx, saved)
	s.verifyAfterNight(passCtx)
}

// runLane mène les sauvegardes d'une source, l'une après l'autre, chacune
// jusqu'à sa fin ; un refus n'arrête pas les suivantes. Elle rend celles qui
// ont réussi.
func (s *Service) runLane(ctx context.Context, lane []Backup) []Backup {
	succeeded := []Backup{}
	archive := &nightArchive{archiver: s.archiver}
	for _, current := range lane {
		if ctx.Err() != nil {
			return succeeded
		}
		if !s.claimRepo(current.repo()) {
			continue
		}
		if current.Scope == agentwire.ResticScopeDatabase {
			if s.runDatabaseRow(ctx, current, archive) {
				succeeded = append(succeeded, current)
			}
			s.releaseRepo(current.repo())
			continue
		}
		run, err := s.start(ctx, current, "")
		if err != nil {
			s.releaseRepo(current.repo())
			s.noteRefusal(ctx, current, err)
			continue
		}
		if s.follow(ctx, current, run) {
			succeeded = append(succeeded, current)
		}
		s.releaseRepo(current.repo())
	}
	return succeeded
}

// noteRefusal garde la tentative refusée avant tout ordre : la nuit est
// passée, la carte dit pourquoi, le passage suivant ne la rejoue pas.
func (s *Service) noteRefusal(ctx context.Context, current Backup, cause error) {
	key, isRefusal := refusal.KeyOf(cause)
	if !isRefusal {
		s.logger.Error("nightly restic backup failed", "backup_id", current.ID, "error", cause)
		key = reasonUnknown
	} else {
		s.logger.Warn("nightly restic backup refused", "backup_id", current.ID, "error", cause)
	}
	s.recordAttempt(ctx, current, key)
}

// recordAttempt écrit la tentative d'une sauvegarde qu'aucun ordre n'a lancée :
// refusée, sous cette raison fermée.
func (s *Service) recordAttempt(ctx context.Context, current Backup, reason string) {
	now := s.now()
	if err := s.store.NoteResticRunSent(ctx, current.ID, "", now); err != nil {
		s.logger.Error("note restic attempt", "backup_id", current.ID, "error", err)
		return
	}
	outcome := Outcome{State: StateRefused, Reason: reason, FinishedAt: now}
	if err := s.store.RecordResticOutcome(ctx, current.ID, outcome); err != nil {
		s.logger.Error("record restic refusal", "backup_id", current.ID, "error", err)
	}
	s.changed()
}
