package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/auth/authtest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// callAsOperator joue une requête JSON comme le front, sous une session de
// l'opérateur ouverte avec ce mot de passe.
func callAsOperator(server *Server, method, path, password string, payload any) *httptest.ResponseRecorder {
	var body bytes.Buffer
	if payload != nil {
		_ = json.NewEncoder(&body).Encode(payload)
	}
	request := httptest.NewRequest(method, path, &body)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	signInRequest(server, request, testUsername, password)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

// latestAuditID est le dernier événement écrit : ce qui suit est du test.
func (ts *testServer) latestAuditID(t *testing.T) int64 {
	t.Helper()
	events, err := ts.db.ListAuditEvents(context.Background(), audit.Query{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		return 0
	}
	return events[0].ID
}

// auditSince rend les événements écrits après after, du plus ancien au plus
// récent.
func (ts *testServer) auditSince(t *testing.T, after int64) []audit.Event {
	t.Helper()
	events, err := ts.db.ListAuditEvents(context.Background(), audit.Query{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	since := []audit.Event{}
	for _, event := range events {
		if event.ID > after {
			since = append(since, event)
		}
	}
	slices.Reverse(since)
	return since
}

// isSecretDetailName reprend la règle du journal : un nom qui dit un secret,
// tel quel ou en suffixe.
func isSecretDetailName(name string) bool {
	for _, forbidden := range []string{"password", "token", "secret", "url"} {
		if name == forbidden || strings.HasSuffix(name, "_"+forbidden) {
			return true
		}
	}
	return false
}

// Chaque geste de l'opérateur, par l'API, va au journal sous son identité
// Basic ; aucun secret saisi ou tiré pendant ces gestes n'y paraît, ni en nom
// de détail ni en valeur.
func TestAudit_OperatorGesturesAreJournaledUnderTheirIdentityWithoutSecrets(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	mark := server.latestAuditID(t)
	const (
		channelURL     = "https://discord.com/api/webhooks/1/x"
		channelSecret  = "s3cret du canal"                     // gitleaks:allow -- faux secret de test
		channelSecret2 = "nouveau secret du canal"             // gitleaks:allow -- faux secret de test
		mailPassword   = "mot de passe du relais"              // gitleaks:allow -- faux secret de test
		newPassword    = "nouveau mot de passe de l interface" // gitleaks:allow -- faux secret de test
	)
	secrets := []string{channelURL, "webhooks/1", channelSecret, channelSecret2, mailPassword, newPassword, testPassword}
	expect := func(recorder *httptest.ResponseRecorder, code int) {
		t.Helper()
		if recorder.Code != code {
			t.Fatalf("status %d, want %d: %s", recorder.Code, code, recorder.Body.String())
		}
	}

	channel := channelRequest{Name: "salon ops", URL: channelURL, Format: "discord", Secret: channelSecret, MinSeverity: "attention", Enabled: true}
	created := callAsOperator(server.Server, http.MethodPost, "/api/alerts/channels", testPassword, channel)
	expect(created, http.StatusCreated)
	var createdChannel channelJSON
	decodeAPI(t, created, &createdChannel)
	channel.Secret = channelSecret2
	expect(callAsOperator(server.Server, http.MethodPut, fmt.Sprintf("/api/alerts/channels/%d", createdChannel.ID), testPassword, channel), http.StatusOK)

	job := callAsOperator(server.Server, http.MethodPost, "/api/jobs", testPassword, jobRequest{Name: "sauvegarde", MachineID: remoteID, IntervalMinutes: 60, GraceMinutes: 10})
	expect(job, http.StatusCreated)
	var createdJob jobJSON
	decodeAPI(t, job, &createdJob)
	first, err := server.db.GetHeartbeat(context.Background(), createdJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	expect(callAsOperator(server.Server, http.MethodPost, "/api/jobs/"+createdJob.ID+"/actions/regenerate-token", testPassword, emptyRequest{}), http.StatusNoContent)
	regenerated, err := server.db.GetHeartbeat(context.Background(), createdJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, first.Token, regenerated.Token)

	expect(callAsOperator(server.Server, http.MethodPost, "/api/probes", testPassword, probeRequest{Name: "api", Kind: "http", Target: "https://example.com/health", MachineID: remoteID}), http.StatusCreated)
	expect(callAsOperator(server.Server, http.MethodPost, "/api/directory/projects", testPassword, projectRequest{Name: "client-a", Title: "Client A"}), http.StatusCreated)
	expect(callAsOperator(server.Server, http.MethodPut, "/api/settings/mail", testPassword, mailSettingsRequest{
		Host: "smtp.exemple.fr", Port: 587, TLS: "starttls", Username: "ops", Password: mailPassword, From: "ops@exemple.fr",
	}), http.StatusOK)

	token := callAsOperator(server.Server, http.MethodPost, "/api/settings/api-tokens", testPassword, apiTokenRequest{Client: "test", Name: "inspecteur"})
	expect(token, http.StatusCreated)
	var apiToken apiTokenCreated
	decodeAPI(t, token, &apiToken)
	server.publicURL = "https://kagu.exemple.fr"
	enrollment := callAsOperator(server.Server, http.MethodPost, "/api/machines/tokens", testPassword, tokenRequest{Name: "vps-lyon-2", Set: "observe"})
	expect(enrollment, http.StatusCreated)
	var enrollmentToken tokenResponse
	decodeAPI(t, enrollment, &enrollmentToken)
	secrets = append(secrets, apiToken.Token, enrollmentToken.Token)

	expect(callAsOperator(server.Server, http.MethodPut, "/api/auth/password", testPassword, authPasswordRequest{Current: testPassword, Password: newPassword}), http.StatusOK)

	journal := callAsOperator(server.Server, http.MethodGet, "/api/audit?limit=200", newPassword, nil)
	expect(journal, http.StatusOK)
	for _, secret := range secrets {
		if secret != "" && strings.Contains(journal.Body.String(), secret) {
			t.Errorf("the journal leaks %q", secret)
		}
	}

	var actions []audit.Action
	for _, event := range server.auditSince(t, mark) {
		actions = append(actions, event.Action)
		// L'opérateur est nommé par sa session, son compte en nom lisible.
		if event.Actor.Kind != audit.ActorOperator || event.Actor.Label != testUsername || len(event.Actor.Name) != 16 {
			t.Errorf("%s: actor %+v, want the operator's session", event.Action, event.Actor)
		}
		for name := range event.Details {
			if isSecretDetailName(name) {
				t.Errorf("%s: detail %q names a secret", event.Action, name)
			}
		}
	}
	want := []audit.Action{
		audit.ChannelCreate, audit.ChannelUpdate, audit.HeartbeatCreate, audit.HeartbeatRegenerateToken,
		audit.ProbeCreate, audit.ProjectCreate, audit.SettingsUpdate, audit.APITokenCreate,
		audit.EnrollmentTokenCreate, audit.AuthChangePassword,
	}
	if !slices.Equal(actions, want) {
		t.Fatalf("actions %v\nwant %v", actions, want)
	}
}

// Le journal est une route de l'opérateur : sans identifiants, 401.
func TestAudit_ReadRequiresTheOperator(t *testing.T) {
	server := newTestServer(t)
	if got := callAs(server.Server, http.MethodGet, "/api/audit", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("without credentials: %d", got.Code)
	}
	if got := callAs(server.Server, http.MethodGet, "/api/audit", testUsername, testPassword); got.Code != http.StatusOK {
		t.Fatalf("with credentials: %d %s", got.Code, got.Body.String())
	}
}

// Une page s'arrête à la limite et dit où reprendre ; un filtre par objet
// ne rend que cet objet ; un paramètre illisible est refusé.
func TestAudit_PagesFiltersAndRefusesABadQuery(t *testing.T) {
	server := newTestServer(t)
	mark := server.latestAuditID(t)
	var ids []string
	for _, name := range []string{"client-a", "client-b", "client-c"} {
		var project projectJSON
		decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: name}), &project)
		ids = append(ids, project.ID)
	}
	var first auditResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit?limit=2", nil), &first)
	if len(first.Events) != 2 || first.NextBefore == nil || first.Events[0].ObjectID != ids[2] || first.Events[0].ActorKind != "operator" {
		t.Fatalf("first page: %+v", first)
	}
	var second auditResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, fmt.Sprintf("/api/audit?limit=2&before=%d", *first.NextBefore), nil), &second)
	if len(second.Events) == 0 || second.Events[0].ObjectID != ids[0] {
		t.Fatalf("second page: %+v", second)
	}
	var filtered auditResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit?object_kind=project&object_id="+ids[1], nil), &filtered)
	if len(filtered.Events) != 1 || filtered.Events[0].ObjectID != ids[1] || filtered.Events[0].Action != string(audit.ProjectCreate) || filtered.NextBefore != nil {
		t.Fatalf("filtered: %+v", filtered)
	}
	if filtered.Events[0].ID <= mark || filtered.Events[0].ObjectName != "client-b" || filtered.Events[0].Details == nil {
		t.Fatalf("event: %+v", filtered.Events[0])
	}
	for _, query := range []string{"limit=abc", "limit=0", "before=-1", "object_kind=nope"} {
		got := callAPI(server.Server, http.MethodGet, "/api/audit?"+query, nil)
		if got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadQuery {
			t.Errorf("%s: %d %s", query, got.Code, got.Body.String())
		}
	}
}

