package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/edge/server/sse"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

const (
	sessionHeader         = "Mcp-Session-Id"
	protocolVersionHeader = "Mcp-Protocol-Version"
	// Un message de client tient en quelques Kio ; au-delà, c'est autre chose.
	maxMessageBytes = 256 << 10
	// Une session sans requête ni flux depuis ce temps est oubliée : la
	// mémoire du serveur ne grossit pas des clients partis sans DELETE.
	idleAfter = 30 * time.Minute
	// Les sessions qu'un jeton tient à la fois ; la suivante reçoit 429.
	sessionsPerToken = 8
)

// Les erreurs JSON-RPC : le code du protocole, et une clé de catalogue en
// guise de message (comme le reste de l'API, le texte vit dans internal/lang).
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodUnknown  = -32601
	codeInvalidParams  = -32602

	keyParseError     = "mcp.parse_error"
	keyInvalidRequest = "mcp.invalid_request"
	keyMethodUnknown  = "mcp.method_unknown"
	keyToolUnknown    = "mcp.tool_unknown"
)

// Les versions du protocole que ce transport sait tenir, la plus récente
// d'abord. Les deux ont le transport Streamable HTTP.
var supportedVersions = []string{"2025-06-18", "2025-03-26"}

// Caller est le jeton qui parle, tel que le serveur l'a admis. Valid est
// rejugé à chaque ping d'un flux : un jeton révoqué ou échu ferme le flux.
type Caller struct {
	TokenID string
	Valid   func(context.Context) bool
}

// Options règle l'horloge et le ping ; zéro prend la valeur du serveur.
type Options struct {
	Now       func() time.Time
	PingEvery time.Duration
}

// Endpoint tient les sessions MCP en mémoire : une session ne survit pas au
// redémarrage, le client en rouvre une.
type Endpoint struct {
	now       func() time.Time
	pingEvery time.Duration

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	owner     string
	lastSeen  time.Time
	streaming bool
	closed    chan struct{}
}

func New(options Options) *Endpoint {
	endpoint := &Endpoint{
		now:       options.Now,
		pingEvery: options.PingEvery,
		sessions:  map[string]*session{},
	}
	if endpoint.now == nil {
		endpoint.now = time.Now
	}
	if endpoint.pingEvery <= 0 {
		endpoint.pingEvery = sse.PingInterval
	}
	return endpoint
}

// Serve répond à une requête sur /mcp d'un jeton déjà admis.
func (e *Endpoint) Serve(w http.ResponseWriter, r *http.Request, caller Caller) {
	switch r.Method {
	case http.MethodPost:
		e.post(w, r, caller)
	case http.MethodGet:
		e.stream(w, r, caller)
	case http.MethodDelete:
		e.close(w, r, caller)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// --- POST : un message JSON-RPC ---

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (m message) hasID() bool {
	return len(m.ID) > 0 && string(m.ID) != "null"
}

func (e *Endpoint) post(w http.ResponseWriter, r *http.Request, caller Caller) {
	if !isJSON(r.Header.Get("Content-Type")) {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessageBytes))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var received message
	if err := json.Unmarshal(body, &received); err != nil {
		// Un lot (tableau) n'existe plus dans le protocole servi : il tombe ici.
		writeError(w, http.StatusBadRequest, nil, codeParseError, keyParseError)
		return
	}
	if received.JSONRPC != "2.0" {
		writeError(w, http.StatusBadRequest, nil, codeInvalidRequest, keyInvalidRequest)
		return
	}
	if received.Method == "initialize" && received.hasID() {
		e.initialize(w, received, caller)
		return
	}
	if _, found := e.touch(w, r, caller); !found {
		return
	}
	switch {
	case received.Method == "":
		// La réponse d'un client à une requête du serveur : aucune n'est envoyée.
		w.WriteHeader(http.StatusAccepted)
	case !received.hasID():
		w.WriteHeader(http.StatusAccepted)
	default:
		e.answer(w, received)
	}
}

// initialize ouvre la session du jeton et la rend dans l'en-tête.
func (e *Endpoint) initialize(w http.ResponseWriter, received message, caller Caller) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(received.Params, &params)
	negotiated := supportedVersions[0]
	if slices.Contains(supportedVersions, params.ProtocolVersion) {
		negotiated = params.ProtocolVersion
	}
	id, err := ident.NewSecret()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !e.open(id, caller.TokenID) {
		httpx.WriteTooMany(w)
		return
	}
	w.Header().Set(sessionHeader, id)
	writeResult(w, received.ID, map[string]any{
		"protocolVersion": negotiated,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": brand.ProductName, "version": version.Number()},
	})
}

