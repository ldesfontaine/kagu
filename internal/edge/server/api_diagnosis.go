package server

import (
	"context"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/view/diagnosis"
)

// getMachineDiagnosis rend le dossier de diagnostic de la machine (G1) : des
// données déjà stockées, jamais un appel à l'agent. Il répond machine éteinte
// et ne prend aucune place de lecture de journaux (R-G1-1). Lecture de niveau
// 0, ouverte aux jetons : les textes de tiers sortent marqués (R-A4-15, registre
// des lectures).
func (s *Server) getMachineDiagnosis(w http.ResponseWriter, r *http.Request) {
	catalog, err := s.diagnosisCatalog(r.Context())
	if err != nil {
		s.apiInternalError(w, r, err)
		return
	}
	document, err := diagnosis.Machine(r.Context(), s.diagnosisSources(catalog), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, document)
}

// diagnosisCatalog : le catalogue de la langue du serveur, d'où viennent les
// phrases (why) des textes de tiers du dossier ; la même à la session et au
// jeton (R-G1-4).
func (s *Server) diagnosisCatalog(ctx context.Context) (lang.Catalog, error) {
	code, err := s.language(ctx)
	if err != nil {
		return lang.Catalog{}, err
	}
	return s.catalogs.For(code), nil
}

// diagnosisSources : ce que le dossier lit, chacun chez son composant.
func (s *Server) diagnosisSources(catalog lang.Catalog) diagnosis.Sources {
	return diagnosis.Sources{
		Machines: s.machines, Resources: s.resources, Orders: s.reader, Alerts: s.reader, Engines: s.reader, Gaps: s.directory,
		OSUpdates: s.osUpdates, Exposure: s.exposure, SSHKeys: s.sshKeys, Now: s.now(), Catalog: catalog,
	}
}

// getServiceDiagnosis rend le dossier de diagnostic du service (G1) : même
// document que celui d'une machine (diagnosis/1), même règle de lecture, coupé
// à 32 Kio (R-G1-5). Un jeton ne reçoit les extraits de journal qu'avec la
// case « lire les journaux » (R-G1-7) ; les textes de tiers sortent marqués
// (R-A4-15).
func (s *Server) getServiceDiagnosis(w http.ResponseWriter, r *http.Request) {
	var audience diagnosis.Audience
	if token, byToken := apiTokenFrom(r.Context()); byToken {
		audience = diagnosis.Audience{WithoutLogs: !token.CanRead(verb.LogsRead)}
	}
	catalog, err := s.diagnosisCatalog(r.Context())
	if err != nil {
		s.apiInternalError(w, r, err)
		return
	}
	document, err := diagnosis.Service(r.Context(), s.serviceDiagnosisSources(catalog), audience, r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, document)
}

// serviceDiagnosisSources : ce que le dossier d'un service lit, chacun chez
// son composant.
func (s *Server) serviceDiagnosisSources(catalog lang.Catalog) diagnosis.ServiceSources {
	return diagnosis.ServiceSources{
		Services: s.reader, Machines: s.machines, Containers: s.reader, Orders: s.reader, Run: s.reader, Releases: s.reader,
		Captures: s.reader, Alerts: s.reader, Engines: s.reader, Gaps: s.directory, Now: s.now(), Catalog: catalog,
	}
}
