package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/view/diagnosis"
)

// getMachineDiagnosis rend le dossier de diagnostic de la machine (G1) : des
// données déjà stockées, jamais un appel à l'agent. Il répond machine éteinte
// et ne prend aucune place de lecture de journaux (R-G1-1). Lecture de niveau
// 0, ouverte aux jetons ; un jeton ne reçoit pas les textes de tiers tant que
// la marque non fiable n'existe pas (T11-02), comme pour l'entretien et
// l'exposition.
func (s *Server) getMachineDiagnosis(w http.ResponseWriter, r *http.Request) {
	document, err := diagnosis.Machine(r.Context(), s.diagnosisSources(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		document = document.WithoutThirdPartyText()
	}
	s.writeAPI(w, http.StatusOK, document)
}

// diagnosisSources : ce que le dossier lit, chacun chez son composant.
func (s *Server) diagnosisSources() diagnosis.Sources {
	return diagnosis.Sources{
		Machines: s.machines, Resources: s.resources, Orders: s.reader, Alerts: s.reader, Engines: s.reader, Gaps: s.directory,
		OSUpdates: s.osUpdates, Exposure: s.exposure, SSHKeys: s.sshKeys, Now: s.now(),
	}
}
