package server

import (
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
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

// getServiceDiagnosis rend le dossier de diagnostic du service (G1) : même
// document que celui d'une machine (diagnosis/1), même règle de lecture, coupé
// à 32 Kio (R-G1-5). Un jeton ne reçoit les extraits de journal qu'avec la
// case « lire les journaux » (R-G1-7), ni les textes de tiers.
func (s *Server) getServiceDiagnosis(w http.ResponseWriter, r *http.Request) {
	var audience diagnosis.Audience
	if token, byToken := apiTokenFrom(r.Context()); byToken {
		audience = diagnosis.Audience{WithoutThirdPartyText: true, WithoutLogs: !token.CanRead(verb.LogsRead)}
	}
	document, err := diagnosis.Service(r.Context(), s.serviceDiagnosisSources(), audience, r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, document)
}

// serviceDiagnosisSources : ce que le dossier d'un service lit, chacun chez
// son composant.
func (s *Server) serviceDiagnosisSources() diagnosis.ServiceSources {
	return diagnosis.ServiceSources{
		Services: s.reader, Machines: s.machines, Containers: s.reader, Orders: s.reader, Run: s.reader, Releases: s.reader,
		Captures: s.reader, Alerts: s.reader, Engines: s.reader, Gaps: s.directory, Now: s.now(),
	}
}
