package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// callBearerBody est callBearerWith avec un corps JSON.
func callBearerBody(server *Server, method, path, bearer, body string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Authorization", "Bearer "+bearer)
	request.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Add(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

// askDeletion fait demander par un jeton la suppression d'une machine et rend
// la réponse du serveur.
func (ts *testServer) askDeletion(t *testing.T, bearer, machineID string) verbRequestReplyJSON {
	t.Helper()
	got := callBearerBody(ts.Server, http.MethodDelete, "/api/machines/"+machineID, bearer, "", onBehalfOfHeader, "alice-sub")
	if got.Code != http.StatusAccepted {
		t.Fatalf("ask: %d %s", got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	return reply
}

// fileVerbRequest dépose, au nom du premier jeton, une demande de suppression
// pour la machine : de quoi figer la lecture des demandes.
func (ts *testServer) fileVerbRequest(t *testing.T, machineID string) {
	t.Helper()
	tokens, err := ts.apiTokens.List(context.Background())
	if err != nil || len(tokens) == 0 {
		t.Fatalf("tokens: %v %v", tokens, err)
	}
	_, err = ts.requests.Submit(context.Background(), verbrequest.Submission{
		Verb: "machine.delete", ObjectName: "vps-paris-1", Params: map[string]string{"id": machineID},
		TokenID: tokens[0].ID, TokenName: tokens[0].Name, OnBehalfOf: "alice-sub",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (ts *testServer) machineExists(t *testing.T, id string) bool {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/machines/"+id, nil)
	return got.Code == http.StatusOK
}

func (ts *testServer) pendingRequests(t *testing.T) []verbRequestJSON {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/verb-requests", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("list: %d %s", got.Code, got.Body.String())
	}
	var response verbRequestsResponse
	decodeAPI(t, got, &response)
	return response.Requests
}

// Q1 : un jeton qui porte le verbe n'exécute jamais. Il reçoit 202 avec
// l'identifiant de la demande, la machine reste, et l'audit nomme le jeton et
// pour qui il appelle.
func TestVerbRequests_ATokenAsksAndNothingIsDeleted(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
	before := server.latestAuditID(t)

	reply := server.askDeletion(t, bearer, remoteID)

	if reply.Verb != "machine.delete" || reply.State != "awaiting_confirmation" || reply.RequestID == "" || !reply.ExpiresAt.After(testNow) {
		t.Fatalf("reply %+v", reply)
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("a token deleted a machine without a confirmation")
	}
	events := server.auditSince(t, before)
	if len(events) != 1 || events[0].Action != audit.VerbRequest {
		t.Fatalf("audit %+v, want a single verb.request", events)
	}
	event := events[0]
	if event.Actor.Kind != audit.ActorAPI || event.Actor.Name != token.ID || event.ObjectID != reply.RequestID ||
		event.Details["verb"] != "machine.delete" || event.Details["object_id"] != remoteID || event.Details["on_behalf_of"] != "alice-sub" {
		t.Fatalf("event %+v", event)
	}
	pending := server.pendingRequests(t)
	if len(pending) != 1 || pending[0].ID != reply.RequestID || pending[0].Object.Name != "vps-paris-1" ||
		pending[0].TokenName != "agent" || pending[0].OnBehalfOf != "alice-sub" {
		t.Fatalf("pending %+v", pending)
	}
}

// Un jeton qui ne porte pas le verbe est refusé comme pour tout verbe : pas de
// demande déposée.
func TestVerbRequests_ATokenWithoutTheVerbFilesNothing(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "muet", "probe.pause")
	got := callBearerBody(server.Server, http.MethodDelete, "/api/machines/"+remoteID, bearer, "")
	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenVerbForbidden {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a request was filed without the verb")
	}
}

// Confirmer, refuser et lire les demandes sont des gestes d'opérateur : un
// jeton, même plein, les reçoit en 403, sa propre demande comprise.
func TestVerbRequests_ATokenCannotConfirmRejectOrRead(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "plein", allVerbIDs()...)
	reply := server.askDeletion(t, bearer, remoteID)
	for _, target := range []struct{ method, path string }{
		{http.MethodPost, "/api/verb-requests/" + reply.RequestID + "/actions/confirm"},
		{http.MethodPost, "/api/verb-requests/" + reply.RequestID + "/actions/reject"},
		{http.MethodGet, "/api/verb-requests"},
	} {
		got := callBearerBody(server.Server, target.method, target.path, bearer, "")
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenRouteForbidden {
			t.Errorf("%s %s: %d %s", target.method, target.path, got.Code, got.Body.String())
		}
	}
	if !server.machineExists(t, remoteID) || len(server.pendingRequests(t)) != 1 {
		t.Fatal("the request did not stay untouched")
	}
}

// Confirmer rejoue la route d'opérateur avec les paramètres gardés : la
// machine demandée part, pas une autre ; l'audit nomme l'opérateur, la demande
// et pour qui le jeton appelait. Une seconde confirmation est refusée.
func TestVerbRequests_ConfirmReplaysTheKeptParametersUnderTheOperator(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	const otherID = "99999999-2222-4333-8444-555555555555"
	server.enroll(t, "vps-lyon-2", otherID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)
	before := server.latestAuditID(t)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)

	if got.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if server.machineExists(t, remoteID) || !server.machineExists(t, otherID) {
		t.Fatal("confirming did not delete exactly the requested machine")
	}
	var deletion *audit.Event
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.MachineDelete {
			deletion = &event
		}
	}
	if deletion == nil {
		t.Fatal("no machine.delete in the audit")
	}
	if deletion.Actor.Kind != audit.ActorOperator || deletion.ObjectID != remoteID ||
		deletion.Details["request_id"] != reply.RequestID || deletion.Details["on_behalf_of"] != "alice-sub" {
		t.Fatalf("event %+v", *deletion)
	}
	if again := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil); again.Code != http.StatusConflict || errorCode(t, again) != "verb_request.already_decided" {
		t.Fatalf("second confirm: %d %s", again.Code, again.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a confirmed request still waits")
	}
}

// Refuser n'écrit rien d'autre que le refus : la machine reste, la demande
// quitte la liste, et elle ne se confirme plus.
func TestVerbRequests_RejectWritesNothingButTheRefusal(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)
	before := server.latestAuditID(t)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/reject", nil)

	if got.Code != http.StatusNoContent {
		t.Fatalf("reject: %d %s", got.Code, got.Body.String())
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("rejecting deleted the machine")
	}
	events := server.auditSince(t, before)
	if len(events) != 1 || events[0].Action != audit.VerbReject || events[0].Actor.Kind != audit.ActorOperator || events[0].ObjectID != reply.RequestID {
		t.Fatalf("audit %+v, want a single verb.reject by the operator", events)
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a rejected request still waits")
	}
	if again := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil); again.Code != http.StatusConflict {
		t.Fatalf("confirm after reject: %d", again.Code)
	}
}

