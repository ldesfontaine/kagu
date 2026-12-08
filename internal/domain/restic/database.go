package restic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La base de Kagu vers une destination externe (R-E3-2, R-SAUV-2) : la nuit de
// la machine Kagu fait l'archive (reçue par l'agent de cette machine, dans son
// dossier fixe), puis la sauvegarde de ce dossier par son dépôt, dans le même
// passage que ses services. Deux ordres, deux maillons d'un action.Chain : le
// second ne part qu'une fois le premier fini, sinon le dossier partirait sans
// l'archive de la nuit.

// databasePlanned nomme la base dans le plan d'une destination (plannedKey).
const databasePlanned = "database"

// DatabaseArchiver prépare l'archive de la base et l'envoie à l'agent de la
// machine Kagu, dans son dossier fixe ; il rend l'ordre de réception. Le
// composant backup le tient, restic le lit : il ne l'importe pas à l'envers.
type DatabaseArchiver interface {
	SendDatabaseArchive(ctx context.Context) (action.Run, error)
}

// Chainer mène des ordres l'un après l'autre, chacun attendu et jugé (B-2) :
// le composant action.
type Chainer interface {
	Chain(ctx context.Context, subject string, links []action.Link) error
}

// SetDatabaseArchiver et SetChain branchent ce que la nuit de la base envoie ;
// sans eux, la nuit de la base est refusée (database_not_wired).
func (s *Service) SetDatabaseArchiver(archiver DatabaseArchiver) { s.archiver = archiver }
func (s *Service) SetChain(chain Chainer)                        { s.chain = chain }

// ErrDatabaseNotWired : le composant est construit sans de quoi envoyer
// l'archive de la base (une commande hors ligne) ; la nuit n'en part pas.
var ErrDatabaseNotWired = errors.New("restic: nothing wired to send the database archive")

// planDatabase met la base au plan d'une destination : une sauvegarde de portée
// « database » de la machine Kagu, quand la case est cochée et que cette machine
// y a son dépôt. Elle porte l'état, l'historique et l'alerte de la base chez la
// destination, comme un service ; la décocher la retire, sans alerte (R-E3-18).
func (s *Service) planDatabase(ctx context.Context, destination Destination, sources []ExternalSource, backups []Backup, planned map[string]bool) error {
	if !destination.DatabaseIncluded || !hasExternalSource(sources, destination.ID, machine.LocalID) {
		return nil
	}
	planned[plannedKey(destination.ID, databasePlanned)] = true
	if slices.ContainsFunc(backups, func(backup Backup) bool {
		return backup.DestinationID == destination.ID && backup.Scope == agentwire.ResticScopeDatabase
	}) {
		return nil
	}
	id, err := ident.New()
	if err != nil {
		return fmt.Errorf("new backup id: %w", err)
	}
	user, err := agentwire.ResticUserFor(machine.LocalID)
	if err != nil {
		return ErrSourceUnknown
	}
	row := Backup{
		ID: id, Name: brand.ProductName + " → " + destination.Name, SourceMachineID: machine.LocalID, Scope: agentwire.ResticScopeDatabase,
		DestinationID: destination.ID, RepoUser: user, Schedule: ScheduleDaily, Retention: destination.Retention, CreatedAt: s.now(),
	}
	err = s.store.InsertResticBackup(ctx, row)
	if errors.Is(err, ErrBackupExists) {
		row.Name += " (" + databasePlanned + ")"
		err = s.store.InsertResticBackup(ctx, row)
	}
	if err != nil {
		return err
	}
	s.logger.Info("restic database backup planned", "backup_id", id, "destination_id", destination.ID)
	return nil
}

// CarriesDatabase dit si une destination externe porte la base : une
// sauvegarde de portée « database » est au plan. Le plan de la base du composant
// backup laisse alors sa nuit à ce composant, pour qu'elle n'ait lieu qu'une fois.
func (s *Service) CarriesDatabase(ctx context.Context) (bool, error) {
	rows, err := s.databaseBackups(ctx)
	return len(rows) > 0, err
}

func (s *Service) databaseBackups(ctx context.Context) ([]Backup, error) {
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list restic backups: %w", err)
	}
	return slices.DeleteFunc(backups, func(backup Backup) bool { return backup.Scope != agentwire.ResticScopeDatabase }), nil
}

// nightArchive envoie l'archive de la nuit une seule fois, quel que soit le
// nombre de destinations qui portent la base : chaque chaîne la lit, elle ne
// repart pas.
type nightArchive struct {
	archiver DatabaseArchiver
	once     sync.Once
	run      action.Run
	err      error
}

func (n *nightArchive) send(ctx context.Context) (action.Run, error) {
	n.once.Do(func() {
		if n.archiver == nil {
			n.err = ErrDatabaseNotWired
			return
		}
		n.run, n.err = n.archiver.SendDatabaseArchive(ctx)
	})
	return n.run, n.err
}

