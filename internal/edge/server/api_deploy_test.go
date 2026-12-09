package server

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Un mot de passe de test, pas un secret.
const deployVariableValue = "cle-de-test-0001" // gitleaks:allow

// deploySetup déclare l'application Compose de la machine distante dont
// l'agent a rapporté ses droits et sa racine, et rend l'identifiant du service.
func deploySetup(t *testing.T, server *testServer, rights string) (serviceID string) {
	t.Helper()
	serviceID, _ = deploySetupSession(t, server, rights)
	return serviceID
}

// deploySetupSession rend aussi la session de l'agent : le test qui la garde
// fait parler la machine (un ordre réussi, un constat d'image) ou la coupe.
func deploySetupSession(t *testing.T, server *testServer, rights string) (serviceID string, session *machine.Session) {
	t.Helper()
	enrolled, _ := server.enroll(t, "vps-paris-1", remoteID)
	session, err := server.machines.Connect(context.Background(), enrolled, "192.0.2.1", "v0.0.1", rights, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	storetest.AnnounceKinds(t, server.machines, enrolled.Agent.ID)
	if err := server.machines.NoteRootDir(context.Background(), session.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
	// Un agent d'aujourd'hui sait revenir seul : un redéploiement qui a une
	// version active part avec son filet (R-D2-4).
	if err := server.machines.NoteServiceRollbackVersion(context.Background(), session.AgentID, "1"); err != nil {
		t.Fatal(err)
	}
	// Rangé : son dossier sera cloud/nextcloud-production (R-D1-7).
	project, err := server.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	request := nextcloudRequest(remoteID)
	request.Units[0].DataMounts = []dataMountRequest{{Name: "data", Path: "/var/www/html"}}
	request.EnvironmentID = project.Environments[0].ID
	created := callAPI(server.Server, http.MethodPost, "/api/directory/services", request)
	if created.Code != http.StatusCreated {
		t.Fatalf("service: %d %s", created.Code, created.Body.String())
	}
	var service declaredServiceJSON
	decodeAPI(t, created, &service)
	if len(service.Units[0].DataMounts) != 1 || service.Units[0].DataMounts[0].Path != "/var/www/html" {
		t.Fatalf("data_mounts %+v", service.Units)
	}
	return service.ID, session
}

// Le plan dit où le service ira et ce qu'il y aura ; l'ordre parti, la fiche
// le rend avec son service, sans le moindre octet de l'.env.
func TestDeploy_PlanThenOrderMatchGoldenFiles(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id
	path := base + "/deploy-plan"

	plan := callAPI(server.Server, http.MethodGet, path, nil)
	if plan.Code != http.StatusOK {
		t.Fatalf("plan: %d %s", plan.Code, plan.Body.String())
	}
	goldentest.Compare(t, filepath.Join("testdata", "deploy_plan.golden.json"), normalize(plan.Body.String()))

	sent := callAPI(server.Server, http.MethodPost, base+"/actions/deploy", map[string]any{"variables": map[string]string{"POSTGRES_PASSWORD": deployVariableValue}})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	if run.Kind != string(agentwire.KindDockerDeploy) || run.ServiceID == nil || *run.ServiceID != id {
		t.Fatalf("run %+v", run)
	}
	after := callAPI(server.Server, http.MethodGet, path, nil)
	runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil)
	if !strings.Contains(runs.Body.String(), `"env_change":{"set":["POSTGRES_PASSWORD"]}`) {
		t.Fatalf("the run does not name the variable set: %s", runs.Body.String())
	}
	for _, body := range []string{sent.Body.String(), after.Body.String(), runs.Body.String()} {
		if strings.Contains(body, "cle-de-test-0001") {
			t.Fatalf("the .env leaks: %s", body)
		}
	}
	goldentest.Compare(t, filepath.Join("testdata", "deploy_plan_sent.golden.json"), normalizeReleases(after.Body.String()))

	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(fmt.Sprint(event.Details), "cle-de-test-0001") {
			t.Fatalf("the audit leaks the .env: %+v", event)
		}
	}
}

// Chaque refus arrive par sa clé, avec le statut de sa nature.
func TestDeploy_MapsEachRefusalToItsKey(t *testing.T) {
	server := newTestServer(t)
	call := func(method, path string, payload any, status int, key string) {
		t.Helper()
		got := callAPI(server.Server, method, path, payload)
		if got.Code != status || (key != "" && errorCode(t, got) != key) {
			t.Fatalf("%s %s: %d %s, want %d %s", method, path, got.Code, got.Body.String(), status, key)
		}
	}
	base := "/api/directory/services/"
	call(http.MethodGet, base+"svc_inconnu/deploy-plan", nil, http.StatusNotFound, "not_found")
	call(http.MethodPost, base+"svc_inconnu/actions/deploy", map[string]any{}, http.StatusNotFound, "not_found")
	call(http.MethodPost, base+"svc_inconnu/actions/redeploy", map[string]any{}, http.StatusNotFound, "not_found")

	id := deploySetup(t, server, "observe")
	call(http.MethodPost, base+id+"/actions/deploy", map[string]any{}, http.StatusConflict, "deploy.right_missing")
	call(http.MethodPost, base+id+"/actions/redeploy", map[string]any{}, http.StatusConflict, "deploy.right_missing")
	call(http.MethodPost, base+id+"/actions/deploy", map[string]any{"unknown": true}, http.StatusBadRequest, "bad_json")
}

