package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/mcp"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/ratelimit"
)

const (
	initializeBody  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	pingBody        = `{"jsonrpc":"2.0","id":2,"method":"ping"}`
	toolsListBody   = `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`
	toolsCallBody   = `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"machine_list"}}`
	initializedBody = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
)

// callMCP joue une requête sur /mcp ; headers par paires nom, valeur.
func callMCP(handler http.Handler, method, bearer, body string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// openMCP ouvre une session et rend son identifiant.
func openMCP(t *testing.T, handler http.Handler, bearer string) string {
	t.Helper()
	got := callMCP(handler, http.MethodPost, bearer, initializeBody)
	session := got.Header().Get("Mcp-Session-Id")
	if got.Code != http.StatusOK || session == "" {
		t.Fatalf("initialize: %d %q, session %q", got.Code, got.Body.String(), session)
	}
	return session
}

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result map[string]any  `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeRPC(t *testing.T, got *httptest.ResponseRecorder) rpcReply {
	t.Helper()
	var reply rpcReply
	if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil {
		t.Fatalf("reply %q: %v", got.Body.String(), err)
	}
	return reply
}

// R-G2-8 : /mcp ne s'ouvre qu'à un jeton de la page « Agents IA », en
// Authorization: Bearer. Ni session de navigateur, ni négociation OAuth, ni
// inscription de client.
func TestR_G2_8_MCPAcceptsOnlyAPageToken(t *testing.T) {
	server := newTestServer(t)
	ctx := context.Background()

	t.Run("without a token the answer is 401 and nothing opens", func(t *testing.T) {
		got := callMCP(server, http.MethodPost, "", initializeBody, anonymousHeader, "1")
		if got.Code != http.StatusUnauthorized || got.Header().Get("Mcp-Session-Id") != "" {
			t.Fatalf("%d, session %q", got.Code, got.Header().Get("Mcp-Session-Id"))
		}
	})

	t.Run("the cookie of the operator session opens nothing", func(t *testing.T) {
		// Le banc pose la session du compte de test sur une requête sans Authorization.
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			got := callMCP(server, method, "", initializeBody, "Accept", "text/event-stream")
			if got.Code != http.StatusUnauthorized || got.Header().Get("Mcp-Session-Id") != "" {
				t.Errorf("%s with the operator session: %d", method, got.Code)
			}
		}
	})

	t.Run("an unknown token is refused", func(t *testing.T) {
		got := callMCP(server, http.MethodPost, "kgk_"+strings.Repeat("1", 40), initializeBody)
		if got.Code != http.StatusUnauthorized {
			t.Fatalf("%d", got.Code)
		}
	})

	t.Run("a revoked token is refused, session included", func(t *testing.T) {
		bearer, token, err := server.apiTokens.Create(ctx, apitoken.Request{Client: "test", Name: "révoqué"})
		if err != nil {
			t.Fatal(err)
		}
		session := openMCP(t, server, bearer)
		if err := server.apiTokens.Revoke(ctx, token.ID); err != nil {
			t.Fatal(err)
		}
		if got := callMCP(server, http.MethodPost, bearer, initializeBody); got.Code != http.StatusUnauthorized {
			t.Errorf("initialize after revocation: %d", got.Code)
		}
		if got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", session); got.Code != http.StatusUnauthorized {
			t.Errorf("ping on the open session after revocation: %d", got.Code)
		}
	})

	t.Run("an expired token is refused", func(t *testing.T) {
		thirty := 30
		bearer, _, err := server.apiTokens.Create(ctx, apitoken.Request{Client: "test", Name: "court", Days: &thirty})
		if err != nil {
			t.Fatal(err)
		}
		openMCP(t, server, bearer)
		server.apiTokens.SetClock(func() time.Time { return testNow.Add(31 * 24 * time.Hour) })
		defer server.apiTokens.SetClock(func() time.Time { return testNow })
		if got := callMCP(server, http.MethodPost, bearer, initializeBody); got.Code != http.StatusUnauthorized {
			t.Fatalf("%d", got.Code)
		}
	})

	t.Run("a valid token opens a session, and the server draws the request id", func(t *testing.T) {
		bearer := server.issueAPIToken(t, "valide")
		got := callMCP(server, http.MethodPost, bearer, initializeBody, "X-MCP-Request-Id", "forgé", "X-MCP-Maison-User", "alice")
		if got.Code != http.StatusOK || got.Header().Get("Mcp-Session-Id") == "" {
			t.Fatalf("%d %s", got.Code, got.Body.String())
		}
		if id := got.Header().Get("X-MCP-Request-Id"); len(id) != 16 || id == "forgé" {
			t.Errorf("request id = %q, want 16 hex drawn by the server", id)
		}
		result := decodeRPC(t, got).Result
		if result["protocolVersion"] != "2025-06-18" {
			t.Errorf("result = %v", result)
		}
	})

	t.Run("no OAuth route exists", func(t *testing.T) {
		bearer := server.issueAPIToken(t, "oauth")
		for _, target := range []struct{ method, path string }{
			{http.MethodGet, "/mcp/.well-known/oauth-authorization-server"},
			{http.MethodGet, "/mcp/.well-known/oauth-protected-resource"},
			{http.MethodPost, "/mcp/register"},
			{http.MethodGet, "/mcp/authorize"},
			{http.MethodPost, "/mcp/token"},
		} {
			for _, token := range []string{"", bearer} {
				request := httptest.NewRequest(target.method, target.path, nil)
				if token != "" {
					request.Header.Set("Authorization", "Bearer "+token)
				}
				recorder := httptest.NewRecorder()
				server.ServeHTTP(recorder, request)
				if recorder.Code != http.StatusNotFound {
					t.Errorf("%s %s (token %v): %d, want 404", target.method, target.path, token != "", recorder.Code)
				}
			}
		}
		for _, route := range server.routes() {
			for _, forbidden := range []string{"register", "authorize", "token", "oauth"} {
				if strings.HasPrefix(route.pattern, "/mcp") && strings.Contains(route.pattern, forbidden) {
					t.Errorf("route %s %s names %q", route.method, route.pattern, forbidden)
				}
			}
			if strings.HasPrefix(route.pattern, "/.well-known") {
				t.Errorf("route %s %s", route.method, route.pattern)
			}
		}
	})

	t.Run("a page of another origin is refused even with a valid token", func(t *testing.T) {
		bearer := server.issueAPIToken(t, "origine")
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			for _, headers := range [][]string{
				{"Origin", "https://evil.example"},
				{"Sec-Fetch-Site", "cross-site"},
			} {
				body := ""
				if method == http.MethodPost {
					body = initializeBody
				}
				got := callMCP(server, method, bearer, body, append(headers, "Accept", "text/event-stream")...)
				if got.Code != http.StatusForbidden || got.Header().Get("Mcp-Session-Id") != "" {
					t.Errorf("%s with %s: %d, session %q", method, headers[0], got.Code, got.Header().Get("Mcp-Session-Id"))
				}
			}
		}
	})

	t.Run("no account yet: a token opens nothing", func(t *testing.T) {
		first := newFirstSetupServer(t)
		bearer := first.issueAPIToken(t, "trop tôt")
		if got := callMCP(first, http.MethodPost, bearer, initializeBody); got.Code != http.StatusUnauthorized {
			t.Fatalf("%d", got.Code)
		}
	})
}

// Le client de test joue le protocole de bout en bout : initialize, la
// notification, ping, la liste vide d'outils, un outil inconnu, un
// DELETE.
func TestMCP_ClientPlaysTheProtocolEndToEnd(t *testing.T) {
	server := newTestServer(t)
	bearer := server.issueAPIToken(t, "client")
	session := openMCP(t, server, bearer)
	with := []string{"Mcp-Session-Id", session}

	if got := callMCP(server, http.MethodPost, bearer, initializedBody, with...); got.Code != http.StatusAccepted || got.Body.Len() != 0 {
		t.Errorf("notification: %d %q", got.Code, got.Body.String())
	}
	if got := decodeRPC(t, callMCP(server, http.MethodPost, bearer, pingBody, with...)); got.Result == nil || got.Error != nil {
		t.Errorf("ping: %+v", got)
	}
	list := decodeRPC(t, callMCP(server, http.MethodPost, bearer, toolsListBody, with...))
	if tools, ok := list.Result["tools"].([]any); !ok || len(tools) != 0 {
		t.Errorf("tools/list = %v, want an empty list", list.Result)
	}
	if got := decodeRPC(t, callMCP(server, http.MethodPost, bearer, toolsCallBody, with...)); got.Error == nil || got.Error.Code != -32602 {
		t.Errorf("tools/call = %+v", got)
	}
	if got := decodeRPC(t, callMCP(server, http.MethodPost, bearer, `{"jsonrpc":"2.0","id":5,"method":"resources/list"}`, with...)); got.Error == nil || got.Error.Code != -32601 {
		t.Errorf("unknown method = %+v", got)
	}

	t.Run("a message that is not JSON-RPC is refused", func(t *testing.T) {
		for _, body := range []string{`nope`, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, `{"id":1,"method":"ping"}`} {
			if got := callMCP(server, http.MethodPost, bearer, body, with...); got.Code != http.StatusBadRequest {
				t.Errorf("%q: %d", body, got.Code)
			}
		}
		if got := callMCP(server, http.MethodPost, bearer, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, append(with, "Content-Type", "text/plain")...); got.Code != http.StatusUnsupportedMediaType {
			t.Errorf("text/plain: %d", got.Code)
		}
	})

	t.Run("a call without its session is refused", func(t *testing.T) {
		if got := callMCP(server, http.MethodPost, bearer, pingBody); got.Code != http.StatusBadRequest {
			t.Errorf("no session id: %d", got.Code)
		}
		if got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", "inconnue"); got.Code != http.StatusNotFound {
			t.Errorf("unknown session id: %d", got.Code)
		}
		if got := callMCP(server, http.MethodPost, bearer, pingBody, append(with, "Mcp-Protocol-Version", "1999-01-01")...); got.Code != http.StatusBadRequest {
			t.Errorf("unsupported protocol version: %d", got.Code)
		}
	})

	t.Run("another method is refused", func(t *testing.T) {
		if got := callMCP(server, http.MethodPut, bearer, ""); got.Code != http.StatusMethodNotAllowed {
			t.Errorf("PUT: %d", got.Code)
		}
	})

	if got := callMCP(server, http.MethodDelete, bearer, "", with...); got.Code != http.StatusOK {
		t.Fatalf("delete: %d", got.Code)
	}
	if got := callMCP(server, http.MethodPost, bearer, pingBody, with...); got.Code != http.StatusNotFound {
		t.Errorf("ping after delete: %d, want 404", got.Code)
	}
}

// Le flux GET envoie un ping régulier, refuse un second flux sur la même
// session, et se ferme quand le jeton est révoqué.
func TestMCP_StreamPingsAndClosesWithItsToken(t *testing.T) {
	server := newTestServer(t)
	server.mcp = mcp.New(mcp.Options{PingEvery: 20 * time.Millisecond})
	bearer, token, err := server.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "flux"})
	if err != nil {
		t.Fatal(err)
	}
	live := httptest.NewServer(server.mux())
	defer live.Close()
	session := openMCP(t, server.mux(), bearer)

	open := func() *http.Response {
		request, _ := http.NewRequest(http.MethodGet, live.URL+"/mcp", nil)
		request.Header.Set("Authorization", "Bearer "+bearer)
		request.Header.Set("Accept", "text/event-stream")
		request.Header.Set("Mcp-Session-Id", session)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	first := open()
	defer first.Body.Close()
	if first.StatusCode != http.StatusOK || !strings.HasPrefix(first.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %q", first.StatusCode, first.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(first.Body)
	for want := range []string{": open", ": ping"} {
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, []string{": open", ": ping"}[want]) {
			t.Fatalf("line %d = %q, %v", want, line, err)
		}
		_, _ = reader.ReadString('\n')
	}
	second := open()
	second.Body.Close()
	if second.StatusCode != http.StatusConflict {
		t.Errorf("second stream: %d, want 409", second.StatusCode)
	}

	if err := server.apiTokens.Revoke(context.Background(), token.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, reader)
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived its revoked token")
	}
}

// R-GESTE-9 : un jeton, un client. Deux sessions du même jeton partagent sa
// portée et son débit ; la session d'un jeton n'est pas celle d'un autre.
func TestR_GESTE_9_OneTokenOneClientOnMCP(t *testing.T) {
	server := newTestServer(t)
	server.readLimit = ratelimit.New(1e-6, 4, time.Hour)
	bearer := server.issueAPIToken(t, "un client")
	other := server.issueAPIToken(t, "autre client")

	first := openMCP(t, server, bearer)
	second := openMCP(t, server, bearer)
	if first == second {
		t.Fatal("two sessions share one id")
	}
	// Quatre appels d'un seau de quatre : deux initialize, puis un de chaque session.
	if got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", first); got.Code != http.StatusOK {
		t.Fatalf("first session: %d", got.Code)
	}
	if got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", second); got.Code != http.StatusOK {
		t.Fatalf("second session: %d", got.Code)
	}
	for _, session := range []string{first, second} {
		got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", session)
		if got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
			t.Errorf("session %s past the token's rate: %d", session[:6], got.Code)
		}
	}

	server.readLimit = ratelimit.New(1e6, 1e6, time.Hour)
	if got := callMCP(server, http.MethodPost, other, pingBody, "Mcp-Session-Id", first); got.Code != http.StatusNotFound {
		t.Errorf("another token on this session: %d, want 404", got.Code)
	}
	if got := callMCP(server, http.MethodDelete, other, "", "Mcp-Session-Id", first); got.Code != http.StatusNotFound {
		t.Errorf("another token closing this session: %d, want 404", got.Code)
	}
	if got := callMCP(server, http.MethodPost, bearer, pingBody, "Mcp-Session-Id", first); got.Code != http.StatusOK {
		t.Errorf("owner after the other token's attempts: %d", got.Code)
	}

	t.Run("a token holds eight sessions, the ninth is refused", func(t *testing.T) {
		busy := server.issueAPIToken(t, "bavard")
		for range 8 {
			openMCP(t, server, busy)
		}
		if got := callMCP(server, http.MethodPost, busy, initializeBody); got.Code != http.StatusTooManyRequests {
			t.Fatalf("ninth session: %d", got.Code)
		}
	})
}

// R-A2-18 : une session MCP est une connexion comme une autre : la 1 025e est
// fermée à l'acceptation, flux de session compris.
func TestR_A2_18_MCPSessionsCountInTheSameLimits(t *testing.T) {
	server := newTestServer(t)
	server.mcp = mcp.New(mcp.Options{PingEvery: time.Hour})
	bearer := server.issueAPIToken(t, "connexions")
	address := listenLimitedForTest(t, ConnectionLimits{Total: 1024, PerSource: 2000}, server.mux())

	// Une session MCP : initialize puis son flux, chacun sur sa connexion
	// gardée : deux transports, sinon le flux reprendrait celle de l'initialize.
	request := func(client *http.Client, method, body string, headers ...string) *http.Response {
		request, _ := http.NewRequest(method, "http://"+address+"/mcp", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+bearer)
		request.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			request.Header.Set(headers[i], headers[i+1])
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	clients := [2]*http.Client{{Transport: &http.Transport{}}, {Transport: &http.Transport{}}}
	for _, client := range clients {
		defer client.Transport.(*http.Transport).CloseIdleConnections()
	}
	opened := request(clients[0], http.MethodPost, initializeBody)
	session := opened.Header.Get("Mcp-Session-Id")
	_, _ = io.Copy(io.Discard, opened.Body)
	opened.Body.Close()
	stream := request(clients[1], http.MethodGet, "", "Accept", "text/event-stream", "Mcp-Session-Id", session)
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", stream.StatusCode)
	}
	t.Cleanup(func() { stream.Body.Close() })

	// Le flux tient une connexion, la connexion gardée de l'initialize une autre :
	// 1022 de plus font les 1024.
	var held []net.Conn
	for range 1022 {
		held = append(held, dialFrom(t, "127.0.0.1", address))
	}
	if !isRefused(t, dialFrom(t, "127.0.0.1", address)) {
		t.Fatal("the 1025th connection was served")
	}
	for i, conn := range held {
		if isRefusedWithin(t, conn, time.Millisecond) {
			t.Fatalf("held connection %d was closed", i)
		}
	}
}

// R-A4-20 : une session MCP ne fait jamais sortir le serveur : le compteur
// de sortie reste à zéro de l'ouverture à la fermeture.
func TestR_A4_20_MCPNeverReachesEgress(t *testing.T) {
	var dials atomic.Int64
	count := func(string) { dials.Add(1) }
	egress.Observer.Store(&count)
	t.Cleanup(func() { egress.Observer.Store(nil) })

	server := newTestServer(t)
	server.mcp = mcp.New(mcp.Options{PingEvery: 10 * time.Millisecond})
	bearer := server.issueAPIToken(t, "sortie")
	live := httptest.NewServer(server.mux())
	defer live.Close()

	session := openMCP(t, server.mux(), bearer)
	with := []string{"Mcp-Session-Id", session}
	for _, body := range []string{initializedBody, pingBody, toolsListBody, toolsCallBody} {
		callMCP(server, http.MethodPost, bearer, body, with...)
	}
	request, _ := http.NewRequest(http.MethodGet, live.URL+"/mcp", nil)
	request.Header.Set("Authorization", "Bearer "+bearer)
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Mcp-Session-Id", session)
	stream, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stream.Body)
	for range 3 {
		if _, err := reader.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	stream.Body.Close()
	callMCP(server, http.MethodDelete, bearer, "", with...)
	if got := dials.Load(); got != 0 {
		t.Fatalf("the server dialed out %d times during an MCP session", got)
	}
}
