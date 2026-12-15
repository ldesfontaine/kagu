package server

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
)

// agentCover dit, pour un service, combien de jetons d'agent IA le couvrent et
// s'il tient la porte (R-G2-10). Le serveur seul le juge, par la garde des
// verbes : un jeton vivant (List écarte l'échu et le révoqué), d'usage agent,
// dont la portée contient le service (serviceInReach). Un service qui tient
// la porte n'est couvert par aucun jeton.
type agentCover struct {
	Tokens    int  `json:"tokens"`
	AtTheDoor bool `json:"at_the_door"`
	// Reference : ce que « Copier la référence » met (directory.Service.AgentReference).
	Reference string `json:"reference"`
}

func (s *Server) agentCoverOf(ctx context.Context, serviceID string) (agentCover, error) {
	found, err := s.reader.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return agentCover{}, err
	}
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return agentCover{}, err
	}
	if found.Definition().HoldsTheDoor(projects) {
		return agentCover{AtTheDoor: true, Reference: found.AgentReference()}, nil
	}
	tokens, err := s.apiTokens.List(ctx)
	if err != nil {
		return agentCover{}, err
	}
	cover := agentCover{Reference: found.AgentReference()}
	for _, token := range tokens {
		if token.Usage == apitoken.UsageAgent && serviceInReach(token.Reach, found) {
			cover.Tokens++
		}
	}
	return cover, nil
}
