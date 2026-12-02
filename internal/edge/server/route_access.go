package server

import (
	"net/http"
	"slices"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// Les lectures qu'un jeton d'API ouvre : ce que mcp-maison sert à un agent
// IA. Toute autre route lui répond 403, sauf l'action d'un verbe du
// registre (internal/gesture/verb) que le jeton porte ; les secrets des réponses
// sont masqués pour lui (apiTokenFrom).
var apiTokenRoutes = []string{
	"GET /api/session", "GET /api/counts",
	"GET /api/machines", "GET /api/machines/{id}", "GET /api/machines/{id}/network", "GET /api/machines/{id}/resources",
	"GET /api/machines/{id}/proxmox", "GET /api/machines/tokens/{id}/progress",
	"GET /api/firewalls", "GET /api/firewalls/{id}", "GET /api/firewalls/{id}/rules",
	"GET /api/firewalls/{id}/interfaces", "GET /api/firewalls/{id}/leases", "GET /api/firewalls/{id}/flows",
	"GET /api/containers", "GET /api/containers/{id}", "GET /api/containers/{id}/logs",
	"GET /api/directory/services", "GET /api/directory/gaps", "GET /api/manifest/export",
	"GET /api/jobs", "GET /api/jobs/{id}",
	"GET /api/probes", "GET /api/probes/{id}",
	"GET /api/projects", "GET /api/environments/{id}",
	"GET /api/directory/projects", "GET /api/directory/projects/{id}", "GET /api/status/components", "GET /api/status/incidents",
	"GET /api/alerts", "GET /api/alerts/{id}", "GET /api/alerts/channels",
	"GET /api/audit", "GET /api/actions", "GET /api/agent-updates",
	"GET /api/backups/overview", "GET /api/backups/runs",
	"GET /api/token/verbs",
}

// isAPITokenRoute dit si un jeton d'API ouvre la route.
func isAPITokenRoute(method, pattern string) bool {
	return slices.Contains(apiTokenRoutes, method+" "+pattern)
}

// tokenAccess dit ce qu'un jeton d'API peut faire d'une route : la lire
// (liste fermée apiTokenRoutes), ou la déclencher par un verbe du registre
// ouvert aux jetons, tel que cette route le voit. Une route qui n'est ni l'un
// ni l'autre lui est fermée, quelle que soit sa portée : c'est la liste
// blanche, une route ajoutée plus tard l'est par défaut, et un geste de
// niveau 3 ou 4 l'est toujours (R-A4-2).
type tokenAccess struct {
	read bool
	verb verb.Verb
}

func (access tokenAccess) isVerb() bool {
	return access.verb.ID != ""
}

func tokenAccessOf(method, pattern string) tokenAccess {
	access := tokenAccess{read: isAPITokenRoute(method, pattern)}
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
