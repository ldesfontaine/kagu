package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

var (
	ErrRevertNameMismatch = refusal.Invalid("deploy.revert_name_mismatch", "reverting to the data of before asks for the exact name of the service")
	ErrRevertNoChain      = errors.New("deploy: revert with the data of before: no backup or chain configured")
)

// ReplacedBy rend la version qui a remplacé celle de ce rang (R-VIE-10) : la
// première, plus récente, qui a pris sa place. Une version en échec ou
// refusée ne l'a pas remplacée : la précédente tournait encore. releases va
// du rang le plus haut au plus bas.
func ReplacedBy(releases []Release, number int) (Release, bool) {
	for index := len(releases) - 1; index >= 0; index-- {
		candidate := releases[index]
		if candidate.Number > number && candidate.State != ReleaseFailed && candidate.State != ReleaseRefused {
			return candidate, true
		}
	}
	return Release{}, false
}

// restorePointOf rend la sauvegarde où le retour aux données d'avant reprend
// (R-VIE-10, R-SAUV-7), pour une version : la demande de restoreQueryOf.
func (s *Service) restorePointOf(ctx context.Context, serviceID string, releases []Release, number int) (restic.RestorePoint, error) {
	query, err := s.restoreQueryOf(ctx, releases, number)
	if err != nil {
		return restic.RestorePoint{}, err
	}
	return s.backups.RestorePointBefore(ctx, serviceID, query.Before, query.BackupRunID)
}

// restoreQueryOf rend la demande qui situe le retour aux données d'avant de la
// version de ce rang : celle d'avant le déploiement qui l'a remplacée, par le
// run du premier maillon de ce déploiement (T09-11), sinon la dernière
// sauvegarde réussie du service qui a fini avant sa demande. Dérivée des
// versions, des maillons et de l'historique des sauvegardes, sans colonne
// (ARB-78). Sans version remplaçante ni sauvegardes, restic.ErrRestoreNoPoint.
func (s *Service) restoreQueryOf(ctx context.Context, releases []Release, number int) (restic.RestoreQuery, error) {
	replacing, found := ReplacedBy(releases, number)
	if s.backups == nil || !found {
		return restic.RestoreQuery{}, restic.ErrRestoreNoPoint
	}
	backupRunID, err := s.backupBeforeRunOf(ctx, replacing)
	if err != nil {
		return restic.RestoreQuery{}, err
	}
	return restic.RestoreQuery{Before: replacing.RequestedAt, BackupRunID: backupRunID}, nil
}

// backupBeforeRunOf rend le run de la sauvegarde d'avant le déploiement de
// cette version : le premier maillon de sa chaîne (chainAfterBackup) ; vide
// si ce déploiement n'en a pas eu.
func (s *Service) backupBeforeRunOf(ctx context.Context, release Release) (string, error) {
	if release.RunID == "" {
		return "", nil
	}
	links, err := s.runs.ChainStepsOfRun(ctx, release.RunID)
	if err != nil {
		return "", fmt.Errorf("read deployment chain: %w", err)
	}
	if len(links) == 0 || links[0].Key != step.DeployBackupBefore {
		return "", nil
	}
	return links[0].RunID, nil
}

// RevertDataRefusals rend, pour chaque rang demandé, la clé du refus qui
// grise « Revenir aussi aux données d'avant », vide si le choix est ouvert :
// l'écran l'affiche tel quel, il ne le recalcule pas. L'historique des
// sauvegardes est lu une fois pour tous les rangs.
func (s *Service) RevertDataRefusals(ctx context.Context, serviceID string, releases []Release, numbers []int) (map[int]string, error) {
	noPoint, _ := refusal.KeyOf(restic.ErrRestoreNoPoint)
	refusals := make(map[int]string, len(numbers))
	var asked []int
	var queries []restic.RestoreQuery
	for _, number := range numbers {
		query, err := s.restoreQueryOf(ctx, releases, number)
		if errors.Is(err, restic.ErrRestoreNoPoint) {
			refusals[number] = noPoint
			continue
		}
		if err != nil {
			return nil, err
		}
		asked = append(asked, number)
		queries = append(queries, query)
	}
	if len(queries) == 0 {
		return refusals, nil
	}
	outcomes, err := s.backups.RestorePointsBefore(ctx, serviceID, queries)
	if err != nil {
		return nil, err
	}
	for at, outcome := range outcomes {
		key, refused := refusal.KeyOf(outcome.Err)
		if !refused && outcome.Err != nil {
			return nil, outcome.Err
		}
		refusals[asked[at]] = key
	}
	return refusals, nil
}