// L'histoire d'un ancien jeton du MCP reste suivable : ses sortes d'objet
// sont refusées nulle part, même si plus rien ne les écrit.
func TestAudit_LegacyObjectKindsCanStillBeFollowed(t *testing.T) {
	server := newTestServer(t)
	for _, kind := range audit.LegacyObjectKinds() {
		if got := callAPI(server.Server, http.MethodGet, "/api/audit?object_kind="+string(kind), nil); got.Code != http.StatusOK {
			t.Errorf("%s: %d %s", kind, got.Code, got.Body.String())
		}
	}
}

// Un geste appelé sans acteur dans son contexte n'est pas tu : il est écrit
// sous « unknown », et c'est ce que le journal montre.
func TestAudit_GestureWithoutActorIsJournaledAsUnknown(t *testing.T) {
	server := newTestServer(t)
	mark := server.latestAuditID(t)
	if _, err := server.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "orphelin"}); err != nil {
		t.Fatal(err)
	}
	events := server.auditSince(t, mark)
	if len(events) != 1 || events[0].Actor.Kind != audit.ActorUnknown {
		t.Fatalf("events: %+v", events)
	}
}

// À la première configuration, un en-tête Basic, qu'aucun mode ne lit, ne
// nomme pas l'opérateur : l'activation est journalisée sous un opérateur sans
// nom, le compte créé se lit dans les détails.
func TestAudit_UnverifiedBasicHeaderNamesNobody(t *testing.T) {
	server := newFirstSetupServer(t)
	setupCode := authtest.SetupCode(t, server.operator)
	mark := server.latestAuditID(t)
	body := `{"mode":"native","setup_code":"` + setupCode + `","username":"lucas","password":"une phrase assez longue"}`
	request := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(body))
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	request.SetBasicAuth("quelqu-un", "rien")
	request.TLS = &tls.ConnectionState{}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", recorder.Code, recorder.Body.String())
	}
	// L'activation révoque aussi les jetons d'API : deux gestes, le même acteur.
	events := server.auditSince(t, mark)
	if len(events) != 2 || events[0].Action != audit.AuthEnable || events[0].Details["username"] != "lucas" || events[1].Action != audit.APITokenRevoke {
		t.Fatalf("events: %+v", events)
	}
	for _, event := range events {
		if event.Actor != audit.Operator("") || strings.Contains(fmt.Sprint(event.Details), "une phrase") {
			t.Fatalf("event: %+v", event)
		}
	}
}

