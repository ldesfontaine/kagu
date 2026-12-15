package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// tokenAccess dit ce qu'un jeton d'API peut faire d'une route : la lire (une
// lecture de niveau 0 du registre ouverte aux jetons, internal/gesture/verb), ou la déclencher
// par un verbe du registre ouvert aux jetons, tel que cette route le voit. Une
// route qui n'est ni l'un ni l'autre lui est fermée, quelle que soit sa
// portée : c'est la liste blanche, une route ajoutée plus tard l'est par
// défaut, et un geste de niveau 3 ou 4 l'est toujours (R-A4-2). Les secrets
// des réponses sont masqués pour un jeton (apiTokenFrom). /mcp, le transport
// des outils, est la seule route hors registre qu'un jeton ouvre (mcpAccess) :
// il n'y lit rien, chaque outil portera sa lecture ou son verbe (T11-20).
type tokenAccess struct {
	reading verb.Reading
	verb    verb.Verb
}

func (access tokenAccess) isRead() bool {
	return access.reading.ID != ""
}

func (access tokenAccess) isVerb() bool {
	return access.verb.ID != ""
}

func tokenAccessOf(method, pattern string) tokenAccess {
	var access tokenAccess
	if found, ok := verb.Default.ReadByRoute(method + " " + pattern); ok && found.Token {
		access.reading = found
	}
	if found, ok := verb.Default.ByRoute(method + " " + pattern); ok && found.Token {
		access.verb = found
	}
	return access
}

// Les routes de l'opérateur servies sans session, à qui atteint le port,
// tant qu'aucun compte n'existe (mode none) ou que personne n'est connecté
// (mode native) : le front, sa session et ses catalogues pour s'afficher dans
// la langue réglée, l'état de l'accès, la création du compte, la connexion
// et la déconnexion. Chacune refuse elle-même ce qui ne vaut pas dans le mode
// du moment. Tout le reste attend : un avertissement n'est pas un contrôle.
var beforeSignInRoutes = []string{
	"GET /api/session",
	"GET /api/i18n/{code}",
	"GET /api/auth",
	"POST /api/auth/setup",
	"POST /api/auth/login",
	"POST /api/auth/logout",
	anyMethod + " /",
}

// isBeforeSignInRoute dit si la route est servie sans session.
func isBeforeSignInRoute(method, pattern string) bool {
	return slices.Contains(beforeSignInRoutes, method+" "+pattern)
}

// grantsAuthority garde une écriture qui accorde une autorité durable (un
// jeton d'API, un jeton d'enrôlement) : si
// l'état d'authentification n'est plus celui qui a admis la requête, 409.
//
// L'activation révoque après avoir changé l'état : sans verrou, une écriture
// qui a vu l'ancien état pourrait se glisser entre les deux, par exemple en
// attendant le verrou de la base pendant que l'activation écrit, et survivre
// à la révocation. Sous authTransition, elle s'écrit soit avant l'activation,
// et la révocation l'emporte, soit après, et elle voit le nouvel état. Le
// corps est déjà lu (admitOperator) : un client lent ne tient pas le verrou.
func (s *Server) grantsAuthority(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.authTransition.RLock()
		defer s.authTransition.RUnlock()
		current, err := s.auth.State(r.Context())
		if err != nil {
			s.apiInternalError(w, r, err)
			return
		}
		authorizing, _ := authorizingStateFrom(r.Context())
		if !current.Same(authorizing) {
			s.apiRefuse(w, http.StatusConflict, codeAuthStateChanged)
			return
		}
		next(w, r)
	}
}

// verbHandler fait répondre un verbe à un jeton : au niveau 1, l'exécution et
// sa réponse reformulée ; au niveau 2, la demande déposée ; borné, l'un ou
// l'autre selon la requête.
func (s *Server) verbHandler(offered verb.Verb, next http.HandlerFunc) http.HandlerFunc {
	switch {
	case offered.AsksConfirmation():
		return s.askConfirmation(offered, next)
	case offered.Bounded && offered.ID == verb.AddServiceAddress:
		return s.boundedAddress(offered, next)
	case offered.Bounded && offered.ID == verb.RemoveServiceAddress:
		return s.boundedAddressRemoval(offered, next)
	case offered.Bounded && offered.ID == verb.InstallCatalog:
		return s.boundedInstall(offered, next)
	case offered.ID == verb.DeployService:
		return s.deployedByToken(offered, next)
	case offered.Bounded && offered.ID == verb.RevertService:
		return s.boundedRevert(offered, next)
	case offered.Bounded:
		return s.boundedVerb(offered, next)
	}
	return s.shapeVerbReply(offered.ID, next)
}

