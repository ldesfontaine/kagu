package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// reachedObject est ce que la portée d'un jeton juge sur une ligne ou un
// objet : sa machine, son service, son environnement (ou, pour un projet,
// tous les siens), chacun vide quand la ligne ne le dit pas. environmental
// dit que l'objet se range par environnement (un service, un conteneur, une
// alerte de service) plutôt que par machine (une sonde, une tâche).
type reachedObject struct {
	machineID      string
	serviceID      string
	environmentID  string
	environmentIDs []string
	environmental  bool
}

// isNone dit que l'objet ne se rattache à rien : ni machine, ni service, ni
// environnement. Une connexion, un réglage, un compte, un objet retiré n'ont
// pas d'objet de portée.
func (o reachedObject) isNone() bool {
	return o.machineID == "" && o.serviceID == "" && o.environmentID == "" && len(o.environmentIDs) == 0
}

// scopeJudge juge les lignes d'une lecture contre la portée du jeton
// (R-A4-17). Il tient ce qu'il a déjà lu : une lecture de deux cents lignes
// ne relit pas deux cents fois le même service.
type scopeJudge struct {
	server   *Server
	ctx      context.Context
	reach    apitoken.Reach
	services map[string]directory.Service
	loaded   bool
	// Les objets nommés par (sorte, identifiant), résolus une fois.
	named map[string]reachedObject
}

func (s *Server) newScopeJudge(ctx context.Context, reach apitoken.Reach) *scopeJudge {
	return &scopeJudge{server: s, ctx: ctx, reach: reach, named: map[string]reachedObject{}}
}

// inReach est le seul juge d'un objet lu : un jeton sans limite voit tout. Un
// objet rangé par environnement se juge sur les environnements et les
// services de la portée si elle en limite, comme un verbe de service
// (serviceInReach, projectInReach) ; une portée limitée aux seules machines
// juge tout par la machine, comme pour ses verbes. Le doute ferme : un objet
// qu'on ne sait pas rattacher n'est rendu qu'à un jeton sans limite.
func (j *scopeJudge) inReach(object reachedObject) (bool, error) {
	if !j.reach.IsLimited() {
		return true, nil
	}
	if object.isNone() {
		return false, nil
	}
	if !object.environmental || !j.reach.IsLimitedByEnvironment() {
		return j.reach.AllowsMachine(object.machineID), nil
	}
	switch {
	case len(object.environmentIDs) > 0:
		return !j.reach.OnlyServices && !slices.ContainsFunc(object.environmentIDs, func(id string) bool { return !j.reach.AllowsEnvironment(id) }), nil
	case object.serviceID != "":
		return j.serviceReached(object)
	}
	return object.environmentID != "" && !j.reach.OnlyServices && j.reach.AllowsEnvironment(object.environmentID), nil
}

// serviceReached juge un service : son environnement est celui que la ligne
// dit, sinon celui que l'annuaire en sait.
func (j *scopeJudge) serviceReached(object reachedObject) (bool, error) {
	service := directory.Service{ID: object.serviceID, EnvironmentID: object.environmentID}
	if service.EnvironmentID == "" {
		found, known, err := j.service(object.serviceID)
		if err != nil || !known {
			return false, err
		}
		service = found
	}
	return serviceInReach(j.reach, service), nil
}

// service rend le service déclaré, lu une fois pour toute la lecture.
func (j *scopeJudge) service(id string) (directory.Service, bool, error) {
	if !j.loaded {
		listed, err := j.server.reader.ListDeclaredServices(j.ctx, directory.Filter{})
		if err != nil {
			return directory.Service{}, false, err
		}
		j.services = make(map[string]directory.Service, len(listed))
		for _, service := range listed {
			j.services[service.ID] = service
		}
		j.loaded = true
	}
	service, found := j.services[id]
	return service, found, nil
}

// objectNamed rend ce qu'une ligne d'audit ou une route vise, par sa sorte et
// son identifiant. Une sorte qu'on ne sait pas rattacher (une connexion, un
// réglage, un compte) rend l'objet vide : sans machine ni environnement, il
// n'est dans la portée d'aucun jeton limité.
func (j *scopeJudge) objectNamed(kind, id string) (reachedObject, error) {
	key := kind + "\x00" + id
	if found, ok := j.named[key]; ok {
		return found, nil
	}
	object, err := j.resolve(kind, id)
	if err != nil {
		return reachedObject{}, err
	}
	j.named[key] = object
	return object, nil
}

func (j *scopeJudge) resolve(kind, id string) (reachedObject, error) {
	reader := j.server.reader
	switch kind {
	case string(audit.ObjectMachine):
		return reachedObject{machineID: id}, nil
	case string(audit.ObjectEnvironment):
		return reachedObject{environmentID: id, environmental: true}, nil
	case string(audit.ObjectProject):
		project, err := reader.GetProject(j.ctx, id)
		object := reachedObject{environmental: true}
		for _, environment := range project.Environments {
			object.environmentIDs = append(object.environmentIDs, environment.ID)
		}
		return object, ignoring(err, directory.ErrProjectNotFound)
	case string(audit.ObjectService):
		service, found, err := j.service(id)
		if err != nil || !found {
			return reachedObject{}, err
		}
		return reachedObject{machineID: service.MachineID, serviceID: service.ID, environmentID: service.EnvironmentID, environmental: true}, nil
	case string(audit.ObjectProbe):
		found, err := reader.GetProbe(j.ctx, id)
		return reachedObject{machineID: found.MachineID}, ignoring(err, probe.ErrNotFound)
	case string(audit.ObjectHeartbeat):
		found, err := reader.GetHeartbeat(j.ctx, id)
		return reachedObject{machineID: found.MachineID}, ignoring(err, heartbeat.ErrNotFound)
	case "container":
		found, err := reader.GetContainer(j.ctx, id)
		return reachedObject{machineID: found.MachineID, serviceID: found.DeclaredServiceID, environmental: true}, ignoring(err, container.ErrNotFound)
	}
	return reachedObject{}, nil
}

// ignoring rend nil pour l'absence d'un objet (il a été retiré : la ligne
// reste, sans portée), l'erreur sinon.
func ignoring(err, absent error) error {
	if errors.Is(err, absent) {
		return nil
	}
	return err
}

// textAt lit le texte d'un champ de la ligne, à une clé ou à une suite de
// clés pointées (« machine.id ») ; vide pour un champ absent ou qui n'est pas
// un texte.
func textAt(row map[string]any, path string) string {
	var node any = row
	for _, key := range strings.Split(path, ".") {
		object, isObject := node.(map[string]any)
		if !isObject {
			return ""
		}
		node = object[key]
	}
	text, _ := node.(string)
	return text
}

// keepInReach ne garde que les éléments que la portée du jeton admet : le
// juge des listes que le handler fait lui-même (une alerte, un conteneur).
func keepInReach[T any](judge *scopeJudge, items []T, reached func(T) reachedObject) ([]T, error) {
	if !judge.reach.IsLimited() {
		return items, nil
	}
	kept := make([]T, 0, len(items))
	for _, item := range items {
		admitted, err := judge.inReach(reached(item))
		if err != nil {
			return nil, err
		}
		if admitted {
			kept = append(kept, item)
		}
	}
	return kept, nil
}

// limitedTokenFrom rend le jeton qui lit, quand sa portée est limitée : la
// lecture se fait alors dans cette portée.
func limitedTokenFrom(ctx context.Context) (apitoken.Token, bool) {
	token, byToken := apiTokenFrom(ctx)
	return token, byToken && token.Reach.IsLimited()
}
