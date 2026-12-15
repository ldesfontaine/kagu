package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// fakeServer joue le serveur Kagu du point de vue de l'agent : flux,
// signal. Chaque route répond ce que le test lui dit.
type fakeServer struct {
	mu sync.Mutex
	// Les requêtes reçues sans la version du protocole.
	withoutProtocol int
	streamRefusal   string
	// Le protocole que ce faux serveur annonce sur sa réponse ; vide, il
	// n'annonce rien (un serveur d'avant T18-06).
	protocol       string
	signalRefusals []string
	streams        []time.Time
	// Ce que l'agent a dit de son compte et de ses droits indisponibles, à
	// chaque ouverture du flux.
	accounts, unavailables []string
	// Les droits et leurs échéances dits à chaque ouverture du flux.
	rights, rightsUntil []string
	// Ce que l'agent dit valoir sur sa machine, à chaque ouverture du flux.
	rootEquivalents []string
	// La source de la politique et la raison de son refus, de même.
	policySources, policyRefusals []string
	// Les genres annoncés à chaque ouverture du flux.
	orderKinds     []string
	refusedSignals []time.Time
	acceptedSignal int
}

func (f *fakeServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/stream", f.stream)
	mux.HandleFunc("POST /agent/signal", f.signal)
	return mux
}

