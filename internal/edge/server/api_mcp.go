package server

import (
	"context"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/edge/server/mcp"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// Le point MCP du serveur (T11-19) : /mcp, le transport Streamable HTTP, sans
// aucune route d'OAuth (ni /register, /authorize, /token, ni /.well-known) :
// le seul accès est un jeton de la page « Agents IA », en Authorization:
// Bearer. Aucun cookie de session n'y ouvre rien : un onglet piégé ne parlerait
// pas MCP au nom de l'opérateur. Tout le reste de /mcp/ est un 404.
const (
	mcpPattern        = "/mcp"
	mcpUnknownPattern = "/mcp/"
	// Un id de requête tiré par le serveur : 64 bits suffisent à les distinguer
	// dans l'audit.
	mcpRequestIDBytes = 8
)

// mcpAccess est ce que /mcp demande à admitAPIToken : une lecture, jugée comme
// toutes (jeton vivant, débit de lecture du jeton). Elle n'est pas au registre :
// elle n'ouvre aucune donnée, les outils porteront chacun la leur (T11-20).
var mcpAccess = tokenAccess{reading: verb.Reading{ID: "mcp.session"}}

func isMCPRoute(pattern string) bool {
	return pattern == mcpPattern || pattern == mcpUnknownPattern
}

// stampMCPRequest tire l'X-MCP-Request-Id de l'appel, jamais celui du client,
// avant l'admission : tokenAuditContext le lit pour l'audit. Aucun « pour qui »
// non plus : l'acteur d'audit est le jeton seul.
func (s *Server) stampMCPRequest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		requestID, err := ident.NewSized(mcpRequestIDBytes)
		if err != nil {
			s.apiInternalError(w, r, err)
			return
		}
		r.Header.Del(onBehalfOfHeader)
		r.Header.Set(mcpRequestIDHeader, requestID)
		w.Header().Set(mcpRequestIDHeader, requestID)
		next(w, r)
	}
}

// serveMCP rend la main au transport d'un jeton déjà admis : requireOperator
// l'a jugé par admitAPIToken, comme toute route de l'API. Une requête qui
// arrive sans jeton, parce qu'une session ou le mandataire l'a admise, n'ouvre
// rien : 401.
func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	token, byToken := apiTokenFrom(r.Context())
	bearer, _ := bearerOf(r)
	if !byToken {
		w.Header().Set("WWW-Authenticate", "Bearer")
		s.writeAPIError(w, http.StatusUnauthorized, codeAPITokenInvalid)
		return
	}
	s.mcp.Serve(w, r, mcp.Caller{
		TokenID: token.ID,
		Valid: func(ctx context.Context) bool {
			_, err := s.apiTokens.Verify(ctx, bearer)
			return err == nil
		},
	})
}

func (s *Server) unknownMCPRoute(w http.ResponseWriter, _ *http.Request) {
	s.apiNotFound(w)
}