// Passé le délai de quinze minutes, la demande est échue : elle ne se
// confirme plus, la machine reste, et l'échéance s'écrit au journal.
func TestVerbRequests_AnExpiredRequestIsRefusedAndAudited(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)
	server.requests.SetClock(func() time.Time { return testNow.Add(verbrequest.TTL + time.Second) })
	before := server.latestAuditID(t)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)

	if got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.expired" {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("an expired request deleted the machine")
	}
	events := server.auditSince(t, before)
	if len(events) != 1 || events[0].Action != audit.VerbExpire || events[0].Actor.Kind != audit.ActorRule || events[0].ObjectID != reply.RequestID {
		t.Fatalf("audit %+v, want a single verb.expire by a rule", events)
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("an expired request still waits")
	}
}

// Une demande à confirmer qui échoue au rejeu (la machine porte un lien) rend
// à l'opérateur le refus de la route, avec son plan, et ne se rejoue pas.
func TestVerbRequests_AFailingReplayShowsTheRefusalOfTheRoute(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.createProbeVia(t, probeRequest{Name: "site", Kind: "http", Target: "https://a.fr/", MachineID: remoteID})
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)

	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"plan"`) {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("a refused replay deleted the machine")
	}
	if again := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil); again.Code != http.StatusConflict || errorCode(t, again) != "verb_request.already_decided" {
		t.Fatalf("a confirmed request replayed: %d %s", again.Code, again.Body.String())
	}
}

// Le même jeton qui redemande la même chose retrouve sa demande ; une machine
// inconnue n'en dépose aucune ; un champ que le verbe ne déclare pas est refusé.
func TestVerbRequests_RepeatedUnknownAndMalformedRequests(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	first := server.askDeletion(t, bearer, remoteID)
	second := server.askDeletion(t, bearer, remoteID)
	if first.RequestID != second.RequestID || len(server.pendingRequests(t)) != 1 {
		t.Fatalf("repeated: %s then %s", first.RequestID, second.RequestID)
	}
	events := server.auditSince(t, 0)
	requested := 0
	for _, event := range events {
		if event.Action == audit.VerbRequest {
			requested++
		}
	}
	if requested != 1 {
		t.Fatalf("%d verb.request events for one request", requested)
	}
	if got := callBearerBody(server.Server, http.MethodDelete, "/api/machines/inconnue", bearer, ""); got.Code != http.StatusNotFound {
		t.Fatalf("unknown machine: %d", got.Code)
	}
	for name, body := range map[string]string{"unknown field": `{"purge":true}`, "not an object": `[1]`, "not json": `oups`} {
		if got := callBearerBody(server.Server, http.MethodDelete, "/api/machines/"+remoteID, bearer, body); got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadJSON {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	if len(server.pendingRequests(t)) != 1 {
		t.Fatal("a refused request was filed")
	}
}

// Révoquer le jeton emporte ses demandes : un jeton volé puis révoqué ne
// laisse rien à confirmer.
func TestVerbRequests_RevokingTheTokenDropsItsRequests(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletion(t, bearer, remoteID)
	if got := callAPI(server.Server, http.MethodDelete, "/api/settings/api-tokens/"+token.ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", got.Code, got.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a revoked token left a request")
	}
	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)
	if got.Code != http.StatusNotFound || !server.machineExists(t, remoteID) {
		t.Fatalf("confirm: %d, machine kept: %v", got.Code, server.machineExists(t, remoteID))
	}
}

// Le bouton de l'écran reste direct : l'opérateur qui supprime une machine
// n'attend la confirmation de personne.
func TestVerbRequests_TheOperatorDeletesDirectly(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", got.Code, got.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("an operator deletion filed a request")
	}
}

// Le registre le dit : le verbe est offert au jeton comme verbe à
// confirmation, sans inverse.
func TestVerbRequests_TheTokenReadsThatTheVerbNeedsAConfirmation(t *testing.T) {
	server := newTestServer(t)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete", "probe.pause")
	got := callBearerWith(server.Server, http.MethodGet, "/api/token/verbs", bearer, "")
	var reply tokenVerbsResponse
	decodeAPI(t, got, &reply)
	found := map[string]tokenVerbJSON{}
	for _, offered := range reply.Verbs {
		found[offered.ID] = offered
	}
	deletion := found["machine.delete"]
	if !deletion.Confirm || deletion.Method != http.MethodDelete || deletion.Path != "/api/machines/{id}" || deletion.Reverse != "" || !strings.Contains(deletion.Summary, "15") {
		t.Fatalf("machine.delete: %+v", deletion)
	}
	if found["probe.pause"].Confirm {
		t.Fatal("probe.pause asks for a confirmation")
	}
}

// La portée d'un jeton vaut aussi pour la demande : un jeton limité à une
// autre machine n'en dépose aucune sur celle-ci.
func TestVerbRequests_AReachLimitedTokenCannotAskForAnotherMachine(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	cleartext, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{
		Client: "test", Name: "limité", Scope: apitoken.ScopeWrite, Verbs: []string{"machine.delete"},
		Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{"local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := callBearerBody(server.Server, http.MethodDelete, "/api/machines/"+remoteID, cleartext, "")
	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenOutOfScope {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a request was filed out of scope")
	}
}

// askDeletionWith fait demander la suppression avec un corps : keep_history est
// le seul champ du verbe.
func (ts *testServer) askDeletionWith(t *testing.T, bearer, machineID, body string) verbRequestReplyJSON {
	t.Helper()
	got := callBearerBody(ts.Server, http.MethodDelete, "/api/machines/"+machineID, bearer, body, onBehalfOfHeader, "alice-sub")
	if got.Code != http.StatusAccepted {
		t.Fatalf("ask: %d %s", got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	return reply
}

// L'opérateur voit ce qu'il va confirmer : le corps déposé par le jeton, tel
// que la confirmation le rejouera ({} quand le jeton n'a rien envoyé).
func TestVerbRequests_TheOperatorSeesTheBodyTheTokenSent(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	const otherID = "99999999-2222-4333-8444-555555555555"
	server.enroll(t, "vps-lyon-2", otherID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	kept := server.askDeletionWith(t, bearer, remoteID, `{"keep_history": true}`)
	bare := server.askDeletionWith(t, bearer, otherID, "")

	bodies := map[string]string{}
	for _, request := range server.pendingRequests(t) {
		bodies[request.ID] = string(request.Body)
	}
	if bodies[kept.RequestID] != `{"keep_history":true}` || bodies[bare.RequestID] != `{}` {
		t.Fatalf("bodies %v", bodies)
	}
}

// Confirmer une demande keep_history rejoue exactement ce corps : la machine
// reste, archivée, l'audit porte agent.revoke sous l'opérateur avec la
// demande et le jeton, jamais machine.delete.
func TestVerbRequests_ConfirmingKeepHistoryArchivesTheMachine(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletionWith(t, bearer, remoteID, `{"keep_history":true}`)
	before := server.latestAuditID(t)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)

	if got.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	var archived machineJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/machines/"+remoteID, nil), &archived)
	if archived.Agent == nil || archived.Agent.RevokedAt == nil {
		t.Fatalf("machine %+v, want archived", archived)
	}
	var revoke *audit.Event
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.MachineDelete {
			t.Fatalf("machine.delete audited for an archive: %+v", event)
		}
		if event.Action == audit.AgentRevoke {
			revoke = &event
		}
	}
	if revoke == nil || revoke.Actor.Kind != audit.ActorOperator || revoke.Details["request_id"] != reply.RequestID || revoke.Details["on_behalf_of"] != "alice-sub" {
		t.Fatalf("revoke event %+v", revoke)
	}
}

// Un champ du bon nom mais du mauvais type est déposé (le registre ne type
// pas les champs) ; à la confirmation la route d'opérateur le refuse en 400,
// l'opérateur voit l'échec, et rien n'est retiré.
func TestVerbRequests_AWrongTypedFieldIsRefusedByTheRouteAtConfirmation(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, _ := server.issueWriteToken(t, "agent", "machine.delete")
	reply := server.askDeletionWith(t, bearer, remoteID, `{"keep_history":"oui"}`)

	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)

	if got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadJSON {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if !server.machineExists(t, remoteID) {
		t.Fatal("a refused replay removed the machine")
	}
}

// Une demande déposée avec un verbe que le registre ne propose plus (comme
// restic.backup.create, retiré par le ticket #374) est refusée à la
// confirmation, avec une raison lisible : pas d'erreur interne, rien n'est
// rejoué, et elle ne reste pas en attente.
func TestVerbRequests_ConfirmingARequestOfARemovedVerbRefusesItAndReplaysNothing(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	_, token := server.issueWriteToken(t, "agent", "machine.delete")
	request, err := server.requests.Submit(context.Background(), verbrequest.Submission{
		Verb: "restic.backup.create", ObjectName: "vps-paris-1", Params: map[string]string{"id": remoteID},
		Body: `{"name":"x","scope":"service"}`, TokenID: token.ID, TokenName: token.Name, OnBehalfOf: "alice-sub",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+request.ID+"/actions/confirm", nil)
	if got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.verb_removed" {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if pending, _ := server.requests.ListPending(context.Background()); len(pending) != 0 {
		t.Fatalf("still pending: %+v", pending)
	}
	if again := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+request.ID+"/actions/confirm", nil); again.Code != http.StatusConflict || errorCode(t, again) != "verb_request.already_decided" {
		t.Fatalf("again: %d %s", again.Code, again.Body.String())
	}
	if !strings.Contains(callAPI(server.Server, http.MethodGet, "/api/audit?limit=100", nil).Body.String(), "verb.reject") {
		t.Error("the refusal is not in the audit")
	}
}

// confirmRequest confirme la demande comme le bouton de l'écran.
func (ts *testServer) confirmRequest(id string) *httptest.ResponseRecorder {
	return callAPI(ts.Server, http.MethodPost, "/api/verb-requests/"+id+"/actions/confirm", nil)
}

// requireLapsed vérifie qu'une confirmation a clos la demande « caduque » :
// 409, la machine reste, la demande ne attend plus, l'audit garde la clôture,
// et une seconde confirmation la voit décidée.
func (ts *testServer) requireLapsed(t *testing.T, requestID string, before int64) {
	t.Helper()
	got := ts.confirmRequest(requestID)
	if got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.lapsed" {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if !ts.machineExists(t, remoteID) {
		t.Fatal("a lapsed request deleted the machine")
	}
	if len(ts.pendingRequests(t)) != 0 {
		t.Fatal("a lapsed request still waits")
	}
	lapsed := 0
	for _, event := range ts.auditSince(t, before) {
		switch event.Action {
		case audit.VerbLapse:
			lapsed++
			if event.ObjectID != requestID || event.Actor.Kind != audit.ActorOperator {
				t.Fatalf("event %+v", event)
			}
		case audit.MachineDelete:
			t.Fatalf("a lapsed request replayed: %+v", event)
		}
	}
	if lapsed != 1 {
		t.Fatalf("%d verb.lapse events, want 1", lapsed)
	}
	if again := ts.confirmRequest(requestID); again.Code != http.StatusConflict || errorCode(t, again) != "verb_request.already_decided" {
		t.Fatalf("confirm after lapse: %d %s", again.Code, again.Body.String())
	}
}

// R-A4-16 : confirmer rejoue la demande sous le jeton qui l'a déposée ; sa
// portée rétrécie ou son échéance passée avant la confirmation rend la demande
// caduque, et rien n'est rejoué.
func TestR_A4_16(t *testing.T) {
	t.Run("a reach narrowed before the confirmation lapses the request", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
		reply := server.askDeletion(t, bearer, remoteID)
		if _, err := server.apiTokens.SetReach(context.Background(), token.ID, apitoken.Reach{OnlyMachines: true, Machines: []string{"local"}}); err != nil {
			t.Fatal(err)
		}
		server.requireLapsed(t, reply.RequestID, server.latestAuditID(t))
	})
	t.Run("an expired token lapses the request", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		days := 30
		bearer, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{
			Client: "test", Name: "court", Scope: apitoken.ScopeWrite, Verbs: []string{"machine.delete"}, Days: &days,
		})
		if err != nil {
			t.Fatal(err)
		}
		reply := server.askDeletion(t, bearer, remoteID)
		server.apiTokens.SetClock(func() time.Time { return testNow.Add(31 * 24 * time.Hour) })
		server.requireLapsed(t, reply.RequestID, server.latestAuditID(t))
	})
	t.Run("a token still holding is replayed", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
		reply := server.askDeletion(t, bearer, remoteID)
		if _, err := server.apiTokens.SetReach(context.Background(), token.ID, apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}}); err != nil {
			t.Fatal(err)
		}
		if got := server.confirmRequest(reply.RequestID); got.Code != http.StatusNoContent || server.machineExists(t, remoteID) {
			t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
		}
	})
	t.Run("the replayed handler sees the token that filed the request", func(t *testing.T) {
		server := newTestServer(t)
		serviceID := deploySetup(t, server, "observe,docker.deploy,docker.update")
		token := apitoken.Token{ID: "tok-1", Name: "agent", Scope: apitoken.ScopeWrite}
		request := verbrequest.Request{ID: "req-1", Verb: "service.deploy", Params: map[string]string{"id": serviceID}, Body: `{"variables":{"A":"b"}}`, OnBehalfOf: "alice-sub"}
		person := httptest.NewRequest(http.MethodPost, "/api/verb-requests/req-1/actions/confirm", nil)
		person = person.WithContext(audit.WithActor(person.Context(), audit.Operator("lucas")))

		replay, err := verbReplayOf(person.Context(), request, token, http.MethodPost, "/api/directory/services/{id}/actions/deploy")
		if err != nil {
			t.Fatal(err)
		}

		// Un champ réservé à la personne se juge dans le vrai handler par
		// apiTokenFrom : l'acteur est la personne, il laisserait passer.
		got := httptest.NewRecorder()
		server.deployService(got, replay)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeVariablesFromToken {
			t.Fatalf("replay: %d %s, the token was not in the context", got.Code, got.Body.String())
		}
		if seen, _ := apiTokenFrom(replay.Context()); seen.ID != token.ID {
			t.Fatalf("token %+v", seen)
		}
		if actor := audit.ActorFrom(replay.Context()); actor.Kind != audit.ActorOperator || actor.Name != "lucas" || actor.OnBehalfOf != "alice-sub" {
			t.Fatalf("actor %+v", actor)
		}
		if replay.PathValue("id") != serviceID || replay.URL.Path != "/api/directory/services/"+serviceID+"/actions/deploy" {
			t.Fatalf("replay %s %q", replay.URL.Path, replay.PathValue("id"))
		}
	})
}

// R-GESTE-8 : confirmer une demande la rejoue sous le jeton qui l'a déposée ;
// un jeton révoqué rend sa demande caduque, sans rejeu.
func TestR_GESTE_8(t *testing.T) {
	t.Run("a revoked token leaves nothing to confirm", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
		reply := server.askDeletion(t, bearer, remoteID)
		if got := callAPI(server.Server, http.MethodDelete, "/api/settings/api-tokens/"+token.ID, nil); got.Code != http.StatusNoContent {
			t.Fatalf("revoke: %d %s", got.Code, got.Body.String())
		}
		if got := server.confirmRequest(reply.RequestID); got.Code != http.StatusNotFound || !server.machineExists(t, remoteID) {
			t.Fatalf("confirm: %d, machine kept: %v", got.Code, server.machineExists(t, remoteID))
		}
	})
	t.Run("a token that lost its scope is not replayed", func(t *testing.T) {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		const otherID = "99999999-2222-4333-8444-555555555555"
		server.enroll(t, "vps-lyon-2", otherID)
		bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
		reply := server.askDeletion(t, bearer, remoteID)
		if _, err := server.apiTokens.SetReach(context.Background(), token.ID, apitoken.Reach{OnlyMachines: true, Machines: []string{otherID}}); err != nil {
			t.Fatal(err)
		}
		server.requireLapsed(t, reply.RequestID, server.latestAuditID(t))
		if !server.machineExists(t, otherID) {
			t.Fatal("the other machine was deleted")
		}
	})
	// R-A4-2 : un verbe passé au niveau 3 ou 4 entre le dépôt et la
	// confirmation est fermé aux jetons ; sa demande est refusée, rien n'est
	// rejoué.
	for _, level := range []int{3, 4} {
		t.Run(fmt.Sprintf("a verb raised to level %d is refused at confirmation", level), func(t *testing.T) {
			gesture, lowered, raised := raisedWitness(t, verb.Default, level)

			useRegistry(t, lowered)
			server := newTestServer(t)
			server.enroll(t, "vps-paris-1", remoteID)
			bearer, _ := server.issueWriteToken(t, "agent", gesture.ID)
			asked := callBearerBody(server.Server, http.MethodPut, witnessPath, bearer, witnessBody, onBehalfOfHeader, "alice-sub")
			if asked.Code != http.StatusAccepted {
				t.Fatalf("ask: %d %s", asked.Code, asked.Body.String())
			}
			var reply verbRequestReplyJSON
			decodeAPI(t, asked, &reply)
			useRegistry(t, raised)
			before := server.latestAuditID(t)

			got := server.confirmRequest(reply.RequestID)

			if got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.verb_removed" {
				t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
			}
			rejected := 0
			for _, event := range server.auditSince(t, before) {
				switch event.Action {
				case audit.VerbReject:
					rejected++
					if event.ObjectID != reply.RequestID {
						t.Fatalf("event %+v", event)
					}
				case audit.MachineUpdateLast:
					t.Fatalf("a closed verb was replayed: %+v", event)
				}
			}
			if rejected != 1 {
				t.Fatalf("%d verb.reject events, want 1", rejected)
			}
			if len(server.pendingRequests(t)) != 0 {
				t.Fatal("the refused request still waits")
			}
		})
	}
}

// R-A4-7 : la demande d'une restauration montre l'instantané et le chemin que
// le jeton a posés, chacun avec son libellé ; un verbe que le registre ne
// connaît plus n'a aucun champ libellé, l'écran montre son corps brut.
func TestR_A4_7(t *testing.T) {
	server := newTestServer(t)
	_, token := server.issueWriteToken(t, "agent", verb.RestoreResticBackup)
	file := func(id, body string) {
		t.Helper()
		_, err := server.requests.Submit(context.Background(), verbrequest.Submission{
			Verb: id, ObjectName: "nas", Params: map[string]string{"id": remoteID, "backup": "b1"}, Body: body,
			TokenID: token.ID, TokenName: token.Name,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	file(verb.RestoreResticBackup, `{"path":"/srv/copie","snapshot":"abc123"}`)
	file("verb.retired", `{"secret":"x"}`)
	file(verb.AddServiceAddress, `{"path":"/","host":"x.example.org"}`)

	byVerb := map[string]verbRequestJSON{}
	for _, request := range server.pendingRequests(t) {
		byVerb[request.Verb] = request
	}
	restore := byVerb[verb.RestoreResticBackup].Fields
	want := []verbRequestFieldJSON{{Name: "snapshot", Label: "Instantané", Value: "abc123"}, {Name: "path", Label: "Chemin", Value: "/srv/copie"}}
	if !slices.Equal(restore, want) {
		t.Errorf("restore fields %+v, want %+v", restore, want)
	}
	address := byVerb[verb.AddServiceAddress].Fields
	wantAddress := []verbRequestFieldJSON{{Name: "host", Label: "Hôte", Value: "x.example.org"}, {Name: "path", Label: "Chemin", Value: "/"}}
	if !slices.Equal(address, wantAddress) {
		t.Errorf("address fields %+v, want %+v", address, wantAddress)
	}
	retired := byVerb["verb.retired"]
	if len(retired.Fields) != 0 || string(retired.Body) != `{"secret":"x"}` {
		t.Errorf("a verb the registry does not know: fields %+v, body %s", retired.Fields, retired.Body)
	}
}

// R-G2-9 : trois demandes refusées par la personne suspendent le jeton ; la
// quatrième reçoit 429 verb_request.suspended ; « Relancer » la laisse passer.
// Un jeton ne se relance pas lui-même, et la ligne du jeton dit la suspension.
func TestR_G2_9_ThreeRefusalsSuspendTheTokenUntilTheOperatorResumesIt(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearer, token := server.issueWriteToken(t, "agent", "machine.delete")
	for range verbrequest.SuspendAfterRefusals {
		reply := server.askDeletion(t, bearer, remoteID)
		if got := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/reject", nil); got.Code != http.StatusNoContent {
			t.Fatalf("reject: %d %s", got.Code, got.Body.String())
		}
	}

	got := callBearerBody(server.Server, http.MethodDelete, "/api/machines/"+remoteID, bearer, "")
	if got.Code != http.StatusTooManyRequests || !strings.Contains(got.Body.String(), "verb_request.suspended") {
		t.Fatalf("fourth request: %d %s", got.Code, got.Body.String())
	}
	if len(server.pendingRequests(t)) != 0 {
		t.Fatal("a suspended token filed a request")
	}
	listed := callAPI(server.Server, http.MethodGet, "/api/settings/api-tokens", nil)
	if !strings.Contains(listed.Body.String(), `"requests_suspended_at":"`) {
		t.Fatalf("the token line does not say the suspension: %s", listed.Body.String())
	}

	resumePath := "/api/settings/api-tokens/" + token.ID + "/actions/resume-requests"
	if byToken := callBearerBody(server.Server, http.MethodPost, resumePath, bearer, ""); byToken.Code != http.StatusForbidden {
		t.Fatalf("a token resumed itself: %d", byToken.Code)
	}
	before := server.latestAuditID(t)
	if resumed := callAPI(server.Server, http.MethodPost, resumePath, nil); resumed.Code != http.StatusNoContent {
		t.Fatalf("resume: %d %s", resumed.Code, resumed.Body.String())
	}
	if events := server.auditSince(t, before); len(events) != 1 || events[0].Action != audit.VerbResume || events[0].ObjectID != token.ID || events[0].ObjectName != "agent" {
		t.Fatalf("audit %+v, want a single resume", events)
	}
	server.askDeletion(t, bearer, remoteID)

	if unknown := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens/inconnu/actions/resume-requests", nil); unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", unknown.Code)
	}
}

// R-G2-9 : « Relancer » un jeton qui n'est pas suspendu rend 409
// verb_request.not_suspended et n'écrit rien à l'audit.
func TestR_G2_9_ResumingATokenThatIsNotSuspendedChangesNothing(t *testing.T) {
	server := newTestServer(t)
	_, token := server.issueWriteToken(t, "agent", "machine.delete")
	before := server.latestAuditID(t)

	got := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens/"+token.ID+"/actions/resume-requests", nil)
	if got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.not_suspended" {
		t.Fatalf("resume of a token that is not suspended: %d %s", got.Code, got.Body.String())
	}
	if events := server.auditSince(t, before); len(events) != 0 {
		t.Fatalf("audit %+v, want nothing", events)
	}
}