// RevertWithData revient à la version de ce rang et aux données d'avant son
// remplacement (R-VIE-10, niveau 3 : le nom du service tapé). Une chaîne
// (brique B-2), dans cet ordre : arrêter le service s'il tourne, l'instantané
// de sûreté de l'état présent, restaurer en place la sauvegarde d'avant le
// déploiement qui l'a remplacée, docker.update vers la version, la santé. Les
// données ne sont jamais restaurées sous un service qui tourne, ni avant que la
// version soit déployée. Un maillon en échec arrête la chaîne : le service reste
// tel que le maillon l'a laissé, et l'instantané de sûreté est gardé. Tout se
// juge avant le premier maillon (R-B2-8) : un refus ne laisse pas un service
// arrêté. Rend la restauration en place que la chaîne mène, dont se lisent
// les étapes ; la chaîne se mène derrière la requête.
func (s *Service) RevertWithData(ctx context.Context, serviceID string, number int, typedName string) (RevertStarted, error) {
	if s.backups == nil || s.chain == nil {
		return RevertStarted{}, ErrRevertNoChain
	}
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return RevertStarted{}, err
	}
	if typedName != service.Name {
		return RevertStarted{}, ErrRevertNameMismatch
	}
	stops, err := stopsBeforeRestore(service.Life)
	if err != nil {
		return RevertStarted{}, err
	}
	releases, err := s.Releases(ctx, serviceID)
	if err != nil {
		return RevertStarted{}, err
	}
	if _, err := ReleaseNumbered(releases, number); err != nil {
		return RevertStarted{}, err
	}
	point, err := s.restorePointOf(ctx, serviceID, releases, number)
	if err != nil {
		return RevertStarted{}, err
	}
	prepared, err := s.prepareRevert(ctx, serviceID, number)
	if err != nil {
		return RevertStarted{}, err
	}
	skipBackupBefore(&prepared.order)
	restored, err := s.backups.PrepareRestoreInPlace(ctx, point)
	if err != nil {
		return RevertStarted{}, err
	}
	subject := restored.Subject
	links := s.revertDataLinks(serviceID, stops, restored, prepared)
	followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer restored.Release()
		if err := s.chain.Chain(followCtx, subject, links); err != nil {
			s.logger.Warn("revert with data stopped", "service_id", serviceID, "subject", subject, "error", err)
			return
		}
		s.logger.Info("revert with data done", "service_id", serviceID, "subject", subject)
	}()
	return RevertStarted{MachineID: point.Backup.SourceMachineID, BackupID: point.Backup.ID, Subject: subject}, nil
}

// RevertStarted : un retour aux données d'avant est une restauration en place
// de cette sauvegarde, suivie de la version ; ses étapes se lisent comme les
// siennes (restic.RestoreSteps), par la machine source, la sauvegarde et le
// sujet de la chaîne.
type RevertStarted struct {
	MachineID string
	BackupID  string
	Subject   string
}

// stopsBeforeRestore dit s'il faut arrêter le service avant de restaurer : ce
// qui tourne, ou a tourné, s'arrête (la table des gestes) ; un service déjà
// arrêté n'a rien à arrêter ; tout autre a sa raison de refus.
func stopsBeforeRestore(life directory.Life) (bool, error) {
	stop := lifeGestureNamed(GestureStop)
	switch {
	case slices.Contains(stop.from, life):
		return true, nil
	case life == directory.LifeStopped:
		return false, nil
	}
	return false, stop.refused
}

// revertDataLinks : arrêter (si le service tourne), l'instantané de sûreté,
// les données, la version (docker.update, sans la sauvegarde d'avant : l'état
// présent est déjà gardé), puis la santé, jugée comme celle d'une
// restauration en place (T09-16).
func (s *Service) revertDataLinks(serviceID string, stops bool, restored restic.InPlaceRestore, prepared preparedOrder) []action.Link {
	var links []action.Link
	if stops {
		links = append(links, action.Link{
			Key: step.RestoreStop, Judge: succeededLink,
			Send: func(ctx context.Context) (action.Run, error) { return s.Stop(ctx, serviceID) },
		})
	}
	return append(links, restored.Safety, restored.Data,
		action.Link{
			Key: step.DeployFiles, Judge: succeededLink,
			Send: func(ctx context.Context) (action.Run, error) {
				return s.sendOrder(ctx, prepared.order, prepared.afterSent)
			},
		},
		action.Link{
			Key: step.RestoreHealth, Judge: succeededLink,
			Send: func(ctx context.Context) (action.Run, error) { return s.Health(ctx, serviceID) },
		},
	)
}
