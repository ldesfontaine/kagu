package deploy

import (
	"context"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Gesture nomme un geste sur un service déployé : arrêter, relancer,
// retirer, purger (R-VIE-6). Le plan rend ceux que sa vie permet ; l'écran
// les montre sans les recalculer.
type Gesture string

const (
	GestureStop   Gesture = "stop"
	GestureStart  Gesture = "start"
	GestureRemove Gesture = "remove"
	GesturePurge  Gesture = "purge"
)

// lifeGesture est ce qu'un geste exige de la vie du service, l'ordre qui le
// porte, et la vie que son succès pose. Purger ne pose pas de vie : la
// déclaration part (SettleServiceLife).
type lifeGesture struct {
	name    Gesture
	kind    agentwire.Kind
	from    []directory.Life
	refused error
	after   directory.Life
}

// lifeGestures est la seule table des gestes (D1 « Vie du service ») : ce
// qui tourne, ou a tourné, s'arrête et se retire ; ce qui est arrêté se
// relance ; seul un service retiré se purge (R-D1-8).
var lifeGestures = []lifeGesture{
	{GestureStop, agentwire.KindDockerStop, []directory.Life{
		directory.LifeRunning, directory.LifeFailed, directory.LifeRolledBack, directory.LifeAwaitingDecision,
	}, ErrNotRunning, directory.LifeStopped},
	{GestureStart, agentwire.KindDockerStart, []directory.Life{directory.LifeStopped}, ErrNotStopped, directory.LifeRunning},
	{GestureRemove, agentwire.KindDockerRemove, []directory.Life{
		directory.LifeRunning, directory.LifeFailed, directory.LifeRolledBack, directory.LifeAwaitingDecision, directory.LifeStopped,
	}, ErrAlreadyRemoved, directory.LifeRemoved},
	{GesturePurge, agentwire.KindDockerPurge, []directory.Life{directory.LifeRemoved}, ErrNotRemoved, ""},
}

// GestureKinds : les ordres des gestes sur un service déployé.
func GestureKinds() []agentwire.Kind {
	kinds := make([]agentwire.Kind, 0, len(lifeGestures))
	for _, gesture := range lifeGestures {
		kinds = append(kinds, gesture.kind)
	}
	return kinds
}

// isDeployed : un déploiement a écrit le dossier du service sur la machine.
// Seul un service géré ou libre a un dossier ; sa vie, posée par le résultat
// de chaque ordre (SettleServiceLife), dit s'il y est. Jamais les runs,
// purgés à 90 jours (R-D1-1).
func isDeployed(service directory.Service) bool {
	return service.HasFolder() && service.Life != directory.LifeDeclared
}

// gesturesFrom rend les gestes que la vie du service permet, dans l'ordre de
// la table ; aucun pour un service qui n'est pas déployé.
func gesturesFrom(service directory.Service) []Gesture {
	gestures := []Gesture{}
	if !isDeployed(service) {
		return gestures
	}
	for _, gesture := range lifeGestures {
		if slices.Contains(gesture.from, service.Life) {
			gestures = append(gestures, gesture.name)
		}
	}
	return gestures
}

// lifeGestureNamed rend la ligne d'un geste de la table ; chaque Gesture y a
// la sienne.
func lifeGestureNamed(name Gesture) lifeGesture {
	index := slices.IndexFunc(lifeGestures, func(gesture lifeGesture) bool { return gesture.name == name })
	return lifeGestures[index]
}

// lifeAfterGesture rend la vie que le succès d'un geste pose ; faux pour un
// ordre qui n'est pas un geste de la table, ou qui n'a pas réussi : l'agent
// n'a rien dit de la machine.
func lifeAfterGesture(run action.Run) (life directory.Life, settles, isGesture bool) {
	for _, gesture := range lifeGestures {
		if gesture.kind == run.Kind {
			return gesture.after, run.State == action.StateSucceeded && gesture.after != "", true
		}
	}
	return "", false, false
}

// Stop arrête les conteneurs du service (compose stop) ; le dossier reste.
func (s *Service) Stop(ctx context.Context, serviceID string) (action.Run, error) {
	return s.sendGesture(ctx, serviceID, GestureStop)
}

// Start relance un service arrêté (compose start).
func (s *Service) Start(ctx context.Context, serviceID string) (action.Run, error) {
	return s.sendGesture(ctx, serviceID, GestureStart)
}

// Remove retire les conteneurs du service (compose down, sans -v) : data/,
// conf/ et l'.env restent (R-VIE-6).
func (s *Service) Remove(ctx context.Context, serviceID string) (action.Run, error) {
	return s.sendGesture(ctx, serviceID, GestureRemove)
}

// Purge efface le dossier d'un service retiré ; la déclaration ne part qu'au
// rapport de l'agent, le dossier effacé (R-D1-8).
func (s *Service) Purge(ctx context.Context, serviceID string) (action.Run, error) {
	return s.sendGesture(ctx, serviceID, GesturePurge)
}

// Health juge la santé d'un service déployé (docker.health) : la règle de la
// fenêtre d'une montée, rendue par l'agent. Il ne change ni le service ni sa
// vie ; la chaîne de la restauration en place l'envoie après « Service
// relancé » (T09-16), et le retour aux données d'avant le réemploie (T09-15).
func (s *Service) Health(ctx context.Context, serviceID string) (action.Run, error) {
	return s.sendServiceOrder(ctx, serviceID, agentwire.KindDockerHealth, nil, nil)
}

// sendGesture juge, puis envoie. Ordre des contrôles : le service, son
// dossier, sa vie, son projet partagé ; l'agent, son droit et sa présence se jugent à
// l'envoi (action), le verrou du service à l'écriture du run (R-D1-6). La
// déclaration ne change pas ici : la vie suit le rapport de l'agent.
func (s *Service) sendGesture(ctx context.Context, serviceID string, name Gesture) (action.Run, error) {
	gesture := lifeGestureNamed(name)
	return s.sendServiceOrder(ctx, serviceID, gesture.kind, gesture.from, gesture.refused)
}

// sendServiceOrder envoie l'ordre d'un genre de ServiceParams à la machine du
// service. Sans « from », la vie n'est pas jugée : l'ordre ne la change pas, et
// elle peut ne pas être posée encore quand la chaîne l'envoie juste après un
// geste (le run fini réveille l'attente avant que SettleServiceLife passe).
func (s *Service) sendServiceOrder(ctx context.Context, serviceID string, kind agentwire.Kind, from []directory.Life, refused error) (action.Run, error) {
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	if !service.HasFolder() {
		return action.Run{}, ErrNotDeployed
	}
	// « declared » n'est dans aucune table : un service jamais déployé est
	// refusé par le geste lui-même.
	if from != nil && !slices.Contains(from, service.Life) {
		return action.Run{}, refused
	}
	if from == nil && !isDeployed(service) {
		return action.Run{}, ErrNotDeployed
	}
	// Le projet est celui qui se déduit du dossier (R-D1-7), le seul que
	// l'agent accepte. Partagé, compose down retirerait les conteneurs d'un
	// autre service.
	service.ComposeProject = agentwire.ComposeProjectOf(service.Folder)
	sharedWith, err := s.servicesSharingProject(ctx, service)
	if err != nil {
		return action.Run{}, err
	}
	if len(sharedWith) > 0 {
		return action.Run{}, directory.ErrProjectShared
	}
	params, err := jsonOf(agentwire.ServiceParams{ServiceID: service.ID, Project: service.ComposeProject, Folder: service.Folder})
	if err != nil {
		return action.Run{}, err
	}
	run, err := s.sender.SendForService(ctx, action.ServiceOrder{
		MachineID: service.MachineID, ServiceID: service.ID, Kind: kind, Params: params,
	})
	if err != nil {
		return action.Run{}, err
	}
	s.logger.Info("service gesture sent", "service_id", serviceID, "run_id", run.ID, "kind", string(run.Kind))
	return run, nil
}

// settlePurge efface la déclaration quand l'agent dit le dossier effacé, et
// seulement alors. Un échec, un refus ou un ordre expiré laissent le service
// retiré : la raison est celle du run.
func (s *Service) settlePurge(ctx context.Context, run action.Run) error {
	if run.State != action.StateSucceeded {
		return nil
	}
	if err := s.declarations.PurgeService(ctx, run.ServiceID); err != nil {
		return fmt.Errorf("purge declaration: %w", err)
	}
	return nil
}
