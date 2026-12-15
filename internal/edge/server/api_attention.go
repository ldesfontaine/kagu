package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// La liste « à traiter » telle que l'accueil la lit : des groupes par genre
// et leurs lignes, rangés par le serveur, que l'écran affiche sans les trier,
// les regrouper ni les compléter (R-G1-11).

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
	// Le genre de l'alerte d'une ligne alert_open : l'écran en tire le titre.
	AlertKind string `json:"alert_kind,omitempty"`
	// L'adresse du dossier de diagnostic de l'objet (G1) ; absente tant que
	// son genre n'en a pas.
	Diagnosis string `json:"diagnosis,omitempty"`
}

type attentionGroupJSON struct {
	Kind  string              `json:"kind"`
	Lines []attentionLineJSON `json:"lines"`
}

type attentionResponse struct {
	Groups []attentionGroupJSON `json:"groups"`
}

func attentionGroupToJSON(group attention.Group) attentionGroupJSON {
	return attentionGroupJSON{Kind: string(group.Kind), Lines: httpx.ConvertAll(group.Lines, attentionLineToJSON)}
}

func attentionLineToJSON(line attention.Line) attentionLineJSON {
	return attentionLineJSON{
		Kind:      string(line.Kind),
		Object:    attentionObjectJSON{Type: line.Object.Type, ID: line.Object.ID, Name: line.Object.Name},
		Since:     line.Since.UTC(),
		Screen:    line.Screen,
		AlertKind: string(line.AlertKind),
		Diagnosis: line.Diagnosis,
	}
}

// listAttention rend ce qui attend l'opérateur. Un jeton la lit filtrée par
// sa portée (attentionInReach).
func (s *Server) listAttention(w http.ResponseWriter, r *http.Request) {
	groups, err := attention.List(r.Context(), s.attentionSources())
	if s.failed(w, r, err, nil) {
		return
	}
	if token, byToken := apiTokenFrom(r.Context()); byToken {
		groups, err = s.attentionInReach(r.Context(), token.Reach, groups)
		if s.failed(w, r, err, nil) {
			return
		}
	}
	s.writeAPI(w, http.StatusOK, attentionResponse{Groups: httpx.ConvertAll(groups, attentionGroupToJSON)})
}

// attentionSources : ce que la liste lit, chacun chez son composant ; les
// adresses, dans la base.
func (s *Server) attentionSources() attention.Sources {
	return attention.Sources{Requests: s.verbRequests, Machines: s.machines, Alerts: s.alerts, Services: s.reader, Containers: s.containers, Now: s.now(), Addresses: s.reader, InterfaceHost: s.directory.InterfaceHost()}
}
