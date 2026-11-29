package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// linkDeclare est link.declare tel que T05-17 l'inscrira (QA-31) : le service
// qui dépend, nommé par le champ from_service_id du corps. T05-11 ne pose que
// la cible ; le verbe n'existe ici que le temps du test.
var linkDeclare = verb.Verb{
	ID: "link.declare", Route: "POST /api/directory/links", Params: []string{},
	Body:   []string{"from_service_id", "from_unit_id", "to_service_id", "to_unit_id", "port"},
	Target: verb.TargetService, TargetField: "from_service_id",
	Label: "api_token.verb_agent_ping", Summary: "api_token.verb_agent_ping_text", Reverse: "link.remove",
	Level: 1, Token: true, Audit: audit.LinkCreate,
}

// R-A4-5 : un verbe qui vise un service se juge sur ce service, ici par sa
// machine (QA-26, jusqu'à la portée par environnement de T11-03). Le service
// est lu dans le corps, puis le corps est rendu tel quel au handler : ce qui
// est jugé est ce qui est fait. L'autre bout du lien, sur une machine hors de
// la portée, n'entre pas dans le jugement.
func TestR_A4_5_AVerbOnAServiceIsJudgedOnTheServiceNotOnAMachineInTheBody(t *testing.T) {
	useRegistry(t, registryWith(t, verb.Default, linkDeclare))
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedContainers(t)
	app, _, proxy := server.seedLinkedServices(t)
	bearer, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{
		Name: "limité", Scope: apitoken.ScopeWrite, Verbs: []string{linkDeclare.ID},
		Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	declare := func(body string) *httptest.ResponseRecorder {
		return callBearerBody(server.Server, http.MethodPost, "/api/directory/links", bearer, body)
	}
	before := server.latestAuditID(t)

	refused := map[string]string{
		// Le proxy est sur la machine Kagu, hors de la portée.
		"service out of reach": `{"from_service_id":"` + proxy + `","to_service_id":"` + app + `","port":8080}`,
		"unknown service":      `{"from_service_id":"inconnu","to_service_id":"` + app + `","port":8080}`,
		"no service":           `{"to_service_id":"` + app + `","port":8080}`,
		// Le handler lit les noms de champ sans égard à la casse : la clé
		// exacte jugée ne doit pas laisser passer l'autre, qu'il prendrait.
		"another case": `{"from_service_id":"` + app + `","From_Service_ID":"` + proxy + `","to_service_id":"` + app + `","port":8080}`,
	}
	for label, body := range refused {
		requireOutOfScope(t, label, declare(body))
	}
	if links := serviceLinksOf(t, server, proxy); len(links.Links) != 0 {
		t.Errorf("a refused link was created: %+v", links.Links)
	}
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.LinkCreate {
			t.Errorf("a refused verb was written: %+v", event)
		}
	}

	inScope := declare(`{"from_service_id":"` + app + `","to_service_id":"` + proxy + `","port":443}`)
	if inScope.Code != http.StatusOK {
		t.Fatalf("service in reach: %d %s, want 200", inScope.Code, inScope.Body.String())
	}
	created := false
	for _, link := range serviceLinksOf(t, server, app).Links {
		created = created || (link.Direction == "outgoing" && link.Peer.ServiceID == proxy && link.Port == 443)
	}
	if !created {
		t.Errorf("the handler did not read the judged body: %+v", serviceLinksOf(t, server, app).Links)
	}
}

// QA-26 : une portée faite de machines et d'invités ne couvre ni un
// environnement, ni un projet, ni une suite, ni un plan ; un jeton limité, même
// aux seuls invités, est refusé, un jeton sans limite passe. Le verbe sans
// objet a sa règle : TestR_A4_2_AVerbWithoutAnObjectIsRefusedToALimitedToken.
func TestAdmitReach_ATargetThatNoMachineCarriesIsRefusedToALimitedToken(t *testing.T) {
	registry := verb.Default
	for _, target := range []verb.Target{verb.TargetEnvironment, verb.TargetProject, verb.TargetSuite, verb.TargetPlan} {
		gesture := verb.Verb{
			ID: "thing." + string(target), Route: "POST /api/things/" + string(target) + "/{id}", Params: []string{"id"}, Body: []string{},
			Target: target, Label: "l", Summary: "s", Reverse: "thing." + string(target), Level: 1, Token: true,
		}
		registry = registryWith(t, registry, gesture)
	}
	useRegistry(t, registry)
	server := newTestServer(t)
	admits := func(reach apitoken.Reach, target verb.Target) (bool, *httptest.ResponseRecorder) {
		request := httptest.NewRequest(http.MethodPost, "/api/things/"+string(target)+"/x", strings.NewReader("{}"))
		request.SetPathValue("id", "x")
		recorder := httptest.NewRecorder()
		token := apitoken.Token{ID: "jeton", Name: "jeton", Scope: apitoken.ScopeWrite, Reach: reach}
		offered, _ := verb.Default.Lookup("thing." + string(target))
		return server.admitReach(recorder, request, token, offered), recorder
	}
	limited := map[string]apitoken.Reach{
		"machines": {OnlyMachines: true, Machines: []string{remoteID}},
		"guests":   {OnlyGuests: true, Guests: []int{200}},
	}
	for _, target := range []verb.Target{verb.TargetEnvironment, verb.TargetProject, verb.TargetSuite, verb.TargetPlan} {
		for label, reach := range limited {
			admitted, recorder := admits(reach, target)
			if admitted {
				t.Errorf("%s, token limited to %s: admitted", target, label)
				continue
			}
			requireOutOfScope(t, string(target)+" "+label, recorder)
		}
		if admitted, _ := admits(apitoken.Reach{}, target); !admitted {
			t.Errorf("%s, unlimited token: refused", target)
		}
	}
}

