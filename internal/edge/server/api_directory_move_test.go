package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// moveBench : vps-paris-1, un service non rangé dessus, et le projet blog.
type moveBench struct {
	*testServer
	serviceID     string
	environmentID string
}

func newMoveBench(t *testing.T) moveBench {
	t.Helper()
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &service)
	var project projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "blog"}), &project)
	return moveBench{testServer: server, serviceID: service.ID, environmentID: project.Environments[0].ID}
}

func (b moveBench) issue(t *testing.T, name string, verbs []string, reach apitoken.Reach) string {
	t.Helper()
	bearer, _, err := b.apiTokens.Create(context.Background(), apitoken.Request{Name: name, Scope: apitoken.ScopeWrite, Verbs: verbs, Reach: reach})
	if err != nil {
		t.Fatal(err)
	}
	return bearer
}

func (b moveBench) move(bearer, body string) *httptest.ResponseRecorder {
	return callBearerBody(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/move", bearer, body)
}

func (b moveBench) environmentOf(t *testing.T) string {
	t.Helper()
	var read declaredServiceJSON
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID, nil), &read)
	return read.EnvironmentID
}

// Le piège du ticket : un jeton se juge au départ et à l'arrivée. Un service
// non rangé n'est dans aucune portée : un jeton limité, même à sa machine, ne
// l'attire ni dans un environnement ni dans un projet neuf (403
// out_of_scope), et rien ne bouge. Jusqu'à la portée par environnement
// (T11-03), tout jeton limité est refusé (QA-26) ; un jeton sans limite
// range, et le verbe se défait par lui-même.
func TestR_OBJ_3_ALimitedTokenDoesNotPullAnUnplacedServiceIntoItsReach(t *testing.T) {
	b := newMoveBench(t)
	limited := map[string]apitoken.Reach{
		"sa machine":  {OnlyMachines: true, Machines: []string{remoteID}},
		"des invités": {OnlyGuests: true, Guests: []int{200}},
	}
	before := b.latestAuditID(t)
	for label, reach := range limited {
		bearer := b.issue(t, "limité-"+label, []string{verb.MoveService}, reach)
		requireOutOfScope(t, label+", vers blog", b.move(bearer, `{"environment_id":"`+b.environmentID+`"}`))
		requireOutOfScope(t, label+", vers un projet neuf", b.move(bearer, `{"project_name":"attire"}`))
	}
	if got := b.environmentOf(t); got != "" {
		t.Fatalf("un refus a rangé le service dans %q", got)
	}
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	if len(projects.Projects) != 1 {
		t.Fatalf("un refus a créé un projet : %+v", projects.Projects)
	}
	for _, event := range b.auditSince(t, before) {
		if event.Action == audit.ServiceMove || event.Action == audit.ProjectCreate {
			t.Errorf("un verbe refusé s'est écrit : %+v", event)
		}
	}

	full := b.issue(t, "plein", []string{verb.MoveService}, apitoken.Reach{})
	got := b.move(full, `{"environment_id":"`+b.environmentID+`"}`)
	var reply verbReplyJSON
	decodeAPI(t, got, &reply)
	if got.Code != http.StatusOK || reply.Verb != verb.MoveService || reply.ReverseWith != verb.MoveService || reply.State != "done" {
		t.Fatalf("jeton sans limite : %d %s", got.Code, got.Body.String())
	}
	if env := b.environmentOf(t); env != b.environmentID {
		t.Fatalf("rangé dans %q, want %q", env, b.environmentID)
	}
	if got := b.move(full, `{"environment_id":""}`); got.Code != http.StatusOK || b.environmentOf(t) != "" {
		t.Fatalf("l'inverse, nulle part : %d %s", got.Code, got.Body.String())
	}
}