// Un geste de niveau 4 lit son niveau au registre (verb.Default) et passe par
// la redemande (requireFreshReauth), sous l'accès de l'opérateur : elle juge
// la session qu'il a admise. Toute écriture sous /api passe par la garde même-origine ; les lectures
// et les routes de l'agent, des pings et de la page publique n'en ont pas
// besoin. L'accès de l'opérateur enveloppe le tout, avant la garde. Un flux
// de l'opérateur a sa garde d'origine, jugée avant son accès : une page d'un
// autre site n'ouvre ni ne ferme aucune session. Ce qu'un
// navigateur appelle avec l'état de Kagu, /api, exige en plus un Host
// reconnu, jugé avant tout le reste, authentification comprise.
func (s *Server) mux() *http.ServeMux {
	mux := http.NewServeMux()
	for _, route := range s.routes() {
		handler := route.handler
		isAPI := strings.HasPrefix(route.pattern, "/api/")
		access := tokenAccessOf(route.method, route.pattern)
		isMCP := isMCPRoute(route.pattern)
		if isMCP {
			// Un Bearer s'y juge comme une lecture, par requireOperator.
			access = mcpAccess
		}
		if access.isVerb() {
			handler = s.verbHandler(access.verb, handler)
		}
		if access.isRead() && !isMCP {
			handler = s.tokenRead(access.reading, handler)
		}
		if gesture, found := verb.Default.ByRoute(route.method + " " + route.pattern); found && gesture.AsksReauth() {
			handler = s.requireFreshReauth(handler)
		}
		if isAPI && route.method != http.MethodGet {
			handler = s.requireSameOrigin(handler)
		}
		if isOperatorRoute(route.pattern) {
			acting := s.withOperatorActor(handler)
			handler = s.requireOperator(acting, isBeforeSignInRoute(route.method, route.pattern), access)
			if route.pattern == frontPattern {
				handler = s.openCompiledAssets(acting, handler)
			}
		}
		// /mcp n'ouvre qu'à un jeton (serveMCP), mais un navigateur peut
		// l'atteindre : même garde d'origine que les flux (aussi pour ses
		// écritures), même Host reconnu que l'API. L'identifiant de requête est
		// tiré avant l'admission, qui l'écrit dans l'acteur d'audit.
		if isMCP {
			handler = s.stampMCPRequest(handler)
		}
		if guardedByOrigin(route.method, route.pattern) {
			handler = s.requireStreamOrigin(handler)
		}
		if isAPI || isMCP {
			handler = s.requireKnownHost(handler)
		}
		handler = boundByKind(route.method, route.pattern, handler)
		// La garde du pair enveloppe tout le reste : rien d'une route de
		// l'opérateur ne s'exécute pour un pair qui contourne le mandataire.
		if isOperatorRoute(route.pattern) {
			handler = s.refuseUnproxiedPeer(handler)
		}
		pattern := route.pattern
		if route.method != anyMethod {
			pattern = route.method + " " + pattern
		}
		mux.HandleFunc(pattern, handler)
	}
	return mux
}

// isOperatorStreamRoute dit si la route est un flux de l'opérateur, gardé
// par son origine : le flux public de la page de statut et celui de l'agent
// n'ont pas de navigateur de l'opérateur derrière eux.
func isOperatorStreamRoute(method, pattern string) bool {
	return isStreamRoute(method, pattern) && isOperatorRoute(pattern)
}

// guardedByOrigin dit si la route reçoit la garde d'origine : un flux de
// l'opérateur, ou le point MCP, qu'un navigateur peut atteindre (R-A2). Une
// seule définition : mux la lit, le test de gel la fige.
func guardedByOrigin(method, pattern string) bool {
	return isOperatorStreamRoute(method, pattern) || isMCPRoute(pattern)
}
