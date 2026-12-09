package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

var (
	ErrRevertNameMismatch = refusal.Invalid("deploy.revert_name_mismatch", "reverting to the data of before asks for the exact name of the service")
	ErrRevertNoChain      = errors.New("deploy: revert with the data of before: no backup or chain configured")
)

// revertDataSubjectPrefix : le sujet d'un retour aux données d'avant, suivi du
// service et d'un identifiant frais (une exécution, jamais un objet stable :
// ARB-21).
const revertDataSubjectPrefix = "revert:"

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
// (R-VIE-10, R-SAUV-7) : la dernière sauvegarde réussie du service qui a fini
// avant la demande du déploiement qui a remplacé la version visée. Dérivée des
// versions et de l'historique des sauvegardes, sans colonne (ARB-78).
func (s *Service) restorePointOf(ctx context.Context, serviceID string, releases []Release, number int) (restic.RestorePoint, error) {
	replacing, found := ReplacedBy(releases, number)
	if s.backups == nil || !found {
		return restic.RestorePoint{}, restic.ErrRestoreNoPoint
	}
	return s.backups.RestorePointBefore(ctx, serviceID, replacing.RequestedAt)
}

// RevertWithDataRefusal rend la clé du refus qui grise « Revenir aussi aux
// données d'avant » pour la version de ce rang, vide si le choix est ouvert :
// l'écran l'affiche tel quel, il ne le recalcule pas.
func (s *Service) RevertWithDataRefusal(ctx context.Context, serviceID string, releases []Release, number int) (string, error) {
	_, err := s.restorePointOf(ctx, serviceID, releases, number)
	if key, refused := refusal.KeyOf(err); refused {
		return key, nil
	}
	return "", err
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
// arrêté. Rend le sujet dont se lisent les étapes ; la chaîne se mène derrière
// la requête.
func (s *Service) RevertWithData(ctx context.Context, serviceID string, number int, typedName string) (string, error) {
	if s.backups == nil || s.chain == nil {
		return "", ErrRevertNoChain
	}
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return "", err
	}
	if typedName != service.Name {
		return "", ErrRevertNameMismatch
	}
	stops, err := stopsBeforeRestore(service.Life)
	if err != nil {
		return "", err
	}
	releases, err := s.Releases(ctx, serviceID)
	if err != nil {
		return "", err
	}
	if _, err := ReleaseNumbered(releases, number); err != nil {
		return "", err
	}
	point, err := s.restorePointOf(ctx, serviceID, releases, number)
	if err != nil {
		return "", err
	}
	prepared, err := s.prepareRevert(ctx, serviceID, number)
	if err != nil {
		return "", err
	}
	skipBackupBefore(&prepared.order)
	fresh, err := ident.New()
	if err != nil {
		return "", fmt.Errorf("draw revert subject: %w", err)
	}
	subject := revertDataSubjectPrefix + serviceID + ":" + fresh
	restored, err := s.backups.PrepareRestoreInPlace(ctx, point, subject)
	if err != nil {
		return "", err
	}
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
	return subject, nil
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

// RevertSteps rend les étapes cochées d'un retour aux données d'avant de ce
// service ; directory.ErrNotFound pour un sujet qui n'est pas le sien.
func (s *Service) RevertSteps(ctx context.Context, serviceID, subject string) ([]action.LinkStep, error) {
	if _, err := s.services.GetDeclaredService(ctx, serviceID); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(subject, revertDataSubjectPrefix+serviceID+":") {
		return nil, directory.ErrNotFound
	}
	steps, err := s.runs.ChainSteps(ctx, subject)
	if err != nil {
		return nil, fmt.Errorf("read revert steps: %w", err)
	}
	return steps, nil
}

// Ce que l'écran dit d'un retour arrêté, selon le maillon qui a échoué : une
// clé de catalogue. Le service reste tel que ce maillon l'a laissé.
const (
	RevertNoteNothingChanged = "service.revert_with_data_nothing_changed"
	RevertNoteStopped        = "service.revert_with_data_stopped"
	RevertNoteSafetyKept     = "service.revert_with_data_safety_kept"
)

// RevertNoteOf rend la clé de la phrase que l'écran dit quand la chaîne s'est
// arrêtée ; vide tant qu'elle va ou qu'elle est finie. Une santé mauvaise a la
// phrase de la restauration en place : le service est reparti, l'instantané
// de sûreté gardé.
func RevertNoteOf(steps []action.LinkStep) string {
	failed := slices.IndexFunc(steps, func(link action.LinkStep) bool { return link.State == step.StateFailed })
	if failed < 0 {
		return ""
	}
	switch steps[failed].Key {
	case step.RestoreStop:
		return RevertNoteNothingChanged
	case step.RestoreSafety:
		return RevertNoteStopped
	case step.RestoreHealth:
		return restic.RestoreUnhealthyNote
	}
	return RevertNoteSafetyKept
}