// answer répond à une requête d'une session ouverte. Aucun outil n'existe
// encore : la liste est vide, et tout appel vise un outil inconnu.
func (e *Endpoint) answer(w http.ResponseWriter, received message) {
	switch received.Method {
	case "ping":
		writeResult(w, received.ID, map[string]any{})
	case "tools/list":
		writeResult(w, received.ID, map[string]any{"tools": []any{}})
	case "tools/call":
		writeError(w, http.StatusOK, received.ID, codeInvalidParams, keyToolUnknown)
	default:
		writeError(w, http.StatusOK, received.ID, codeMethodUnknown, keyMethodUnknown)
	}
}

// --- GET : le flux d'événements ---

// stream tient le flux d'une session, un seul à la fois : le serveur n'y
// envoie rien d'autre qu'un ping, mais le client s'en sert pour savoir que la
// session vit.
func (e *Endpoint) stream(w http.ResponseWriter, r *http.Request, caller Caller) {
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		http.Error(w, "not acceptable", http.StatusNotAcceptable)
		return
	}
	held, found := e.touch(w, r, caller)
	if !found {
		return
	}
	if !e.startStream(held) {
		http.Error(w, "stream already open", http.StatusConflict)
		return
	}
	defer e.endStream(held)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if err := sse.WriteComment(w, "open"); err != nil {
		return
	}
	ticker := time.NewTicker(e.pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-held.closed:
			return
		case <-ticker.C:
			if caller.Valid != nil && !caller.Valid(r.Context()) {
				e.drop(r.Header.Get(sessionHeader))
				return
			}
			if err := sse.WriteComment(w, "ping"); err != nil {
				return
			}
		}
	}
}

// --- DELETE : fermer la session ---

func (e *Endpoint) close(w http.ResponseWriter, r *http.Request, caller Caller) {
	if _, found := e.touch(w, r, caller); !found {
		return
	}
	e.drop(r.Header.Get(sessionHeader))
	w.WriteHeader(http.StatusOK)
}

// --- Sessions ---

// touch retrouve la session que la requête nomme, et répond elle-même quand
// il n'y en a pas : 400 sans identifiant, 404 pour un identifiant inconnu,
// oublié, ou celui d'un autre jeton (il ne dit pas qu'il existe).
func (e *Endpoint) touch(w http.ResponseWriter, r *http.Request, caller Caller) (*session, bool) {
	if requested := r.Header.Get(protocolVersionHeader); requested != "" && !slices.Contains(supportedVersions, requested) {
		http.Error(w, "unsupported protocol version", http.StatusBadRequest)
		return nil, false
	}
	id := r.Header.Get(sessionHeader)
	if id == "" {
		http.Error(w, "session id required", http.StatusBadRequest)
		return nil, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	held, found := e.sessions[id]
	if !found || held.owner != caller.TokenID {
		http.Error(w, "session not found", http.StatusNotFound)
		return nil, false
	}
	held.lastSeen = e.now()
	return held, true
}

// open crée la session ; faux quand le jeton en tient déjà sessionsPerToken.
func (e *Endpoint) open(id, owner string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	held := 0
	for known, other := range e.sessions {
		switch {
		case !other.streaming && now.Sub(other.lastSeen) > idleAfter:
			delete(e.sessions, known)
		case other.owner == owner:
			held++
		}
	}
	if held >= sessionsPerToken {
		return false
	}
	e.sessions[id] = &session{owner: owner, lastSeen: now, closed: make(chan struct{})}
	return true
}

func (e *Endpoint) drop(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if held, found := e.sessions[id]; found {
		close(held.closed)
		delete(e.sessions, id)
	}
}

func (e *Endpoint) startStream(held *session) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if held.streaming {
		return false
	}
	held.streaming = true
	return true
}

func (e *Endpoint) endStream(held *session) {
	e.mu.Lock()
	defer e.mu.Unlock()
	held.streaming = false
	held.lastSeen = e.now()
}

// --- Réponses JSON-RPC ---

func isJSON(contentType string) bool {
	mediaType, _, _ := strings.Cut(contentType, ";")
	return strings.EqualFold(strings.TrimSpace(mediaType), "application/json")
}

func writeResult(w http.ResponseWriter, id json.RawMessage, result any) {
	write(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeError(w http.ResponseWriter, status int, id json.RawMessage, code int, key string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	write(w, status, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": key}})
}

func write(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
