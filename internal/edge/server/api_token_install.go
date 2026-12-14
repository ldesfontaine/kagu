package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
)

// boundedInstall calcule à chaque requête d'un jeton le niveau de
// catalog.install (R-D6-11) : c'est toujours une demande, jamais le niveau 1.
// Faire exécuter des images nouvelles se confirme par une personne, en lisant
// « Ce que ça ajoute ». La demande est jugée comme l'écriture la jugera
// (installPlanOf) : un refus ne se confirme pas, et aucune demande n'encombre
// l'écran pour ce que la confirmation refuserait. Elle fige l'empreinte du
// modèle vu : un modèle qui change avant la confirmation ne s'installe pas
// (D6 §6). La personne passe par le handler tel quel.
func (s *Server) boundedInstall(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, byToken := apiTokenFrom(r.Context())
		if !byToken {
			next(w, r)
			return
		}
		var request catalogInstallRequest
		if !verbBodyOf(r).decode(&request) {
			s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
			return
		}
		plan, err := s.installPlanOf(r.Context(), request, true)
		if errors.Is(err, catalog.ErrNotFound) {
			s.apiRefuse(w, http.StatusNotFound, codeModelNotFound)
			return
		}
		// Un jeton nomme un projet qui existe : il n'en crée aucun (R-D6-11).
		if errors.Is(err, directory.ErrProjectNotFound) {
			s.apiNotFound(w)
			return
		}
		if s.failed(w, r, err, machine.ErrNotFound) {
			return
		}
		body, params, ok := s.requestParts(w, r, offered)
		if !ok {
			return
		}
		frozen, err := withModelDigest(body, plan.model.Digest)
		if s.failed(w, r, err, nil) {
			return
		}
		s.submitRequest(w, r, offered, token, verbrequest.Submission{ObjectName: plan.model.Name, Params: params, Body: frozen})
	}
}

// withModelDigest écrit l'empreinte vue dans le corps de la demande.
func withModelDigest(body, digest string) (string, error) {
	fields := map[string]json.RawMessage{}
	if body != "" {
		if err := json.Unmarshal([]byte(body), &fields); err != nil {
			return "", err
		}
	}
	encoded, err := json.Marshal(digest)
	if err != nil {
		return "", err
	}
	fields["model_digest"] = encoded
	frozen, err := json.Marshal(fields)
	return string(frozen), err
}

// installEntersTheBase dit si l'installation range quelque chose dans le
// socle : le modèle du proxy, un modèle d'infra, un projet qui porte le nom du
// socle ou un de ses environnements. Lu comme le handler le lira ; un corps
// qu'il refusera n'y fait rien entrer.
func (s *Server) installEntersTheBase(r *http.Request, projects []directory.Project) (bool, error) {
	var request catalogInstallRequest
	if !verbBodyOf(r).decode(&request) {
		return false, nil
	}
	if request.Model == proxymodel.Name || directory.NamesTheBase(request.Project) || directory.EnvironmentOfTheBase(projects, request.EnvironmentID) {
		return true, nil
	}
	model, err := s.reader.GetCatalogModel(r.Context(), request.Model)
	if errors.Is(err, catalog.ErrNotFound) {
		return false, nil
	}
	return err == nil && model.IsInfra(), err
}

// installAdds rend « Ce que ça ajoute » d'une demande catalog.install : le
// modèle demandé sur la machine demandée, tel que le plan d'apply le dirait
// maintenant. nil pour une demande d'un autre verbe, d'un modèle ou d'une
// machine qui n'existent plus : l'écran montre alors le corps brut, et la
// confirmation refusera.
func (s *Server) installAdds(ctx context.Context, request verbrequest.Request) (*catalogAddsJSON, error) {
	if request.Verb != verb.InstallCatalog {
		return nil, nil
	}
	var asked catalogInstallRequest
	if !decodeJSON(strings.NewReader(request.Body), &asked) {
		return nil, nil
	}
	model, err := s.reader.GetCatalogModel(ctx, asked.Model)
	if errors.Is(err, catalog.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	machineID := asked.MachineID
	if machineID == "" {
		machineID = machine.LocalID
	}
	adds, err := s.catalogAddsOf(ctx, model, machineID)
	if errors.Is(err, machine.ErrNotFound) {
		return nil, nil
	}
	return &adds, err
}
