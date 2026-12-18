package server

import (
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/view/activity"
)

// maxTokenFilterRunes borne le filtre « jeton » : un identifiant de jeton est
// plus court.
const maxTokenFilterRunes = 64

// agentActivityLineJSON est une ligne du journal, telle que /api/audit la
// rend, et l'adresse du dossier de diagnostic de l'objet touché.
type agentActivityLineJSON struct {
	auditEventJSON
	Diagnosis string `json:"diagnosis,omitempty"`
	// Screen est la fiche de cet objet, où l'écran montre son dossier.
	Screen string `json:"screen,omitempty"`
}

type agentActivityResponse struct {
	Lines []agentActivityLineJSON `json:"lines"`
	// NextBefore est le curseur de la page suivante ; null quand la page
	// n'était pas pleine.
	NextBefore *int64 `json:"next_before"`
}

// listAgentActivity rend ce que les jetons ont fait, lu dans l'audit (G2).
// Route d'opérateur : un jeton la reçoit en 403, il ne lit pas ce que les
// autres ont fait.
func (s *Server) listAgentActivity(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	token := values.Get("token")
	var before int64
	if text := values.Get("before"); text != "" {
		var err error
		if before, err = strconv.ParseInt(text, 10, 64); err != nil || before < 1 {
			s.writeAPIError(w, http.StatusBadRequest, codeBadQuery)
			return
		}
	}
	if utf8.RuneCountInString(token) > maxTokenFilterRunes {
		s.writeAPIError(w, http.StatusBadRequest, codeBadQuery)
		return
	}
	page, err := activity.List(r.Context(), s.reader, token, before, auditDefaultLimit)
	if s.failed(w, r, err, nil) {
		return
	}
	response := agentActivityResponse{Lines: httpx.ConvertAll(page.Lines, agentActivityLineToJSON)}
	if page.NextBefore != 0 {
		response.NextBefore = &page.NextBefore
	}
	s.writeAPI(w, http.StatusOK, response)
}

func agentActivityLineToJSON(line activity.Line) agentActivityLineJSON {
	return agentActivityLineJSON{auditEventJSON: auditEventToJSON(line.Event), Diagnosis: line.Diagnosis, Screen: line.Screen}
}