func (f *fakeServer) stream(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if r.Header.Get(agentwire.HeaderProtocol) != agentwire.ProtocolVersion {
		f.withoutProtocol++
	}
	f.streams = append(f.streams, time.Now())
	f.accounts = append(f.accounts, r.Header.Get(agentwire.HeaderAgentAccount))
	f.unavailables = append(f.unavailables, r.Header.Get(agentwire.HeaderAgentUnavailable))
	f.rights = append(f.rights, r.Header.Get(agentwire.HeaderAgentRights))
	f.rightsUntil = append(f.rightsUntil, r.Header.Get(agentwire.HeaderAgentRightsUntil))
	f.rootEquivalents = append(f.rootEquivalents, r.Header.Get(agentwire.HeaderAgentRootEquivalent))
	f.orderKinds = append(f.orderKinds, r.Header.Get(agentwire.HeaderAgentOrderKinds))
	f.policySources = append(f.policySources, r.Header.Get(agentwire.HeaderAgentPolicySource))
	f.policyRefusals = append(f.policyRefusals, r.Header.Get(agentwire.HeaderAgentPolicyRefusal))
	count := len(f.streams)
	refusal := f.streamRefusal
	f.mu.Unlock()
	if f.protocol != "" {
		w.Header().Set(agentwire.HeaderProtocol, f.protocol)
	}
	if refusal != "" {
		writeRefusal(w, refusal)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "event: session\ndata: session-%d\n\n", count)
	http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

func (f *fakeServer) signal(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get(agentwire.HeaderProtocol) != agentwire.ProtocolVersion {
		f.withoutProtocol++
	}
	if len(f.signalRefusals) > 0 {
		refusal := f.signalRefusals[0]
		f.signalRefusals = f.signalRefusals[1:]
		f.refusedSignals = append(f.refusedSignals, time.Now())
		writeRefusal(w, refusal)
		return
	}
	f.acceptedSignal++
	w.WriteHeader(http.StatusNoContent)
}

func writeRefusal(w http.ResponseWriter, code string) {
	status := http.StatusUnauthorized
	switch code {
	case codeMachineNotFound:
		status = http.StatusNotFound
	case "too_many_requests":
		status = http.StatusTooManyRequests
	case agentwire.CodeProtocolUnsupported:
		status = http.StatusUpgradeRequired
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func (f *fakeServer) snapshot() (streams, refused []time.Time, accepted int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.streams...), append([]time.Time(nil), f.refusedSignals...), f.acceptedSignal
}

// startAgent tient le flux contre le faux serveur, comme Run une fois
// l'identité chargée, et rend ce que keepConnected a rendu.
func startAgent(t *testing.T, ctx context.Context, server *fakeServer, logs *bytes.Buffer) <-chan error {
	t.Helper()
	return startAgentWith(t, ctx, server, logs, nil, nil)
}

// startAgentWith est startAgent avec des droits au fichier de l'agent, et la
// main sur son client et son juge d'ordres avant le premier flux.
func startAgentWith(t *testing.T, ctx context.Context, server *fakeServer, logs *bytes.Buffer, rights []agentpolicy.Capability, configure func(*Client, *orderRunner)) <-chan error {
	t.Helper()
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)
	identity, err := NewIdentity(httpServer.URL, lang.French, rights)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(httpServer.URL, "v0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{SignalInterval: 30 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(logs, nil))}
	actions := newActionResults()
	// Le juge des ordres sans dossier d'état : ces tests n'en envoient aucun.
	orders := newOrderRunner(nil, identity, noPolicy, "v0.0.1", "", actions, opts.Logger)
	allowTheAccount(orders)
	if configure != nil {
		configure(client, orders)
	}
	waiting := &pending{readings: &buffer{}, reports: &reports{}, results: &results{}, images: &images{}, actions: actions, sshKeys: &sshReports{}, roles: &roleReports{}, host: &hostReports{}, units: &unitReports{}, connections: &connectionReports{}, restic: &resticReports{}, osUpdates: &osUpdateReports{}, orders: orders}
	done := make(chan error, 1)
	go func() { done <- keepConnected(ctx, client, identity, waiting, catalogs.For(lang.French), opts) }()
	return done
}

// Le serveur a redémarré entre deux signaux : il ne connaît plus la
// session. L'agent rouvre un flux tout de suite, sans attendre le délai.
func TestKeepConnected_ExpiredSession_ReconnectsAtOnce(t *testing.T) {
	server := &fakeServer{signalRefusals: []string{codeNoSession}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAgent(t, ctx, server, &bytes.Buffer{})

	waittest.Until(t, "a signal accepted on a second stream", func() bool {
		streams, _, accepted := server.snapshot()
		return len(streams) >= 2 && accepted > 0
	})
	streams, refused, _ := server.snapshot()
	if gap := streams[1].Sub(refused[0]); gap >= minBackoff/2 {
		t.Fatalf("reconnected %v after the refusal, not at once", gap)
	}
	server.mu.Lock()
	unversioned := server.withoutProtocol
	server.mu.Unlock()
	if unversioned != 0 {
		t.Fatalf("%d requests without the protocol version", unversioned)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
}

// Le serveur freine les signaux de cette machine (429) : l'agent garde son
// flux, ne se reconnecte pas, et le signal suivant passe.
func TestKeepConnected_ThrottledSignals_KeepTheStreamOpen(t *testing.T) {
	server := &fakeServer{signalRefusals: []string{"too_many_requests", "too_many_requests"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAgent(t, ctx, server, &bytes.Buffer{})

	waittest.Until(t, "a signal accepted after the two throttled ones", func() bool {
		_, refused, accepted := server.snapshot()
		return len(refused) == 2 && accepted > 0
	})
	select {
	case err := <-done:
		t.Fatalf("agent stopped on a 429: %v", err)
	default:
	}
	if streams, _, _ := server.snapshot(); len(streams) != 1 {
		t.Fatalf("the agent reopened the stream %d times after a 429", len(streams))
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
}

// Une horloge décalée de plus de 5 min : l'agent ne s'arrête pas, réessaie
// avec son délai et dit à l'opérateur, dans sa langue, de régler l'heure.
func TestKeepConnected_ClockSkew_KeepsRetryingAndSaysToFixTheClock(t *testing.T) {
	server := &fakeServer{streamRefusal: codeClockSkew}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &bytes.Buffer{}
	done := startAgent(t, ctx, server, logs)

	waittest.Until(t, "a second attempt", func() bool {
		streams, _, _ := server.snapshot()
		return len(streams) >= 2
	})
	select {
	case err := <-done:
		t.Fatalf("agent stopped on a clock skew: %v", err)
	default:
	}
	streams, _, _ := server.snapshot()
	if gap := streams[1].Sub(streams[0]); gap < minBackoff/2 {
		t.Fatalf("retried after %v, without waiting", gap)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
	catalogs, _ := lang.Load()
	// Le journal est en JSON ou en texte : le message y est cité, guillemets échappés.
	advice := strings.ReplaceAll(catalogs.For(lang.French).Get("agent.clock_skew"), `"`, `\"`)
	if !strings.Contains(logs.String(), advice) {
		t.Fatalf("the log does not tell to fix the clock:\n%s", logs.String())
	}
}

// Une preuve déjà vue (un aléa tiré deux fois, ou une preuve rejouée par un
// tiers) : l'agent n'a rien à se reprocher, il en signe une autre et
// réessaie, sans s'arrêter.
func TestKeepConnected_ReplayedProof_KeepsRetrying(t *testing.T) {
	server := &fakeServer{streamRefusal: agentwire.CodeReplayed}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAgent(t, ctx, server, &bytes.Buffer{})

	waittest.Until(t, "a second attempt", func() bool {
		streams, _, _ := server.snapshot()
		return len(streams) >= 2
	})
	select {
	case err := <-done:
		t.Fatalf("agent stopped on a replayed proof: %v", err)
	default:
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
}

// Une signature que le serveur ne reconnaît pas : la clé n'est plus celle
// enrôlée, l'agent s'arrête et le dit.
func TestKeepConnected_BadProof_Stops(t *testing.T) {
	server := &fakeServer{streamRefusal: codeBadProof}
	done := startAgent(t, context.Background(), server, &bytes.Buffer{})
	select {
	case err := <-done:
		if !errors.Is(err, ErrIdentityRefused) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent kept retrying a refused identity")
	}
}

// Un serveur d'une autre version du protocole : l'agent s'arrête et le dit.
func TestKeepConnected_AnotherProtocol_Stops(t *testing.T) {
	server := &fakeServer{streamRefusal: agentwire.CodeProtocolUnsupported}
	done := startAgent(t, context.Background(), server, &bytes.Buffer{})
	select {
	case err := <-done:
		var refused *ServerError
		if !errors.As(err, &refused) || refused.Status != http.StatusUpgradeRequired {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent kept retrying a server of another protocol")
	}
}

// La machine a été retirée : réessayer ne sert à rien, l'agent s'arrête.
func TestKeepConnected_MachineNotFound_Stops(t *testing.T) {
	server := &fakeServer{streamRefusal: codeMachineNotFound}
	done := startAgent(t, context.Background(), server, &bytes.Buffer{})
	select {
	case err := <-done:
		if !errors.Is(err, ErrIdentityRefused) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent kept retrying a removed machine")
	}
}

func TestServerError_OnlyAnIdentityOrEnrollmentRefusalIsPermanent(t *testing.T) {
	cases := []struct {
		status    int
		code      string
		permanent bool
	}{
		{http.StatusNotFound, "machine_not_found", true},
		{http.StatusUnauthorized, "bad_proof", true},
		{http.StatusConflict, "token_consumed", true},
		{http.StatusConflict, "name_taken", true},
		{http.StatusUpgradeRequired, "protocol_unsupported", true},
		{http.StatusUnauthorized, "replayed", false},
		{http.StatusUnauthorized, "no_session", false},
		{http.StatusUnauthorized, "clock_skew", false},
		{http.StatusUnauthorized, "", false},
		{http.StatusNotFound, "", false},
		{http.StatusBadRequest, "bad_proof", false},
		{http.StatusInternalServerError, "internal", false},
		{http.StatusTooManyRequests, "too_many_requests", false},
	}
	for _, c := range cases {
		refused := &ServerError{Status: c.status, Code: c.code}
		if refused.Permanent() != c.permanent {
			t.Errorf("%d %q: permanent %v, want %v", c.status, c.code, refused.Permanent(), c.permanent)
		}
	}
}

// L'agent redit son compte et ses droits indisponibles à chaque ouverture du
// flux, jugés à neuf : ce qui a été réglé entre deux flux n'est plus dit, et le
// journal ne parle que d'un changement.
func TestKeepConnected_SaysItsAccountAndWhatItCannotExerciseAtEachStream(t *testing.T) {
	server := &fakeServer{signalRefusals: []string{codeNoSession}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &bytes.Buffer{}
	rights, err := agentpolicy.ParseCapabilities("docker.deploy")
	if err != nil {
		t.Fatal(err)
	}
	var judged atomic.Int32
	done := startAgentWith(t, ctx, server, logs, rights, func(client *Client, orders *orderRunner) {
		client.SetAccount(machine.Account{UID: 998, Name: "svc"})
		checks := allowAll()
		// Le compte n'a pas Docker au premier flux, l'opérateur l'ajoute au groupe avant le second.
		checks.docker = func(context.Context) string {
			if judged.Add(1) == 1 {
				return agentwire.ReasonDockerDenied
			}
			return ""
		}
		useHostChecks(orders, checks)
	})
	waittest.Until(t, "a second stream", func() bool {
		streams, _, _ := server.snapshot()
		return len(streams) >= 2
	})
	server.mu.Lock()
	accounts, unavailables := slices.Clone(server.accounts), slices.Clone(server.unavailables)
	server.mu.Unlock()
	if accounts[0] != "998:svc" || accounts[1] != "998:svc" {
		t.Errorf("accounts %q", accounts)
	}
	if unavailables[0] != "docker.deploy=docker_denied" {
		t.Errorf("first stream said %q", unavailables[0])
	}
	if unavailables[1] != "" {
		t.Errorf("a right set right between two streams was still said: %q", unavailables[1])
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
	if got := strings.Count(logs.String(), "rights not exercisable"); got != 1 {
		t.Errorf("%d warnings, one expected:\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "every right can be exercised again") {
		t.Errorf("the return to normal was not logged:\n%s", logs.String())
	}
}

// L'agent annonce à chaque ouverture du flux les genres de son registre, en
// un seul champ (R-B2-8).
func TestR_B2_8_TheStreamAnnouncesTheRegistry(t *testing.T) {
	server := &fakeServer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAgentWith(t, ctx, server, &bytes.Buffer{}, nil, func(*Client, *orderRunner) {})
	waittest.Until(t, "a first stream", func() bool {
		streams, _, _ := server.snapshot()
		return len(streams) >= 1
	})
	server.mu.Lock()
	said := server.orderKinds[0]
	server.mu.Unlock()
	if said == "" || said != agentwire.AnnouncedKinds().Format() {
		t.Errorf("the stream announced %q", said)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
}
