package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
)

// Où ranger un service : environment_id, un environnement qui existe (vide :
// nulle part), ou project_name, un projet à créer avec son principal. L'un
// des deux est nommé ; un corps qui ne nomme rien est refusé, il ne vaut pas
// « nulle part ».
type moveRequest struct {
	EnvironmentID *string `json:"environment_id"`
	ProjectName   string  `json:"project_name"`
}

// Un choix d'après la migration : le service, ses anciens projets, le projet
// proposé et s'il y est déjà rangé (applied) ; former_name, son nom d'avant
// s'il est entré sous « <nom>-2 ». options : les projets où le ranger, le
// proposé d'abord, chacun avec son principal (vide : le projet n'existe pas,
// le choisir le crée).
type placementChoiceJSON struct {
	ServiceID       string                `json:"service_id"`
	ServiceName     string                `json:"service_name"`
	MachineName     string                `json:"machine_name"`
	FormerName      string                `json:"former_name"`
	FormerProjects  []string              `json:"former_projects"`
	ProposedProject string                `json:"proposed_project"`
	Applied         bool                  `json:"applied"`
	Options         []placementOptionJSON `json:"options"`
}

type placementOptionJSON struct {
	ProjectName   string `json:"project_name"`
	EnvironmentID string `json:"environment_id"`
}

type placementChoicesResponse struct {
	Choices []placementChoiceJSON `json:"choices"`
}

func placementChoiceToJSON(choice directory.PlacementChoice) placementChoiceJSON {
	return placementChoiceJSON{
		ServiceID: choice.ServiceID, ServiceName: choice.ServiceName, MachineName: choice.MachineName,
		FormerName: choice.FormerName, FormerProjects: choice.FormerProjects,
		ProposedProject: choice.ProposedProject, Applied: choice.Applied,
		Options: httpx.ConvertAll(choice.Options, func(option directory.PlacementOption) placementOptionJSON {
			return placementOptionJSON{ProjectName: option.ProjectName, EnvironmentID: option.EnvironmentID}
		}),
	}
}

func (s *Server) listPlacementChoices(w http.ResponseWriter, r *http.Request) {
	found, err := s.reader.ListPlacementChoices(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, placementChoicesResponse{Choices: httpx.ConvertAll(found, placementChoiceToJSON)})
}

// moveService range le service ailleurs ; rien ne part vers sa machine.
func (s *Server) moveService(w http.ResponseWriter, r *http.Request) {
	var request moveRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	if request.EnvironmentID == nil && request.ProjectName == "" {
		s.failed(w, r, directory.ErrMoveInvalid, nil)
		return
	}
	to := directory.Destination{ProjectName: request.ProjectName}
	if request.EnvironmentID != nil {
		to.EnvironmentID = *request.EnvironmentID
	}
	moved, err := s.directory.MoveService(r.Context(), r.PathValue("id"), to)
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	observed, err := s.observedServices(r.Context(), []directory.Service{moved})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, observed[0])
}
