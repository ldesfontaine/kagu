package server

import (
	"context"
	"crypto/ed25519"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/ratelimit"
)

// readLines rend les lignes api_token.read écrites après after.
func (ts *testServer) readLines(t *testing.T, after int64) []audit.Event {
	t.Helper()
	return slices.DeleteFunc(ts.auditSince(t, after), func(event audit.Event) bool { return event.Action != audit.APITokenRead })
}

// R-A4-18, W-M11 : trois lectures de journaux dans l'heure par un jeton
// laissent une seule ligne api_token.read, avec le nombre 3, écrite à
// l'heure pleine ; un verbe appelé avec X-MCP-Request-Id garde cet
// identifiant dans son audit. L'identifiant vient du point MCP du serveur
// (T11-19), jamais du corps ni d'un détail forgé.
func TestR_A4_18(t *testing.T) {
	t.Run("three log reads make one line with the number 3", func(t *testing.T) {
		server := newTestServer(t)
		enrolled, private := server.enroll(t, "vps-paris-1", remoteID)
		containerID := server.seedContainers(t)
		bearer, token := server.issueReadTokenWith(t, "journaux", verb.LogsRead)
		before := server.latestAuditID(t)

		for range 3 {
			server.readServedLogs(t, enrolled.ID, private, containerID, bearer)
		}
		if lines := server.readLines(t, before); len(lines) != 0 {
			t.Fatalf("a line was written before the hour: %+v", lines)
		}

		server.apiTokens.FlushReads(context.Background())
		lines := server.readLines(t, before)
		if len(lines) != 1 {
			t.Fatalf("%d lines, want 1: %+v", len(lines), lines)
		}
		line := lines[0]
		if line.ObjectID != token.ID || line.Actor.Kind != audit.ActorAPI || line.Actor.Name != token.ID {
			t.Errorf("the line is not the token's: %+v", line)
		}
		for key, want := range map[string]string{
			"route": verb.LogsRead, "object": containerID, "count": "3",
			"first_at": testNow.UTC().Format(time.RFC3339), "last_at": testNow.UTC().Format(time.RFC3339),
		} {
			if line.Details[key] != want {
				t.Errorf("details[%s] = %q, want %q", key, line.Details[key], want)
			}
		}

		server.apiTokens.FlushReads(context.Background())
		if again := server.readLines(t, before); len(again) != 1 {
			t.Errorf("a flush with nothing counted wrote lines: %+v", again)
		}
	})

	t.Run("a count is per token, route and object", func(t *testing.T) {
		server := newTestServer(t)
		enrolled, private := server.enroll(t, "vps-paris-1", remoteID)
		containerID := server.seedContainers(t)
		first, firstToken := server.issueReadTokenWith(t, "premier", verb.LogsRead)
		second, _ := server.issueReadTokenWith(t, "second", verb.LogsRead)
		before := server.latestAuditID(t)

		server.readServedLogs(t, enrolled.ID, private, containerID, first)
		server.readServedLogs(t, enrolled.ID, private, containerID, second)
		server.readServedLogs(t, enrolled.ID, private, containerID, second)
		if got := callBearer(server.Server, "/api/manifest/export", first); got.Code != http.StatusOK {
			t.Fatalf("export: %d %s", got.Code, got.Body.String())
		}
		// Une lecture que personne ne trace ne laisse rien.
		callBearer(server.Server, "/api/counts", first)

		server.apiTokens.FlushReads(context.Background())
		counts := map[string]string{}
		for _, line := range server.readLines(t, before) {
			counts[line.ObjectID+" "+line.Details["route"]+" "+line.Details["object"]] = line.Details["count"]
		}
		want := map[string]string{
			firstToken.ID + " logs.read " + containerID: "1",
			firstToken.ID + " manifest.export ":         "1",
		}
		for key, count := range counts {
			if want[key] == "" && count != "2" {
				t.Errorf("unexpected count %s = %s", key, count)
			}
		}
		for key, count := range want {
			if counts[key] != count {
				t.Errorf("count %q = %q, want %q (all: %v)", key, counts[key], count, counts)
			}
		}
		if len(counts) != 3 {
			t.Errorf("%d counts, want 3: %v", len(counts), counts)
		}
	})

	t.Run("a read that is not served is not counted", func(t *testing.T) {
		bench := newScopeBench(t)
		enrolled, private := bench.enroll(t, "vps-paris-1", remoteID)
		stagingContainer := bench.seedStagingContainerOn(t, enrolled.ID)
		before := bench.latestAuditID(t)
		everything := bench.issueReadToken(t, "journaux", verb.LogsRead)
		staging, _, err := bench.apiTokens.Create(context.Background(), apitoken.Request{
			Client: "test", Name: "staging", Scope: apitoken.ScopeWrite, Verbs: []string{verb.LogsRead}, Reach: environmentReach(bench.staging),
		})
		if err != nil {
			t.Fatal(err)
		}
		lines := func() []audit.Event {
			bench.apiTokens.FlushReads(context.Background())
			return bench.readLines(t, before)
		}

		unknown := "/api/containers/" + strings.Repeat("é", 150) + "\x01" + strings.Repeat("z", 149) + "/logs"
		if got := callBearer(bench.Server, strings.ReplaceAll(unknown, "\x01", "%01"), everything); got.Code != http.StatusNotFound {
			t.Fatalf("unknown container: %d %s", got.Code, got.Body.String())
		}
		if got := lines(); len(got) != 0 {
			t.Fatalf("a 404 was counted: %+v", got)
		}

		got := callBearer(bench.Server, "/api/containers/"+bench.productionContainer+"/logs", staging)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenOutOfScope {
			t.Fatalf("out of scope: %d %s", got.Code, got.Body.String())
		}
		if got := lines(); len(got) != 0 {
			t.Fatalf("a refusal was counted: %+v", got)
		}

		bench.readServedLogs(t, enrolled.ID, private, stagingContainer, staging)
		got2 := lines()
		if len(got2) != 1 || got2[0].Details["object"] != stagingContainer || got2[0].Details["count"] != "1" {
			t.Fatalf("lines %+v, want one for %s", got2, stagingContainer)
		}
	})

	t.Run("a verb keeps the request id of the MCP point", func(t *testing.T) {
		server := newTestServer(t)
		bearer, _ := server.issueWriteToken(t, "agent", "probe.pause")
		created := server.createProbeVia(t, probeRequest{Name: "site", Kind: "http", Target: "https://a.fr/", MachineID: machine.LocalID})
		before := server.latestAuditID(t)

		paused := callBearerWith(server.Server, http.MethodPost, "/api/probes/"+created.ID+"/actions/pause", bearer, "", mcpRequestIDHeader, "req-42")
		if paused.Code != http.StatusOK {
			t.Fatalf("pause: %d %s", paused.Code, paused.Body.String())
		}
		events := server.auditSince(t, before)
		if len(events) != 1 || events[0].Action != audit.ProbePause || events[0].Details["mcp_request_id"] != "req-42" {
			t.Fatalf("audit %+v", events)
		}
	})

	t.Run("the request id is read once, bounded and printable", func(t *testing.T) {
		server := newTestServer(t)
		bearer, _ := server.issueWriteToken(t, "agent", "probe.pause")
		long := strings.Repeat("a", 200)
		cases := []struct {
			name    string
			headers []string
			want    string
		}{
			{"two values", []string{mcpRequestIDHeader, "one", mcpRequestIDHeader, "two"}, ""},
			{"too long", []string{mcpRequestIDHeader, long}, long[:maxMCPRequestIDRunes]},
			{"control", []string{mcpRequestIDHeader, "ab\x01cd"}, "abcd"},
			{"absent", nil, ""},
		}
		for i, tc := range cases {
			created := server.createProbeVia(t, probeRequest{Name: "site-" + strconv.Itoa(i), Kind: "http", Target: "https://a.fr/", MachineID: machine.LocalID})
			before := server.latestAuditID(t)
			got := callBearerWith(server.Server, http.MethodPost, "/api/probes/"+created.ID+"/actions/pause", bearer, "", tc.headers...)
			if got.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", tc.name, got.Code, got.Body.String())
			}
			events := server.auditSince(t, before)
			if len(events) != 1 || events[0].Details["mcp_request_id"] != tc.want {
				t.Errorf("%s: audit %+v, want mcp_request_id %q", tc.name, events, tc.want)
			}
		}
	})

	t.Run("a verb cannot forge the request id", func(t *testing.T) {
		server := newTestServer(t)
		before := server.latestAuditID(t)
		ctx := audit.WithActor(audit.WithMCPRequest(context.Background(), "real"), audit.API("tok", "agent", ""))
		server.journal.Record(ctx, audit.Event{Action: audit.ProbePause, ObjectID: "p1", Details: audit.Details{"mcp_request_id": "forged"}})
		server.journal.Record(audit.WithActor(context.Background(), audit.API("tok", "agent", "")), audit.Event{Action: audit.ProbePause, ObjectID: "p2", Details: audit.Details{"mcp_request_id": "forged"}})
		events := server.auditSince(t, before)
		if len(events) != 2 || events[0].Details["mcp_request_id"] != "real" || events[1].Details["mcp_request_id"] != "" {
			t.Fatalf("audit %+v", events)
		}
	})
}