// Le corps d'un déplacement nomme un environnement ou un projet neuf : rien,
// les deux, un champ inconnu ou un environnement qui n'existe pas sont
// refusés, et le service reste où il est.
func TestMoveService_ABadBodyIsRefused(t *testing.T) {
	b := newMoveBench(t)
	cases := map[string]struct {
		body string
		code int
		key  string
	}{
		"rien":                 {`{}`, http.StatusUnprocessableEntity, "directory.move_invalid"},
		"les deux":             {`{"environment_id":"` + b.environmentID + `","project_name":"neuf"}`, http.StatusUnprocessableEntity, "directory.move_invalid"},
		"champ inconnu":        {`{"environment":"production"}`, http.StatusBadRequest, codeBadJSON},
		"environnement absent": {`{"environment_id":"env_0000000000000000"}`, http.StatusUnprocessableEntity, "directory.environment_invalid"},
		"nom de projet refusé": {`{"project_name":"Client_A"}`, http.StatusUnprocessableEntity, "project.name_invalid"},
		"projet existant":      {`{"project_name":"blog"}`, http.StatusUnprocessableEntity, "project.name_taken"},
	}
	for name, c := range cases {
		got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/move", json.RawMessage(c.body))
		if got.Code != c.code || errorCode(t, got) != c.key {
			t.Errorf("%s : %d %s, want %d %s", name, got.Code, got.Body.String(), c.code, c.key)
		}
	}
	if env := b.environmentOf(t); env != "" {
		t.Fatalf("un refus a rangé le service dans %q", env)
	}
	unknown := callAPI(b.Server, http.MethodPost, "/api/directory/services/svc_0000000000000000/actions/move", json.RawMessage(`{"environment_id":""}`))
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("service inconnu : %d %s", unknown.Code, unknown.Body.String())
	}
	created := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/move", json.RawMessage(`{"project_name":"neuf"}`))
	var moved declaredServiceJSON
	decodeAPI(t, created, &moved)
	if created.Code != http.StatusOK || moved.ProjectID == "" || moved.EnvironmentID == "" {
		t.Fatalf("vers un projet neuf : %d %s", created.Code, created.Body.String())
	}
}

// Les verbes de projet : project.create et project.update sont refusés à tout
// jeton limité (QA-26) ; project.delete, d'un jeton sans limite, dépose une
// demande qui nomme le projet, et rien n'est retiré.
func TestProjectVerbs_LimitedRefusedAndDeleteAsks(t *testing.T) {
	b := newMoveBench(t)
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	projectID := projects.Projects[0].ID
	verbs := []string{verb.CreateProject, verb.UpdateProject, verb.DeleteProject}
	limited := b.issue(t, "limité", verbs, apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}})
	requireOutOfScope(t, "project.update", callBearerBody(b.Server, http.MethodPut, "/api/directory/projects/"+projectID, limited, `{"name":"autre"}`))
	requireOutOfScope(t, "project.delete", callBearerBody(b.Server, http.MethodDelete, "/api/directory/projects/"+projectID, limited, ""))

	full := b.issue(t, "plein", verbs, apitoken.Reach{})
	asked := callBearerBody(b.Server, http.MethodDelete, "/api/directory/projects/"+projectID, full, "")
	if asked.Code != http.StatusAccepted {
		t.Fatalf("project.delete : %d %s, want 202", asked.Code, asked.Body.String())
	}
	var requests verbRequestsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/verb-requests", nil), &requests)
	if len(requests.Requests) != 1 || requests.Requests[0].Verb != verb.DeleteProject || requests.Requests[0].Object.Name != "blog" {
		t.Fatalf("demandes : %+v", requests.Requests)
	}
	if got := callAPI(b.Server, http.MethodGet, "/api/directory/projects/"+projectID, nil); got.Code != http.StatusOK {
		t.Fatalf("une demande a retiré le projet : %d", got.Code)
	}
	unknown := callBearerBody(b.Server, http.MethodDelete, "/api/directory/projects/prj_0000000000000000", full, "")
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("projet inconnu : %d %s", unknown.Code, unknown.Body.String())
	}
}

// La liste des choix d'après la migration : vide sur une base neuve.
func TestPlacementChoices_EmptyOnANewBase(t *testing.T) {
	b := newMoveBench(t)
	got := callAPI(b.Server, http.MethodGet, "/api/directory/placement-choices", nil)
	if got.Code != http.StatusOK || got.Body.String() != "{\"choices\":[]}\n" {
		t.Fatalf("%d %q", got.Code, got.Body.String())
	}
}
