package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
)

// Les variables d'un service telles que l'onglet Variables et un agent IA
// les lisent (D3 §3, niveau 0) : un nom et un état, que le serveur dit et
// que l'écran traduit. Ni valeur, ni longueur : le serveur n'a ni l'une ni
// l'autre à dire (R-SEC-1).

type serviceVariableJSON struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Required bool   `json:"required"`
	Birth    string `json:"birth"`
}

type serviceVariablesResponse struct {
	Variables []serviceVariableJSON `json:"variables"`
}

func serviceVariableToJSON(variable directory.ServiceVariable) serviceVariableJSON {
	return serviceVariableJSON{Name: variable.Name, State: string(variable.State()), Required: variable.Required, Birth: string(variable.Birth)}
}

// listServiceVariables rend les variables d'un service, les déclarées puis
// les noms vus sur la machine et non déclarés.
func (s *Server) listServiceVariables(w http.ResponseWriter, r *http.Request) {
	service, err := s.reader.GetDeclaredService(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, serviceVariablesResponse{Variables: httpx.ConvertAll(service.Variables, serviceVariableToJSON)})
}