// issueReadTokenWith est issueReadToken qui rend aussi le jeton.
func (ts *testServer) issueReadTokenWith(t *testing.T, name string, boxes ...string) (string, apitoken.Token) {
	t.Helper()
	cleartext, token, err := ts.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: name, Verbs: boxes})
	if err != nil {
		t.Fatal(err)
	}
	return cleartext, token
}

// R-A4-19, W-M3 : un jeton sert un seul client, nommé à sa création ; aucune
// route ne crée un jeton depuis un service, hors le jeton de CI, qui passe
// par la même route de l'opérateur.
func TestR_A4_19(t *testing.T) {
	t.Run("a creation without a client is refused", func(t *testing.T) {
		server := newTestServer(t)
		for name, client := range map[string]string{
			"absent": "", "blank": "   ", "too long": strings.Repeat("c", apitoken.MaxClientLength+1), "control": "ab\x01cd",
		} {
			body := map[string]any{"name": "jeton-" + strings.ReplaceAll(name, " ", "-"), "client": client}
			got := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens", body)
			if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "api_token.client_invalid" {
				t.Errorf("%s: %d %s, want 422 api_token.client_invalid", name, got.Code, got.Body.String())
			}
		}
		if tokens, err := server.apiTokens.List(context.Background()); err != nil || len(tokens) != 0 {
			t.Errorf("a refused creation left tokens: %v %v", tokens, err)
		}
	})

	t.Run("the client is kept, trimmed, and shown", func(t *testing.T) {
		server := newTestServer(t)
		created := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens", map[string]any{"name": "portable", "client": "  Claude Code sur mon portable  "})
		if created.Code != http.StatusCreated {
			t.Fatalf("%d %s", created.Code, created.Body.String())
		}
		var response apiTokenCreated
		decodeAPI(t, created, &response)
		if response.Item.Client != "Claude Code sur mon portable" {
			t.Errorf("client %q", response.Item.Client)
		}
		tokens, err := server.apiTokens.List(context.Background())
		if err != nil || len(tokens) != 1 || tokens[0].Client != "Claude Code sur mon portable" {
			t.Errorf("stored %+v %v", tokens, err)
		}
		if events := server.auditSince(t, 0); !slices.ContainsFunc(events, func(event audit.Event) bool {
			return event.Action == audit.APITokenCreate && event.Details["client"] == "Claude Code sur mon portable"
		}) {
			t.Errorf("the creation line does not say the client: %+v", events)
		}
	})

	t.Run("no route creates a token but the operator's", func(t *testing.T) {
		server := newTestServer(t)
		creating := []string{}
		for _, route := range server.routes() {
			if route.method == http.MethodPost && strings.Contains(route.pattern, "api-tokens") && !strings.Contains(route.pattern, "{") &&
				!strings.HasSuffix(route.pattern, "/revoke-all") {
				creating = append(creating, route.method+" "+route.pattern)
			}
		}
		if want := []string{"POST /api/settings/api-tokens"}; !slices.Equal(creating, want) {
			t.Errorf("routes that write tokens: %v, want %v", creating, want)
		}
		for _, offered := range verb.Default.OpenToTokens() {
			if strings.Contains(offered.Route, "api-tokens") || strings.Contains(offered.ID, "token.") {
				t.Errorf("%s: a verb open to tokens touches tokens", offered.ID)
			}
		}
		bearer := server.issueEveryVerbToken(t, "tous")
		got := callBearerBody(server.Server, http.MethodPost, "/api/settings/api-tokens", bearer, `{"name":"fils","client":"x"}`)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenRouteForbidden {
			t.Errorf("a token created a token: %d %s", got.Code, got.Body.String())
		}
	})
}

