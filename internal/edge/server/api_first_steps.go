package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/view/firststeps"
)

// « Premiers pas » tels que l'accueil les lit : les lignes et leur état, que
// l'écran affiche sans en juger (06 §4.3). Vide quand tout est fait.

type firstStepJSON struct {
	Step   string `json:"step"`
	Done   bool   `json:"done"`
	Screen string `json:"screen"`
}

type firstStepsResponse struct {
	Steps []firstStepJSON `json:"steps"`
}

func firstStepToJSON(line firststeps.Line) firstStepJSON {
	return firstStepJSON{Step: string(line.Step), Done: line.Done, Screen: line.Screen}
}

// listFirstSteps rend les premiers pas de l'installation. Route de session :
// elle n'est pas ouverte aux jetons.
func (s *Server) listFirstSteps(w http.ResponseWriter, r *http.Request) {
	lines, err := firststeps.List(r.Context(), firststeps.Sources{Machines: s.machines, Targets: s.restic, Deployments: s.reader, Access: s.auth})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, firstStepsResponse{Steps: httpx.ConvertAll(lines, firstStepToJSON)})
}
