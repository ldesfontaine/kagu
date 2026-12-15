package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// Le corps d'un jeton pour service.deploy (R-D8-1, R-D8-2) : des versions et
// des empreintes, par nom d'unité déjà déclarée. Rien d'autre : un champ de
// plus, au sommet ou dans une unité (image, command…), est refusé 422
// (R-D8-12). label est le nom de la version (R-D8-10), un affichage : ni
// l'idempotence, ni l'ordre, ni la portée ne le lisent.
type deployUnitsRequest struct {
	Units map[string]deployUnitRequest `json:"units"`
	Label string                       `json:"label"`
}

type deployUnitRequest struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// deployReplyJSON est la réponse d'un jeton à service.deploy : le contrat des
// verbes (verbReplyJSON, l'ordre en run_id), plus le rang de la version qu'il
// écrit (null avant qu'elle existe : la sauvegarde d'avant part d'abord) et
// son nom.
type deployReplyJSON struct {
	verbReplyJSON
	Release *int   `json:"release"`
	Label   string `json:"label"`
}

// hasExactVersionKeys tient la casse que encoding/json ignore : les clés sont
// exactement units, label, version et digest (« Units » est une autre clé,
// R-D8-12).
func hasExactVersionKeys(fields map[string]json.RawMessage) bool {
	for name, raw := range fields {
		if name == "label" {
			continue
		}
		if name != "units" {
			return false
		}
		var units map[string]json.RawMessage
		if json.Unmarshal(raw, &units) != nil {
			continue // la forme est jugée par le décodeur
		}
		for _, unit := range units {
			var unitFields map[string]json.RawMessage
			if json.Unmarshal(unit, &unitFields) != nil {
				continue
			}
			for key := range unitFields {
				if key != "version" && key != "digest" {
					return false
				}
			}
		}
	}
	return true
}

// deployedByToken fait répondre service.deploy à un jeton : 202 pour un ordre
// parti, 200 pour le run d'une version déjà écrite (R-D8-5). L'opérateur passe
// par le handler tel quel. Le corps se juge ici et non à la porte : la portée
// du jeton a parlé d'abord, un refus ne dit rien d'un service hors d'elle.
func (s *Server) deployedByToken(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, byToken := apiTokenFrom(r.Context()); !byToken {
			next(w, r)
			return
		}
		var request deployUnitsRequest
		if body := verbBodyOf(r); body.canonical != "" && (!hasExactVersionKeys(body.fields) || !body.decode(&request)) {
			s.failed(w, r, deploy.ErrBodyNotVersions, nil)
			return
		}
		serviceID := r.PathValue("id")
		before, err := s.deploy.Releases(r.Context(), serviceID)
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		run, err := s.deployBy(r.Context(), serviceID, request)
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		after, err := s.deploy.Releases(r.Context(), serviceID)
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		s.replyDeploy(w, offered, run, request.Label, before, after)
	}
}

// deployBy envoie le geste que le corps demande : la déclaration sans
// unités, sinon ces images, dont chacune porte son empreinte (R-D8-3).
func (s *Server) deployBy(ctx context.Context, serviceID string, request deployUnitsRequest) (action.Run, error) {
	if request.Units == nil {
		return s.deploy.DeployDeclared(ctx, serviceID, request.Label)
	}
	byName := make(map[string]deploy.Image, len(request.Units))
	for name, unit := range request.Units {
		if unit.Digest == "" {
			return action.Run{}, deploy.ErrDigestRequired
		}
		byName[name] = deploy.Image{Version: unit.Version, Digest: unit.Digest}
	}
	service, err := s.reader.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return action.Run{}, err
	}
	images, err := deploy.ImagesOfUnitNames(service, byName)
	if err != nil {
		return action.Run{}, err
	}
	// L'auteur de la version est le jeton, posé dans le contexte par la porte.
	return s.deploy.DeployImages(ctx, serviceID, images, request.Label, audit.ActorFrom(ctx))
}

// replyDeploy répond l'ordre. Une version déjà là avant l'appel est celle
// d'un rejeu : 200, le même run. Sans version trouvée (la sauvegarde d'avant
// part d'abord), l'ordre est neuf : 202, et son nom est celui qu'a donné
// l'appel. Une version trouvée dit le sien.
func (s *Server) replyDeploy(w http.ResponseWriter, offered verb.Verb, run action.Run, given string, before, after []deploy.Release) {
	reply := deployReplyJSON{
		verbReplyJSON: verbReplyJSON{Verb: offered.ID, RunID: &run.ID, State: string(deploy.ReleasePending), ReverseWith: offered.Reverse},
		Label:         strings.TrimSpace(given),
	}
	status := http.StatusAccepted
	if index := slices.IndexFunc(after, func(release deploy.Release) bool { return release.RunID == run.ID }); index >= 0 {
		written := after[index]
		reply.Release, reply.Label, reply.State = &written.Number, written.Label, string(written.State)
		if len(before) > 0 && written.Number <= before[0].Number {
			status = http.StatusOK
		}
	}
	s.writeAPI(w, status, reply)
}