// R-A4-20 : aucune route ouverte aux jetons, hors les deux que le registre
// marque, ne compose vers l'extérieur. La garde de sortie est remplacée par
// un compteur ; chaque route ouverte est jouée avec un jeton qui porte tout.
func TestR_A4_20(t *testing.T) {
	var dials atomic.Int64
	var last atomic.Value
	count := func(address string) {
		dials.Add(1)
		last.Store(address)
	}
	egress.Observer.Store(&count)
	t.Cleanup(func() { egress.Observer.Store(nil) })

	t.Run("the counter sees a dial", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		before := dials.Load()
		conn, err := egress.Dial(context.Background(), "tcp", listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if dials.Load() != before+1 {
			t.Fatalf("%d dials counted, want %d", dials.Load(), before+1)
		}
	})

	t.Run("the registry marks exactly the two outgoing gestures", func(t *testing.T) {
		var marked []string
		for _, reading := range verb.Default.Readings() {
			if reading.Egress {
				marked = append(marked, reading.ID)
			}
		}
		for _, offered := range verb.Default.All() {
			if offered.Egress {
				marked = append(marked, offered.ID)
			}
		}
		slices.Sort(marked)
		if want := []string{"images.updates.check", "service.address.check"}; !slices.Equal(marked, want) {
			t.Errorf("marked %v, want %v", marked, want)
		}
	})

	t.Run("no other open route reaches the guard", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		containerID := server.seedContainers(t)
		var every []string
		for _, offered := range verb.Default.OpenToTokens() {
			every = append(every, offered.ID)
		}
		for _, reading := range verb.Default.Boxes() {
			every = append(every, reading.ID)
		}
		bearer, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "tout", Scope: apitoken.ScopeWrite, Verbs: every})
		if err != nil {
			t.Fatal(err)
		}
		// Le débit d'un jeton ne doit pas couper la marche : un 429 jouerait la route à blanc.
		server.readLimit = ratelimit.New(1e6, 1e6, time.Hour)
		server.verbLimit = ratelimit.New(1e6, 1e6, time.Hour)
		ids := map[string]string{"machine": remoteID, "container": containerID}
		played := 0
		for _, route := range server.routes() {
			key := route.method + " " + route.pattern
			if reading, isReading := verb.Default.ReadByRoute(key); isReading && reading.Token && !reading.Egress {
				played += server.playOpenRoute(t, route, ids[reading.Subject], bearer, &dials)
			}
			if offered, isVerb := verb.Default.ByRoute(key); isVerb && offered.Token && !offered.Egress {
				played += server.playOpenRoute(t, route, ids[string(offered.Target)], bearer, &dials)
			}
		}
		if played < 40 {
			t.Fatalf("only %d open routes played: the walk sees too little", played)
		}
	})
}