// La page du journal est figée dans testdata/audit.golden.json : le front en
// relit les clés (api/contract.test.ts).
func TestAudit_ReadMatchesGolden(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedAudit(t)
	got := callAPI(server.Server, http.MethodGet, "/api/audit?limit=2", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("status %d: %s", got.Code, got.Body.String())
	}
	goldentest.Compare(t, filepath.Join("testdata", "audit.golden.json"), normalize(got.Body.String()))
}

// La page du journal sait combien de canaux le reçoivent et combien de ses
// envois échouent. Le serveur de test ne branche pas l'envoi : les
// livraisons réservées restent en attente, rien ne part ni n'échoue seul.
func TestAPI_AuditForwarding_CountsChannelsAndFailures(t *testing.T) {
	server := newTestServer(t)
	var none auditForwardingJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit/forwarding", nil), &none)
	if none.Channels != 0 || none.Failing != 0 {
		t.Fatalf("before any channel: %+v", none)
	}

	var channel channelJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/alerts/channels", map[string]any{
		"name": "journal", "url": "http://127.0.0.1:9/hook", "format": "json", "min_severity": "attention", "receives_audit": true, "enabled": true,
	}), &channel)
	if !channel.ReceivesAudit {
		t.Fatalf("the channel must read back as receiving the audit log: %+v", channel)
	}
	recorder := callAPI(server.Server, http.MethodGet, "/api/audit/forwarding", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	goldentest.Compare(t, filepath.Join("testdata", "audit_forwarding.golden.json"), normalize(recorder.Body.String()))

	// Un geste de plus réserve une livraison ; la noter en échec la compte.
	callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a"})
	pending, err := server.db.ListPendingAuditDeliveries(context.Background())
	if err != nil || len(pending) == 0 {
		t.Fatalf("pending deliveries: %v, %v", pending, err)
	}
	failed := pending[0]
	failed.Status = alert.DeliveryFailed
	failed.UpdatedAt = testNow
	failed.NextAttemptAt = testNow.Add(5 * time.Second)
	if err := server.db.UpdateAuditDelivery(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	var failing auditForwardingJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit/forwarding", nil), &failing)
	if failing.Channels != 1 || failing.Failing != 1 {
		t.Fatalf("after a failure: %+v", failing)
	}
}

func TestAudit_ForwardingRequiresTheOperator(t *testing.T) {
	server := newTestServer(t)
	if got := callAs(server.Server, http.MethodGet, "/api/audit/forwarding", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("without credentials: %d", got.Code)
	}
}

// seedAudit pose les deux derniers événements du journal, à identifiants
// fixes : la page rendue est figée sur eux.
func (ts *testServer) seedAudit(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	ts.journal.Record(audit.WithActor(ctx, audit.Operator("lucas")), audit.Event{
		Action: audit.ProbePause, ObjectID: "5ec0be5ec0be5ec0", ObjectName: "api interne",
		Details: audit.Details{"kind": "http", "machine_id": remoteID},
	})
	ts.journal.Record(audit.WithActor(ctx, audit.API("tok0000000000001", "agent-veille", "")), audit.Event{
		Action: audit.MuteCreate, ObjectID: "1", ObjectName: "vps-paris-1",
		Details: audit.Details{"target_kind": "machine", "reason": "maintenance"},
	})
}

// Un geste de jeton se lit « jeton · nom · pour qui » : le nom est recopié à
// l'écriture, le jeton révoqué le garde sur ses anciens gestes, et le geste
// de l'opérateur n'a pas de libellé qui le ferait prendre pour un jeton.
func TestAudit_TokenGestureKeepsTheTokenNameAfterRevocation(t *testing.T) {
	server := newTestServer(t)
	bearer, token := server.issueWriteToken(t, "agent-veille", "probe.pause")
	created := server.createProbeVia(t, probeRequest{Name: "site", Kind: "http", Target: "https://a.fr/", MachineID: machine.LocalID})
	if got := callBearerWith(server.Server, http.MethodPost, "/api/probes/"+created.ID+"/actions/pause", bearer, "", onBehalfOfHeader, "alice-sub"); got.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", got.Code, got.Body.String())
	}
	if err := server.apiTokens.Revoke(context.Background(), token.ID); err != nil {
		t.Fatal(err)
	}

	var page auditResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit?actor_kind=api&object_kind=probe", nil), &page)
	if len(page.Events) != 1 {
		t.Fatalf("events %+v", page.Events)
	}
	event := page.Events[0]
	if event.ActorKind != "api" || event.ActorName != token.ID || event.ActorLabel == nil || *event.ActorLabel != "agent-veille" || event.Details["on_behalf_of"] != "alice-sub" {
		t.Fatalf("event %+v", event)
	}

	var operated auditResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit?actor_kind=operator", nil), &operated)
	if len(operated.Events) == 0 {
		t.Fatal("no operator event")
	}
	for _, own := range operated.Events {
		if own.ActorKind != "operator" || own.ActorLabel == nil || *own.ActorLabel != testUsername || own.Details["on_behalf_of"] != "" {
			t.Fatalf("operator event %+v", own)
		}
	}
}