// archiveFailure est l'archive envoyée dont l'ordre a fini sans réussir : sa
// raison est celle que l'agent a dite, de la liste fermée.
type archiveFailure struct{ reason string }

func (f archiveFailure) Error() string { return "database archive not received: " + f.reason }

// runDatabaseRow mène la nuit de la base vers une destination : l'archive, puis
// le dossier. Une archive qui échoue arrête la chaîne : restic ne part pas, la
// ligne le dit (refusée, la raison de l'archive) et l'alerte est celle de
// l'archive, une seule ; un échec de restic est celui de la ligne. Elle rend
// vrai quand le dossier est parti à la destination.
func (s *Service) runDatabaseRow(ctx context.Context, current Backup, archive *nightArchive) bool {
	if s.chain == nil {
		s.noteRefusal(ctx, current, ErrDatabaseNotWired)
		return false
	}
	var archiveCause, resticCause error
	links := []action.Link{{
		Key: step.BackupDatabaseArchive,
		Send: func(ctx context.Context) (action.Run, error) {
			run, err := archive.send(ctx)
			archiveCause = err
			return run, err
		},
		Judge: func(run action.Run) error {
			if run.State == action.StateSucceeded {
				return nil
			}
			archiveCause = archiveFailure{reason: runReason(run.State, run.Reason)}
			return archiveCause
		},
	}, {
		Key: step.BackupDatabaseFolder,
		Send: func(ctx context.Context) (action.Run, error) {
			run, err := s.start(ctx, current, "")
			resticCause = err
			return run, err
		},
		Judge: func(run action.Run) error {
			if run.State == action.StateSucceeded {
				return nil
			}
			if isServerFinished(run) {
				s.noteServerFinished(s.lifetime, current, run, run)
			}
			return fmt.Errorf("restic backup of the database folder: %s", run.State)
		},
	}}
	subject, err := ident.New()
	if err != nil {
		s.logger.Error("new database night id", "error", err)
		return false
	}
	switch err := s.chain.Chain(ctx, "database-night:"+subject, links); {
	case err == nil:
		return true
	case resticCause != nil:
		s.noteRefusal(ctx, current, resticCause)
	case archiveCause != nil:
		s.noteArchiveFailed(ctx, current, archiveCause)
	default:
		s.logger.Warn("database night not finished", "backup_id", current.ID, "error", err)
	}
	return false
}

// noteArchiveFailed garde la tentative dont l'archive n'est pas arrivée : la nuit
// est passée, le passage suivant ne la rejoue pas. La ligne est refusée sous la
// raison de l'archive ; l'alerte est celle de l'archive (backup_failed, R-E3-7).
func (s *Service) noteArchiveFailed(ctx context.Context, current Backup, cause error) {
	reason := reasonUnknown
	var failed archiveFailure
	if key, isRefusal := refusal.KeyOf(cause); isRefusal {
		reason = key
	} else if errors.As(cause, &failed) {
		reason = failed.reason
	}
	s.logger.Warn("database archive not received", "backup_id", current.ID, "reason", reason)
	s.recordAttempt(ctx, current, reason)
}

// RunDatabaseNow lance tout de suite la nuit de la base vers chaque destination
// qui la porte : l'archive part d'abord (son refus est rendu à l'appelant), le
// reste se mène derrière la requête.
func (s *Service) RunDatabaseNow(ctx context.Context) (action.Run, error) {
	rows, err := s.databaseBackups(ctx)
	if err != nil {
		return action.Run{}, err
	}
	if len(rows) == 0 {
		return action.Run{}, ErrBackupNotFound
	}
	return s.startDatabaseRows(ctx, rows)
}

// startDatabaseRows réserve les dépôts, envoie l'archive, puis mène les chaînes
// derrière la requête. Un dépôt qui reçoit déjà une sauvegarde refuse tout.
func (s *Service) startDatabaseRows(ctx context.Context, rows []Backup) (action.Run, error) {
	var claimed []Backup
	releaseAll := func() {
		for _, row := range claimed {
			s.releaseRepo(row.repo())
		}
	}
	for _, row := range rows {
		if !s.claimRepo(row.repo()) {
			releaseAll()
			return action.Run{}, ErrBackupRunning
		}
		claimed = append(claimed, row)
	}
	archive := &nightArchive{archiver: s.archiver}
	run, err := archive.send(ctx)
	if err != nil {
		releaseAll()
		return action.Run{}, err
	}
	// La requête finie, son contexte l'est aussi : le suivi garde l'acteur.
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		for _, row := range claimed {
			s.runDatabaseRow(followCtx, row, archive)
			s.releaseRepo(row.repo())
		}
	}()
	return run, nil
}
