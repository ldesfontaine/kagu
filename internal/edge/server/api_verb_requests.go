package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// Ce que le serveur attend du composant des demandes de verbe à confirmation.
type VerbRequestService interface {
	Submit(ctx context.Context, submission verbrequest.Submission) (verbrequest.Request, error)
	ListPending(ctx context.Context) ([]verbrequest.Request, error)
	Confirm(ctx context.Context, id string, offered func(verb string) bool, holds func(verbrequest.Request) (bool, error)) (verbrequest.Request, error)
	Reject(ctx context.Context, id string) (verbrequest.Request, error)
	Resume(ctx context.Context, tokenID string) error
}

// Le plus long segment de chemin qu'une demande garde : un identifiant
// de Kagu est bien plus court.
const maxVerbParamRunes = 64

// --- La demande d'un jeton ---

// verbRequestReplyJSON est la réponse d'un verbe à confirmation à un jeton :
// rien n'a été exécuté, la demande attend l'opérateur jusqu'à ExpiresAt.
type verbRequestReplyJSON struct {
	Verb      string    `json:"verb"`
	RequestID string    `json:"request_id"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
}

// askConfirmation remplace l'exécution d'un verbe à confirmation quand un
// jeton l'appelle : la demande est déposée, le handler de l'opérateur n'est
// pas appelé. L'opérateur qui appelle la même route (le bouton de l'écran)
// passe, lui, par le handler tel quel.
func (s *Server) askConfirmation(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, byToken := apiTokenFrom(r.Context())
		if !byToken {
			next(w, r)
			return
		}
		body, params, ok := s.requestParts(w, r, offered)
		if !ok {
			return
		}
		name, found, err := s.objectName(r.Context(), offered.Target, objectOf(r, offered))
		if s.failed(w, r, err, nil) {
			return
		}
		if !found {
			s.apiNotFound(w)
			return
		}
		s.submitRequest(w, r, offered, token, verbrequest.Submission{ObjectName: name, Params: params, Body: body})
	}
}

// boundedAddress calcule à chaque requête d'un jeton le niveau de
// service.address.add (R-D5-16) : une adresse sous le domaine de base de la
// machine du service s'écrit et répond comme tout verbe de niveau 1 ; une
// autre dépose la demande, comme au niveau 2. Sur un service dont une adresse est
// protégée (ProtectedAddressOf), c'est toujours une demande, même sous le domaine
// de base. Le niveau se juge avant toute demande, sur l'hôte tel que le juge de
// l'écriture le met en forme ; un refus de ce juge a sa réponse, jamais une
// demande.
func (s *Server) boundedAddress(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	acts := s.shapeVerbReply(offered.ID, next)
	asks := s.askConfirmation(offered, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, byToken := apiTokenFrom(r.Context()); !byToken {
			next(w, r)
			return
		}
		var request addressRequest
		if !verbBodyOf(r).decode(&request) {
			s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
			return
		}
		judged, err := s.directory.CheckAddress(r.Context(), r.PathValue("id"), directory.AddressRequest{Host: request.Host, Path: request.Path})
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		under, err := s.directory.AddressUnderBaseDomain(r.Context(), r.PathValue("id"), judged.Host)
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		_, protected, err := s.directory.ProtectedAddressOf(r.Context(), r.PathValue("id"))
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		if under && !protected {
			acts(w, r)
			return
		}
		asks(w, r)
	}
}

// boundedAddressRemoval calcule le niveau de service.address.remove pour un
// jeton (R-D5-16, ARB-ETAPE-T07) : le retrait d'une adresse d'un service dont
// une adresse est protégée est une demande ;
// un autre retrait s'écrit au niveau 1. Une adresse inconnue du service passe
// au handler, qui répond 404 : aucune demande pour ce qui n'existe pas.
func (s *Server) boundedAddressRemoval(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	acts := s.shapeVerbReply(offered.ID, next)
	asks := s.askConfirmation(offered, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, byToken := apiTokenFrom(r.Context()); !byToken {
			next(w, r)
			return
		}
		_, err := s.directory.AddressOf(r.Context(), r.PathValue("id"), r.PathValue("address"))
		if errors.Is(err, directory.ErrNotFound) {
			acts(w, r)
			return
		}
		if s.failed(w, r, err, nil) {
			return
		}
		_, protected, err := s.directory.ProtectedAddressOf(r.Context(), r.PathValue("id"))
		if s.failed(w, r, err, directory.ErrNotFound) {
			return
		}
		if protected {
			asks(w, r)
			return
		}
		acts(w, r)
	}
}

// requestParts rend ce qu'une demande garde : le corps lu à l'admission
// (readVerbBody) et les segments du chemin. Un segment illisible est un objet
// inconnu, 404.
func (s *Server) requestParts(w http.ResponseWriter, r *http.Request, offered verb.Verb) (body string, params map[string]string, ok bool) {
	params = map[string]string{}
	for _, name := range offered.Params {
		value := r.PathValue(name)
		if printable(value, maxVerbParamRunes) != value {
			s.apiNotFound(w)
			return "", nil, false
		}
		params[name] = value
	}
	return verbBodyOf(r).canonical, params, true
}

// submitRequest dépose la demande du jeton et lui répond 202 : rien n'est
// exécuté. submission porte l'objet, les segments et le corps ; le verbe et
// le jeton sont posés ici.
func (s *Server) submitRequest(w http.ResponseWriter, r *http.Request, offered verb.Verb, token apitoken.Token, submission verbrequest.Submission) {
	submission.Verb, submission.TokenID, submission.TokenName, submission.OnBehalfOf = offered.ID, token.ID, token.Name, onBehalfOf(r)
	request, err := s.verbRequests.Submit(r.Context(), submission)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusAccepted, verbRequestReplyJSON{
		Verb: request.Verb, RequestID: request.ID, State: string(request.State), ExpiresAt: request.ExpiresAt.UTC(),
	})
}

// objectName rend le nom de l'objet qu'une demande vise, selon sa cible :
// une machine, un service, un environnement ou un projet, ceux que le registre permet à un
// verbe à confirmer (verb.ErrConfirmTarget). found est faux pour un objet
// inconnu.
func (s *Server) objectName(ctx context.Context, target verb.Target, id string) (name string, found bool, err error) {
	switch target {
	case verb.TargetService:
		service, err := s.reader.GetDeclaredService(ctx, id)
		if errors.Is(err, directory.ErrNotFound) {
			return "", false, nil
		}
		return service.Name, err == nil, err
	case verb.TargetProject:
		project, err := s.reader.GetProject(ctx, id)
		if errors.Is(err, directory.ErrProjectNotFound) {
			return "", false, nil
		}
		return project.Name, err == nil, err
	case verb.TargetEnvironment:
		projects, err := s.reader.ListProjects(ctx)
		if err != nil {
			return "", false, err
		}
		_, environment, err := directory.EnvironmentOf(projects, id)
		if errors.Is(err, directory.ErrEnvironmentNotFound) {
			return "", false, nil
		}
		return environment.Name, err == nil, err
	}
	names, err := s.reader.MachineNames(ctx)
	name, found = names[id]
	return name, found, err
}

// verbBody est le corps d'un verbe de jeton, lu une fois par requête
// (readVerbBody) : sa forme canonique, celle que le handler reçoit et que la
// demande garde, et ses champs, que les gardes lisent.
type verbBody struct {
	canonical string
	fields    map[string]json.RawMessage
}

type verbBodyKey struct{}

// bodyLimitOf : la borne du corps d'un verbe de jeton. La déclaration d'un
// service porte des fichiers de 64 Kio chacun (R-D4-3) : elle se lit avec la
// borne d'apply (maxManifestRequest), comme createDeclaredService et
// updateDeclaredService, que le rejeu d'une demande appelle. Les autres
// verbes gardent celle d'un formulaire.
func bodyLimitOf(offered verb.Verb) int64 {
	if offered.ID == verb.DeclareService {
		return maxManifestRequest
	}
	return maxAPIBody
}

// readVerbBody lit, une fois par requête, le corps que le jeton envoie :
// vide, ou un objet JSON dont chaque clé est exactement un champ que le verbe
// déclare (une autre casse est une autre clé : 400). Il est rendu sous une
// forme canonique (clés triées, une clé répétée y garde sa dernière valeur),
// la même pour deux demandes identiques. La requête rendue porte ce corps :
// la porte, la portée, la demande et le handler lisent ces octets-là, jamais
// ceux du client (S-1).
func (s *Server) readVerbBody(w http.ResponseWriter, r *http.Request, offered verb.Verb) (*http.Request, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimitOf(offered)))
	if err != nil {
		s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
		return r, false
	}
	var body verbBody
	if len(strings.TrimSpace(string(raw))) > 0 {
		if json.Unmarshal(raw, &body.fields) != nil || body.fields == nil {
			s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
			return r, false
		}
		for name := range body.fields {
			if !slices.Contains(offered.Body, name) {
				// Un jeton ne pose aucune valeur : le champ est refusé par son nom,
				// avant d'être un champ inconnu (encoding/json lit « Variables »
				// dans variables), et jamais gardé dans une demande.
				if verb.IsValueField(name) {
					s.refuseVariablesFromToken(w)
					return r, false
				}
				// Un verbe de versions seules juge ce champ lui-même : 422.
				if offered.VersionsOnly {
					continue
				}
				s.writeAPIError(w, http.StatusBadRequest, codeBadJSON)
				return r, false
			}
		}
		canonical, err := json.Marshal(body.fields)
		if err != nil {
			s.apiInternalError(w, r, err)
			return r, false
		}
		body.canonical = string(canonical)
	}
	read := r.WithContext(context.WithValue(r.Context(), verbBodyKey{}, body))
	read.Body, read.ContentLength = io.NopCloser(strings.NewReader(body.canonical)), int64(len(body.canonical))
	return read, true
}

// decode lit le corps comme un handler le lit (decodeJSON) ; faux pour un
// corps vide ou que le handler refuserait.
func (body verbBody) decode(into any) bool {
	return decodeJSON(strings.NewReader(body.canonical), into)
}

// verbBodyOf rend le corps que readVerbBody a lu ; vide sur une requête qu'il
// n'a pas lue.
func verbBodyOf(r *http.Request) verbBody {
	body, _ := r.Context().Value(verbBodyKey{}).(verbBody)
	return body
}

// --- Les demandes, vues par l'opérateur ---

type verbRequestObjectJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type verbRequestFieldJSON struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type verbRequestJSON struct {
	ID         string                `json:"id"`
	Verb       string                `json:"verb"`
	Object     verbRequestObjectJSON `json:"object"`
	TokenName  string                `json:"token_name"`
	OnBehalfOf string                `json:"on_behalf_of"`
	// Le verbe efface ce qu'il vise (registre) : la demande a sa couleur.
	Erases bool `json:"erases"`
	// Les champs que le jeton a envoyés, tels que la confirmation les
	// rejouera : l'opérateur voit ce qu'il confirme (keep_history).
	Body json.RawMessage `json:"body"`
	// Fields : les champs du corps que le registre déclare pour ce verbe,
	// chacun avec son libellé dans la langue de l'opérateur et sa valeur (R-A4-7).
	// Vide pour un verbe que le registre ne connaît plus : l'écran montre alors
	// le corps brut.
	Fields []verbRequestFieldJSON `json:"fields"`
	// Declaration : pour service.declare et service.revert, ce que la
	// confirmation changerait (declarationChanges) ; null sinon.
	Declaration *declarationJSON `json:"declaration"`
	// Adds : pour catalog.install, « Ce que ça ajoute » du modèle demandé sur
	// sa machine, calculé à l'instant de la lecture ; null sinon.
	Adds      *catalogAddsJSON `json:"adds"`
	CreatedAt time.Time        `json:"created_at"`
	ExpiresAt time.Time        `json:"expires_at"`
}

type verbRequestsResponse struct {
	Requests []verbRequestJSON `json:"requests"`
}

func verbRequestToJSON(request verbrequest.Request) verbRequestJSON {
	body := json.RawMessage(request.Body)
	if request.Body == "" {
		body = json.RawMessage("{}")
	}
	return verbRequestJSON{
		ID: request.ID, Verb: request.Verb, Object: verbRequestObjectJSON{ID: request.ObjectID(), Name: request.ObjectName},
		TokenName: request.TokenName, OnBehalfOf: request.OnBehalfOf, Body: body, Erases: erasesOf(request.Verb),
		CreatedAt: request.CreatedAt.UTC(), ExpiresAt: request.ExpiresAt.UTC(),
	}
}

// erasesOf dit si le verbe efface ce qu'il vise ; faux pour un verbe que le
// registre ne connaît plus.
func erasesOf(verbID string) bool {
	offered, known := verb.Default.Lookup(verbID)
	return known && offered.Erases
}

// requestFields rend les champs du corps d'une demande, dans l'ordre du
// registre, chacun avec son libellé ; une valeur qui n'est pas une chaîne
// reste en JSON. Rien pour un verbe que le registre ne connaît plus, ou un
// corps qui ne se lit pas.
func requestFields(catalog lang.Catalog, request verbrequest.Request) []verbRequestFieldJSON {
	fields := []verbRequestFieldJSON{}
	offered, known := verb.Default.Lookup(request.Verb)
	var sent map[string]json.RawMessage
	if !known || request.Body == "" || json.Unmarshal([]byte(request.Body), &sent) != nil {
		return fields
	}
	for _, field := range offered.BodyFields() {
		raw, present := sent[field.Name]
		if !present {
			continue
		}
		value := string(raw)
		var text string
		if json.Unmarshal(raw, &text) == nil {
			value = text
		}
		fields = append(fields, verbRequestFieldJSON{Name: field.Name, Label: catalog.Get(field.Label), Value: value})
	}
	return fields
}

// withAddressFacts complète la carte d'une demande d'adresse avec ce que le
// corps ne dit pas : l'hôte et le chemin d'une adresse à retirer, et
// l'adresse qui protège le service (R-D5-21) avec ce qui la protège, pour que
// la personne voie ce qu'elle confirme (ARB-ETAPE-T07). Une adresse ou un
// service qui n'existent plus ne complètent rien.
func (s *Server) withAddressFacts(ctx context.Context, catalog lang.Catalog, request verbrequest.Request, fields []verbRequestFieldJSON) ([]verbRequestFieldJSON, error) {
	if request.Verb != verb.AddServiceAddress && request.Verb != verb.RemoveServiceAddress {
		return fields, nil
	}
	serviceID := request.Params["id"]
	if request.Verb == verb.RemoveServiceAddress {
		address, err := s.directory.AddressOf(ctx, serviceID, request.Params["address"])
		if errors.Is(err, directory.ErrNotFound) {
			return fields, nil
		}
		if err != nil {
			return nil, err
		}
		fields = append(fields,
			verbRequestFieldJSON{Name: "host", Label: catalog.Get(verb.FieldLabelKey("host")), Value: address.Host},
			verbRequestFieldJSON{Name: "path", Label: catalog.Get(verb.FieldLabelKey("path")), Value: address.Path})
	}
	guard, protected, err := s.directory.ProtectedAddressOf(ctx, serviceID)
	if errors.Is(err, directory.ErrNotFound) || !protected {
		return fields, nil
	}
	if err != nil {
		return nil, err
	}
	by := catalog.Get("verb_request.protected_by_sso")
	if !guard.SSO {
		by = catalog.Format("verb_request.protected_by_password", guard.BasicUser)
	}
	return append(fields,
		verbRequestFieldJSON{Name: "protected_address", Label: catalog.Get("verb_field.protected_address"), Value: guard.Host + guard.Path},
		verbRequestFieldJSON{Name: "protected_by", Label: catalog.Get("verb_field.protected_by"), Value: by}), nil
}

// listVerbRequests rend ce qui attend l'opérateur. Route d'opérateur : un
// jeton la reçoit en 403, il n'a pas à lire les demandes des autres.
func (s *Server) listVerbRequests(w http.ResponseWriter, r *http.Request) {
	pending, err := s.verbRequests.ListPending(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	code, err := s.language(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	catalog := s.catalogs.For(code)
	requests := httpx.ConvertAll(pending, verbRequestToJSON)
	for index, request := range pending {
		requests[index].Fields = requestFields(catalog, request)
		requests[index].Fields, err = s.withAddressFacts(r.Context(), catalog, request, requests[index].Fields)
		if s.failed(w, r, err, nil) {
			return
		}
		requests[index].Declaration, err = s.declarationChanges(r.Context(), request)
		if s.failed(w, r, err, nil) {
			return
		}
		requests[index].Adds, err = s.installAdds(r.Context(), request)
		if s.failed(w, r, err, nil) {
			return
		}
	}
	s.writeAPI(w, http.StatusOK, verbRequestsResponse{Requests: requests})
}

// rejectVerbRequest refuse la demande : rien n'est exécuté.
func (s *Server) rejectVerbRequest(w http.ResponseWriter, r *http.Request) {
	_, err := s.verbRequests.Reject(r.Context(), r.PathValue("id"))
	s.finishAPIAction(w, r, err, verbrequest.ErrNotFound)
}

// resumeVerbRequests relance un jeton dont les demandes sont suspendues
// (« Relancer ») : il peut redéposer.
func (s *Server) resumeVerbRequests(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.verbRequests.Resume(r.Context(), r.PathValue("id")), verbrequest.ErrNotFound)
}

// confirmVerbRequest confirme la demande puis la rejoue sous le jeton qui l'a
// déposée (R-A4-16) : le jeton est relu, sa portée, son verbe et sa portée
// d'objet rejugés, et le handler du verbe reçoit le jeton dans son contexte,
// comme à l'aller, pour juger lui-même les champs réservés à la personne. La
// personne n'ajoute que son accord, son identité reste l'acteur de l'audit.
// Un jeton qui ne tient plus (échu, portée rétrécie, verbe retiré) clôt la
// demande « caduque » : rien n'est rejoué. Confirmée, la demande ne se rejoue
// plus ; si le geste échoue (409, 404…), l'opérateur reçoit cet échec et un
// nouvel appel du jeton dépose une nouvelle demande.
func (s *Server) confirmVerbRequest(w http.ResponseWriter, r *http.Request) {
	var replay *http.Request
	var handler http.HandlerFunc
	_, err := s.verbRequests.Confirm(r.Context(), r.PathValue("id"), func(id string) bool {
		offered, found := verb.Default.Lookup(id)
		return found && offered.Token
	}, func(request verbrequest.Request) (holding bool, err error) {
		replay, handler, holding, err = s.prepareReplay(r, request)
		return holding, err
	})
	if s.failed(w, r, err, verbrequest.ErrNotFound) {
		return
	}
	captured := &capturedReply{header: http.Header{}}
	handler(captured, replay)
	captured.replayTo(w)
}

// prepareReplay relit le jeton de la demande et en bâtit le rejeu : la requête
// d'opérateur du verbe, avec le jeton dans son contexte. holding dit si le jeton
// tient encore : vivant, et la garde de l'aller (portée, verbe, objet) le
// laisse passer. Le débit n'est pas rejugé : c'est la personne qui confirme.
func (s *Server) prepareReplay(r *http.Request, request verbrequest.Request) (replay *http.Request, handler http.HandlerFunc, holding bool, err error) {
	offered, found := verb.Default.ByParams(request.Verb, slices.Collect(maps.Keys(request.Params)))
	if !found {
		return nil, nil, false, fmt.Errorf("verb request %s: verb %q has no route with these params", request.ID, request.Verb)
	}
	method, pattern, _ := strings.Cut(offered.Route, " ")
	handler, routed := s.handlerOf(method, pattern)
	if !routed {
		return nil, nil, false, fmt.Errorf("verb request %s: verb %q has no operator route", request.ID, request.Verb)
	}
	token, found, err := s.tokenOf(r.Context(), request.TokenID)
	if err != nil || !found {
		return nil, nil, false, err
	}
	replay, err = verbReplayOf(r.Context(), request, token, method, pattern)
	if err != nil {
		return nil, nil, false, err
	}
	refused := &capturedReply{header: http.Header{}}
	replay, holding = s.admitVerbRights(refused, replay, token, offered)
	if !holding && refused.status == http.StatusForbidden && strings.Contains(refused.body.String(), codeVariablesFromToken) {
		// Le corps garde une valeur qu'un jeton ne pose pas : la confirmation
		// rend ce refus, comme le rend un geste qui échoue ; rien ne part.
		return replay, func(w http.ResponseWriter, _ *http.Request) { refused.replayTo(w) }, true, nil
	}
	return replay, handler, holding, nil
}

// tokenOf relit un jeton vivant par son identifiant ; found faux s'il est
// révoqué ou échu.
func (s *Server) tokenOf(ctx context.Context, id string) (token apitoken.Token, found bool, err error) {
	tokens, err := s.apiTokens.List(ctx)
	if err != nil {
		return apitoken.Token{}, false, err
	}
	index := slices.IndexFunc(tokens, func(candidate apitoken.Token) bool { return candidate.ID == id })
	if index < 0 {
		return apitoken.Token{}, false, nil
	}
	return tokens[index], true, nil
}

// verbReplayOf bâtit la requête que la confirmation rejoue : les paramètres et
// le corps gardés, le jeton de la demande dans le contexte, l'acteur de la
// personne qui confirme avec la demande et pour qui le jeton appelait.
func verbReplayOf(ctx context.Context, request verbrequest.Request, token apitoken.Token, method, pattern string) (*http.Request, error) {
	path := pattern
	for name, value := range request.Params {
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(value))
	}
	actor := audit.ActorFrom(ctx)
	actor.OnBehalfOf = request.OnBehalfOf
	ctx = audit.WithVerbRequest(audit.WithActor(context.WithValue(ctx, apiTokenKey{}, token), actor), request.ID)
	replay, err := http.NewRequestWithContext(ctx, method, path, strings.NewReader(request.Body))
	if err != nil {
		return nil, err
	}
	replay.Header.Set("Content-Type", "application/json")
	for name, value := range request.Params {
		replay.SetPathValue(name, value)
	}
	return replay, nil
}

// handlerOf rend le handler d'une route du serveur, tel que la table des
// routes le donne : sans l'accès ni la garde du mux, déjà passés par la
// requête de confirmation.
func (s *Server) handlerOf(method, pattern string) (http.HandlerFunc, bool) {
	for _, candidate := range s.routes() {
		if candidate.method == method && candidate.pattern == pattern {
			return candidate.handler, true
		}
	}
	return nil, false
}