// projectCreate est project.create tel que son ticket l'inscrira : la cible
// none, rien à nommer. Le verbe n'existe ici que le temps du test.
var projectCreate = verb.Verb{
	ID: "project.create", Route: "POST /api/directory/projects", Params: []string{}, Body: []string{"name", "title", "environment"},
	Target: verb.TargetNone, Label: "l", Summary: "s", Reverse: "project.delete", Level: 1, Token: true, Audit: audit.ProjectCreate,
}

// R-A4-2 (ARB-12) : un verbe sans objet ne vise rien qu'une portée limitée
// puisse contenir. Un jeton limité, aux machines comme aux seuls invités, est
// refusé et rien n'est écrit ; un jeton sans limite agit.
func TestR_A4_2_AVerbWithoutAnObjectIsRefusedToALimitedToken(t *testing.T) {
	useRegistry(t, registryWith(t, verb.Default, projectCreate))
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	issue := func(name string, reach apitoken.Reach) string {
		bearer, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{Name: name, Scope: apitoken.ScopeWrite, Verbs: []string{projectCreate.ID}, Reach: reach})
		if err != nil {
			t.Fatal(err)
		}
		return bearer
	}
	create := func(bearer, name string) *httptest.ResponseRecorder {
		return callBearerBody(server.Server, http.MethodPost, "/api/directory/projects", bearer, `{"name":"`+name+`"}`)
	}
	limited := map[string]apitoken.Reach{
		"machines": {OnlyMachines: true, Machines: []string{remoteID}},
		"guests":   {OnlyGuests: true, Guests: []int{200}},
	}
	before := server.latestAuditID(t)
	for label, reach := range limited {
		requireOutOfScope(t, "token limited to "+label, create(issue("limité-"+label, reach), "refuse-"+label))
	}
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.ProjectCreate {
			t.Errorf("a refused verb was written: %+v", event)
		}
	}

	if got := create(issue("plein", apitoken.Reach{}), "admis"); got.Code != http.StatusOK {
		t.Errorf("unlimited token: %d %s, want 200", got.Code, got.Body.String())
	}
}

// Une demande sur un service porte le nom du service ; un service inconnu ne
// dépose rien.
func TestVerbRequests_ARequestOnAServiceNamesTheService(t *testing.T) {
	forget := verb.Verb{
		ID: "service.forget", Route: "DELETE /api/directory/services/{id}", Params: []string{"id"}, Body: []string{},
		Target: verb.TargetService, Label: "l", Summary: "s", Level: 2, Token: true, Audit: audit.ServiceDelete,
	}
	useRegistry(t, registryWith(t, verb.Default, forget))
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedContainers(t)
	app, _, _ := server.seedLinkedServices(t)
	bearer, _ := server.issueWriteToken(t, "demandeur", forget.ID)

	if got := callBearerBody(server.Server, http.MethodDelete, "/api/directory/services/inconnu", bearer, ""); got.Code != http.StatusNotFound {
		t.Errorf("unknown service: %d %s, want 404", got.Code, got.Body.String())
	}
	if got := callBearerBody(server.Server, http.MethodDelete, "/api/directory/services/"+app, bearer, ""); got.Code != http.StatusAccepted {
		t.Fatalf("request: %d %s, want 202", got.Code, got.Body.String())
	}
	var pending verbRequestsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/verb-requests", nil), &pending)
	if len(pending.Requests) != 1 || pending.Requests[0].Object != (verbRequestObjectJSON{ID: app, Name: "cloud"}) {
		t.Errorf("requests: %+v", pending.Requests)
	}
	if _, err := server.reader.GetDeclaredService(context.Background(), app); err != nil {
		t.Errorf("the service changed before any confirmation: %v", err)
	}
}