// Avec le droit : une valeur que l'agent n'écrirait pas est refusée avant tout ordre, un
// redéploiement attend un premier déploiement, et celui-ci ne se fait qu'une
// fois tant que le dossier n'a pas été effacé.
func TestDeploy_RefusesWhatTheStateForbids(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id
	call := func(path string, payload any, status int, key string) {
		t.Helper()
		got := callAPI(server.Server, http.MethodPost, base+path, payload)
		if got.Code != status || (key != "" && errorCode(t, got) != key) {
			t.Fatalf("%s: %d %s, want %d %s", path, got.Code, got.Body.String(), status, key)
		}
	}
	call("/actions/redeploy", map[string]any{}, http.StatusConflict, "deploy.not_deployed")
	call("/actions/deploy", map[string]any{"variables": map[string]string{"A": "a\x00b"}}, http.StatusUnprocessableEntity, "deploy.variable_invalid")
	call("/actions/deploy", map[string]any{"variables": map[string]string{"A": "l'apostrophe"}}, http.StatusUnprocessableEntity, "deploy.variable_invalid")
	// Rien n'est parti pour ces refus.
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.") {
		t.Fatalf("an order left: %s", runs.Body.String())
	}
}

// QA-33 : un agent qui n'annonce pas docker.deploy@2 reçoit
// deploy.agent_too_old avant l'envoi : aucun run, et le dossier ne se fige
// pas.
func TestDeploy_AnAgentWithoutDockerDeploy2IsRefusedBeforeSending(t *testing.T) {
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	if err := server.machines.NoteOrderKinds(context.Background(), session.AgentID, "agent.ping@1,docker.deploy@1,docker.update@1"); err != nil {
		t.Fatal(err)
	}
	got := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", map[string]any{})
	if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.agent_too_old" {
		t.Fatalf("deploy: %d %s", got.Code, got.Body.String())
	}
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.deploy") {
		t.Fatalf("a run was written: %s", runs.Body.String())
	}
	service, err := server.db.GetDeclaredService(context.Background(), id)
	if err != nil || service.HasFolder() || service.Folder != "" {
		t.Fatalf("the folder was fixed: %+v %v", service, err)
	}
	for _, key := range []string{"deploy.agent_too_old", "deploy.unplaced", "directory.compose_project_taken", "directory.folder_taken", "directory.project_folder_taken"} {
		requireKeyInEveryCatalog(t, server, key)
	}
}

// ARB-40 : docker.update s'est élargi comme docker.deploy. Un agent qui
// annonce docker.deploy@2 mais docker.update@1 ne reçoit aucun redéploiement :
// deploy.agent_too_old avant l'envoi, aucun run.
func TestRedeploy_AnAgentWithDockerUpdate1IsRefusedBeforeSending(t *testing.T) {
	server := newTestServer(t)
	ctx := context.Background()
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	server.succeededDeploy(t, id)
	if _, err := server.db.SetDeclaredServiceLife(ctx, id, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Deployed bool `json:"deployed"`
	}
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services/"+id+"/deploy-plan", nil), &plan)
	if !plan.Deployed {
		t.Fatal("the bench service is not deployed")
	}
	if err := server.machines.NoteOrderKinds(ctx, session.AgentID, "agent.ping@1,docker.deploy@2,docker.update@1,sealed_secret@1"); err != nil {
		t.Fatal(err)
	}
	got := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/redeploy", map[string]any{})
	if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.agent_too_old" {
		t.Fatalf("redeploy: %d %s", got.Code, got.Body.String())
	}
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.") {
		t.Fatalf("a run was written: %s", runs.Body.String())
	}
}

// R-D1-1, ARB-18 : la vie d'un service pris en main après la 062 est posée
// par le résultat de son run, jamais relue dans les runs. Runs purgés à
// 90 jours, « Redéployer » reste proposé ; un refus faute de dossier remet
// « Déployer ». La prise en main a sa ligne d'audit.
func TestR_D1_1_TheLifeSetByTheRunOutlivesThePurge(t *testing.T) {
	server := newTestServer(t)
	ctx := context.Background()
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id
	answer := func(path string, state agentwire.ActionState, reason string) {
		t.Helper()
		sent := callAPI(server.Server, http.MethodPost, base+path, map[string]any{})
		if sent.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
		}
		var run actionRunJSON
		decodeAPI(t, sent, &run)
		report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: state, Reason: reason}}}
		if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
			t.Fatalf("report: %d %s", got.Code, got.Body.String())
		}
	}
	deployed := func() bool {
		t.Helper()
		var plan struct {
			Deployed bool `json:"deployed"`
		}
		decodeAPI(t, callAPI(server.Server, http.MethodGet, base+"/deploy-plan", nil), &plan)
		return plan.Deployed
	}

	answer("/actions/deploy", agentwire.ActionSucceeded, "")
	if err := server.db.PurgeRuns(ctx, testNow.Add(action.Retention+24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.deploy") {
		t.Fatalf("the runs were not purged: %s", runs.Body.String())
	}
	if !deployed() {
		t.Fatal("runs purged: « Redéployer » is no longer offered")
	}

	answer("/actions/redeploy", agentwire.ActionRefused, agentwire.ReasonServiceDirMissing)
	if deployed() {
		t.Fatal("service_dir_missing: « Déployer » is not offered again")
	}

	events, err := server.db.ListAuditEvents(ctx, audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var manages []audit.Event
	for _, event := range events {
		if event.Action == audit.ServiceManage {
			manages = append(manages, event)
		}
	}
	if len(manages) != 1 || manages[0].ObjectID != id || manages[0].Details["folder"] != "cloud/nextcloud-production" ||
		manages[0].Details["compose_project"] != "cloud_nextcloud-production" || manages[0].Details["trigger"] != "deploy" {
		t.Fatalf("the taking in hand is not audited once: %+v", manages)
	}
}
