package backup

import (
	"context"
	"errors"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// DatabaseCarrier dit si une destination externe porte la base, et la mène :
// la nuit de la base est alors celle de ce composant (archive, puis le dossier
// vers la destination, R-E3-2), pas celle du plan. Le composant restic le tient.
type DatabaseCarrier interface {
	// CarriesDatabase : une destination externe porte la base de Kagu.
	CarriesDatabase(ctx context.Context) (bool, error)
	// RunDatabaseNow mène tout de suite la même chaîne que la nuit et rend
	// l'ordre de l'archive.
	RunDatabaseNow(ctx context.Context) (action.Run, error)
}

// SetDatabaseCarrier branche le composant qui porte la base vers une
// destination externe ; nil est toléré (rien ne la porte).
func (s *Service) SetDatabaseCarrier(carrier DatabaseCarrier) { s.carrier = carrier }

// isCarried dit si le plan de ce sujet est mené par le porteur de la base : le
// plan de la base, tant qu'une destination externe la porte. Une lecture qui
// échoue se journalise et laisse le plan à lui-même : l'archive part quand même.
func (s *Service) isCarried(ctx context.Context, subject string) bool {
	if s.carrier == nil || subject != SubjectDatabase {
		return false
	}
	carried, err := s.carrier.CarriesDatabase(ctx)
	if err != nil {
		s.logger.Error("read database carrier", "error", err)
		return false
	}
	return carried
}

// DatabaseDestination est où va l'archive quand une destination externe porte
// la base : l'agent de la machine Kagu, dans son dossier fixe, celui que
// setup lui ouvre (backup.receive) et que son dépôt sauvegarde ensuite.
func DatabaseDestination() Destination {
	return Destination{ID: brand.AgentDatabaseBackupsName, Name: brand.AgentDatabaseBackupsName, MachineID: machine.LocalID, Path: brand.AgentDatabaseBackupsDir}
}

// SendDatabaseArchive prépare l'archive de la base et l'envoie à l'agent de la
// machine Kagu, dans son dossier fixe, puis lui demande d'élaguer ; il rend
// l'ordre backup.receive, dont l'état dit si elle est arrivée. Son issue
// s'écrit dans l'historique du plan, comme celle d'une nuit du plan seul.
func (s *Service) SendDatabaseArchive(ctx context.Context) (action.Run, error) {
	if s.sender == nil || s.parcels == nil {
		return action.Run{}, ErrNotWired
	}
	s.running.Lock()
	defer s.running.Unlock()
	plan, err := s.databasePlan(ctx)
	if err != nil {
		return action.Run{}, err
	}
	local := DatabaseDestination()
	return s.runOnServer(ctx, plan, &local)
}

// databasePlan rend le plan de la base s'il existe (son nombre gardé est celui
// de l'opérateur) ; sinon le plan par défaut : la destination externe qui porte
// la base n'a pas à créer un plan que rien d'autre ne demande.
func (s *Service) databasePlan(ctx context.Context) (Plan, error) {
	plan, err := s.readPlan(ctx, SubjectDatabase)
	if errors.Is(err, ErrPlanMissing) {
		return Plan{ID: SubjectDatabase, Subject: SubjectDatabase, SourceKind: SourceDatabase, Keep: DefaultKeep}, nil
	}
	return plan, err
}