// Le filtre par genre et la recherche (nom du jeton, « pour qui ») passent
// par la requête ; un genre inconnu ou une recherche démesurée est refusé.
func TestAudit_FilterByActorKindAndSearch(t *testing.T) {
	server := newTestServer(t)
	server.seedAudit(t)
	read := func(query string) auditResponse {
		t.Helper()
		var page auditResponse
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/audit?"+query, nil), &page)
		return page
	}
	if page := read("actor_kind=api"); len(page.Events) != 1 || page.Events[0].Action != "mute.create" {
		t.Fatalf("api only: %+v", page.Events)
	}
	if page := read("actor=VEILLE"); len(page.Events) != 1 || page.Events[0].ActorKind != "api" {
		t.Fatalf("by token name: %+v", page.Events)
	}
	if page := read("actor=lucas&actor_kind=operator"); len(page.Events) != 1 || page.Events[0].ActorKind != "operator" {
		t.Fatalf("by operator name: %+v", page.Events)
	}
	if page := read("actor_kind=rule"); len(page.Events) != 0 {
		t.Fatalf("rule: %+v", page.Events)
	}
	for _, bad := range []string{"actor_kind=robot", "actor=" + strings.Repeat("a", maxActorSearchRunes+1)} {
		if got := callAPI(server.Server, http.MethodGet, "/api/audit?"+bad, nil); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, got.Code)
		}
	}
}