// playOpenRoute joue une route ouverte aux jetons et dit qu'elle l'a été ; la
// sortie du serveur pendant l'appel fait échouer le test.
func (ts *testServer) playOpenRoute(t *testing.T, route route, id, bearer string, dials *atomic.Int64) int {
	t.Helper()
	path := concretePath(route.pattern)
	if id != "" {
		path = strings.Replace(path, "/x", "/"+id, 1)
	}
	before := dials.Load()
	body := ""
	if route.method != http.MethodGet {
		body = "{}"
	}
	if got := callBearerBody(ts.Server, route.method, path, bearer, body); got.Code == http.StatusTooManyRequests {
		t.Errorf("%s %s : 429, la route n'a pas été jouée", route.method, route.pattern)
	}
	if got := dials.Load() - before; got != 0 {
		t.Errorf("%s %s : %d sortie(s) du serveur, aucune attendue (R-A4-20)", route.method, route.pattern, got)
	}
	return 1
}

// R-A4-21, W-M8 : apply et plan sont au registre au niveau 3, fermés aux
// jetons ; un jeton qui porte tous les verbes reçoit 403 et rien ne s'écrit.
func TestR_A4_21(t *testing.T) {
	server := newTestServer(t)
	for _, id := range []string{"manifest.plan", "manifest.apply"} {
		offered, registered := verb.Default.Lookup(id)
		if !registered || offered.Level != 3 || offered.Token || offered.Reason != "gesture.reason_apply" {
			t.Errorf("%s: %+v, want level 3, closed to tokens, reason gesture.reason_apply", id, offered)
		}
		if _, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "veut-" + id, Scope: apitoken.ScopeWrite, Verbs: []string{id}}); err == nil {
			t.Errorf("%s: a token was issued with it", id)
		}
	}
	bearer := server.issueEveryVerbToken(t, "tous")
	before := server.latestAuditID(t)
	for _, route := range []string{"/api/manifest/plan", "/api/manifest/apply"} {
		got := callBearerBody(server.Server, http.MethodPost, route, bearer, `{"file":"services: {}","file_name":"kagu.yml","plan_hash":"x"}`)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenRouteForbidden {
			t.Errorf("%s: %d %s, want 403 %s", route, got.Code, got.Body.String(), codeAPITokenRouteForbidden)
		}
	}
	if events := server.auditSince(t, before); len(events) != 0 {
		t.Errorf("a refused apply wrote lines: %+v", events)
	}
}

