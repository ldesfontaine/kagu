package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// boundedRevert calcule à chaque requête d'un jeton le niveau de
// service.revert (R-D2-13, R-GESTE-5) : un retour qui ne change que des
// versions et des empreintes d'images, contre la version active
// (deploy.RevertAsksPerson), part et répond comme tout verbe de niveau 1 ; un
// autre, ou tout retour quand une décision attend (R-A4-12), dépose la
// demande, comme au niveau 2. Rien du jeton ne lève la
// borne. Le retour se juge d'abord comme le geste le jugera : un corps
// illisible, un rang inconnu ou une version qu'on ne peut reprendre a sa
// réponse, jamais une demande. L'opérateur passe par le handler tel quel.
func (s *Server) boundedRevert(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	acts := s.shapeVerbReply(offered.ID, next)
	asks := s.askConfirmation(offered, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, byToken := apiTokenFrom(r.Context()); !byToken {
			next(w, r)
			return
		}
		var request revertRequest
		if !verbBodyOf(r).decode(&request) {
			s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
			return
		}
		asked, err := s.deploy.RevertAsksPerson(r.Context(), r.PathValue("id"), request.Number)
		if errors.Is(err, deploy.ErrReleaseNotFound) {
			s.apiNotFound(w)
			return
		}
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		if asked {
			asks(w, r)
			return
		}
		acts(w, r)
	}
}

// revertChanges classe ce qu'un retour demandé changerait, contre la
// version active à l'instant de la lecture (deploy.RevertChangesOf), fichiers
// compris avec leurs deux contenus, comme une déclaration (R-D4-8). nil pour
// un corps illisible, un service ou une version qui n'est plus là, ou un
// retour que la confirmation refuserait : l'écran montre alors le corps
// brut, et la confirmation dira le refus.
func (s *Server) revertChanges(ctx context.Context, request verbrequest.Request) (*declarationJSON, error) {
	var revert revertRequest
	if !(verbBody{canonical: request.Body}).decode(&revert) {
		return nil, nil
	}
	safe, redefines, err := s.deploy.RevertChangesOf(ctx, request.ObjectID(), revert.Number)
	if revertGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := s.deploy.RevertFileChangesOf(ctx, request.ObjectID(), revert.Number)
	if revertGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	changes := changesJSON(safe, redefines)
	changes.Files = declarationFilesJSON(files)
	return changes, nil
}

// revertGone : le retour demandé n'a plus de différence à montrer (refusé,
// version ou service qui n'est plus là).
func revertGone(err error) bool {
	_, refused := refusal.KeyOf(err)
	return refused || errors.Is(err, deploy.ErrReleaseNotFound) || errors.Is(err, directory.ErrNotFound)
}
