package restic

import (
	"context"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// Ce que la sauvegarde d'avant un déploiement fera pour un service (R-SAUV-7,
// R-E3-13) ; vide : rien (pas de base, environnement décoché, sorti du plan,
// ou machine sans dépôt chez la destination).
const (
	BeforeDeployBackup        = "backup"
	BeforeDeployNoDestination = "no_destination"
)

// BeforeDeploy dit ce qui précède le déploiement d'un service, et la
// sauvegarde du plan qui part alors (BackupID, vide sauf pour « backup »).
type BeforeDeploy struct {
	Plan     string
	BackupID string
}

// BeforeDeploy est la seule définition de la sauvegarde d'avant : le service a
// une base (databasesOf, R-SAUV-6), une destination existe, et le plan
// d'office d'une destination le sauvegarde : sa ligne de restic_backups,
// que SyncPlan écrit quand il y entre et retire quand il en sort
// (environnement décoché, R-E3-18 ; sorti du plan). Sans destination, le
// déploiement le propose et prévient. La première destination qui le
// sauvegarde suffit.
func (s *Service) BeforeDeploy(ctx context.Context, serviceID string) (BeforeDeploy, error) {
	service, err := s.store.ResticService(ctx, serviceID)
	if err != nil {
		return BeforeDeploy{}, fmt.Errorf("get declared service: %w", err)
	}
	docker, err := s.store.ResticServiceDocker(ctx, serviceID)
	if err != nil {
		return BeforeDeploy{}, fmt.Errorf("read service docker inventory: %w", err)
	}
	if content, _ := deriveContent(service, docker); len(content.Databases) == 0 {
		return BeforeDeploy{}, nil
	}
	destinations, err := s.store.ListExternalDestinations(ctx)
	if err != nil {
		return BeforeDeploy{}, fmt.Errorf("list external destinations: %w", err)
	}
	if len(destinations) == 0 {
		return BeforeDeploy{Plan: BeforeDeployNoDestination}, nil
	}
	backups, err := s.store.ListResticBackups(ctx)
	if err != nil {
		return BeforeDeploy{}, fmt.Errorf("list restic backups: %w", err)
	}
	for _, backup := range backups {
		if backup.ServiceID == serviceID && backup.DestinationID != "" {
			return BeforeDeploy{Plan: BeforeDeployBackup, BackupID: backup.ID}, nil
		}
	}
	return BeforeDeploy{}, nil
}

// RunBeforeDeploy lance la sauvegarde d'avant un déploiement, celle que
// BeforeDeploy a désignée. Son run est rattaché au service : le verrou du
// service tient toute la chaîne du déploiement (R-D1-6, ARB-93). Elle se suit
// comme « Sauvegarder maintenant ».
func (s *Service) RunBeforeDeploy(ctx context.Context, backupID string) (action.Run, error) {
	current, err := s.store.GetResticBackup(ctx, backupID)
	if err != nil {
		return action.Run{}, err
	}
	return s.runNow(ctx, current, current.ServiceID)
}