// readServedLogs joue une lecture de journaux que l'agent sert : la lecture
// est comptée seulement quand elle l'est (R-A4-18).
func (ts *testServer) readServedLogs(t *testing.T, machineID string, private ed25519.PrivateKey, containerID, bearer string) {
	t.Helper()
	if got := ts.readLogsByToken(t, machineID, private, containerID, bearer); got.Code != http.StatusOK {
		t.Fatalf("logs of %s: %d %s", containerID, got.Code, got.Body.String())
	}
}

// seedStagingContainerOn déclare un service de blog/staging sur la machine
// donnée, avec son conteneur ; il rend l'identifiant du conteneur.
func (b scopeBench) seedStagingContainerOn(t *testing.T, machineID string) string {
	t.Helper()
	name := "api-" + b.staging
	b.createService(t, directory.ServiceDefinition{
		MachineID: machineID, Name: "api", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: name, Image: "ghost", Version: "5.0", ContainerName: name}},
		EnvironmentID: b.staging,
	})
	observed := container.Observed{
		ContainerID: strings.Repeat("c", 64), Name: name, Group: "blog", Image: "ghost:5.0", ImageID: "sha256:" + strings.Repeat("1", 64),
		State: container.StateRunning, CreatedAt: testNow.Add(-48 * time.Hour),
	}
	report := container.Report{Engine: &container.EngineReport{Present: true, Version: "29.8.0", APIVersion: "1.56"}, Complete: true, Inventory: []container.Observed{observed}}
	if err := b.containers.Record(context.Background(), machineID, report); err != nil {
		t.Fatal(err)
	}
	return container.ID(machineID, observed.ContainerID)
}
