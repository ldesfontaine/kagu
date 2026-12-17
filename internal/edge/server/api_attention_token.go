package server

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// attentionInReach rend à un jeton la liste « à traiter » qu'il a le droit de
// voir (R-G1-11, R-GESTE-9) : les lignes dont l'objet est dans sa portée, hors
// de tout ce qui tient la porte (R-A4-14), un groupe sans ligne en moins.
func (s *Server) attentionInReach(ctx context.Context, reach apitoken.Reach, groups []attention.Group) ([]attention.Group, error) {
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	judge := s.newScopeJudge(ctx, reach)
	kept := []attention.Group{}
	for _, group := range groups {
		lines := []attention.Line{}
		for _, line := range group.Lines {
			shown, err := lineOpenToToken(judge, projects, line)
			if err != nil {
				return nil, err
			}
			if shown {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			kept = append(kept, attention.Group{Kind: group.Kind, Lines: lines})
		}
	}
	return kept, nil
}

// lineOpenToToken juge une ligne. Une demande à confirmer attend une personne,
// et une adresse ne se rattache à aucune portée : ni l'une ni l'autre n'est
// montrée à un jeton (le doute ferme). Une alerte vaut par sa machine et son
// service (alertReached), pas par le genre de son objet : une alerte du compte
// ou du serveur n'a ni l'un ni l'autre et n'est rendue à aucun jeton. Le reste
// vaut par son objet : dans la portée, et ni le socle ni un service qui tient
// la porte.
func lineOpenToToken(judge *scopeJudge, projects []directory.Project, line attention.Line) (bool, error) {
	if line.Object.Type == attention.ObjectVerbRequest || line.Object.Type == attention.ObjectAddress {
		return false, nil
	}
	var object reachedObject
	if line.Kind == attention.KindAlertOpen {
		object = alertReached(alert.Alert{MachineID: line.MachineID, ServiceID: line.ServiceID})
	} else {
		var err error
		if object, err = judge.objectNamed(line.Object.Type, line.Object.ID); err != nil {
			return false, err
		}
	}
	if object.isNone() {
		return false, nil
	}
	if directory.EnvironmentOfTheBase(projects, object.environmentID) {
		return false, nil
	}
	if object.serviceID != "" {
		service, found, err := judge.service(object.serviceID)
		if err != nil {
			return false, err
		}
		if found && service.Definition().HoldsTheDoor(projects) {
			return false, nil
		}
	}
	return judge.inReach(object)
}
