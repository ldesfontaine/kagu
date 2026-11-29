package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// La liste « à traiter » telle que l'accueil la lit : des lignes rangées par
// le serveur, que l'écran affiche sans les trier ni les compléter (R-G1-11).

type attentionObjectJSON struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type attentionLineJSON struct {
	Kind   string              `json:"kind"`
	Object attentionObjectJSON `json:"object"`
	Since  time.Time           `json:"since"`
	Screen string              `json:"screen"`
}

type attentionResponse struct {
	Lines []attentionLineJSON `json:"lines"`
}

func attentionLineToJSON(line attention.Line) attentionLineJSON {
	return attentionLineJSON{
		Kind:   string(line.Kind),
		Object: attentionObjectJSON{Type: line.Object.Type, ID: line.Object.ID, Name: line.Object.Name},
		Since:  line.Since.UTC(),
		Screen: line.Screen,
	}
}

// listAttention rend ce qui attend l'opérateur. Route de session : un jeton
// la reçoit en 403 jusqu'à l'étape 11, qui l'ouvre filtrée par sa portée.
func (s *Server) listAttention(w http.ResponseWriter, r *http.Request) {
	lines, err := attention.List(r.Context(), attention.Sources{Requests: s.verbRequests, Machines: s.machines, Alerts: s.alerts})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, attentionResponse{Lines: httpx.ConvertAll(lines, attentionLineToJSON)})
}
