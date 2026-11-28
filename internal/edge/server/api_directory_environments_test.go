package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-C1-2 à l'écriture (ARB-10) : un service déployé — un docker.deploy réussi
// (isDeployedService, QA-24) — ne se range nulle part, ni par un PUT sans
// environnement (directory.managed_unplaced), ni par la suppression de son
// projet (project.has_managed_services) : 409 chacun, environnement
// inchangé. Le même service jamais déployé se désrange.
func TestR_C1_2_ADeployedServiceIsNotUnplacedByAWrite(t *testing.T) {
	for _, deployed := range []bool{true, false} {
		server := newTestServer(t)
		server.enroll(t, "vps-paris-1", remoteID)
		var project projectJSON
		decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a"}), &project)
		request := nextcloudRequest(remoteID)
		request.EnvironmentID = project.Environments[0].ID
		var service declaredServiceJSON
		decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", request), &service)
		if deployed {
			server.succeededDeploy(t, service.ID)
		}

		unplaced := request
		unplaced.EnvironmentID = ""
		for i := range unplaced.Units {
			unplaced.Units[i].ID = service.Units[i].ID
		}
		put := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+service.ID, unplaced)
		if deployed {
			if put.Code != http.StatusConflict || errorCode(t, put) != "directory.managed_unplaced" {
				t.Fatalf("déployé, PUT sans environnement : %d %s", put.Code, put.Body.String())
			}
			deleted := callAPI(server.Server, http.MethodDelete, "/api/directory/projects/"+project.ID, nil)
			if deleted.Code != http.StatusConflict || errorCode(t, deleted) != "project.has_managed_services" {
				t.Fatalf("déployé, DELETE du projet : %d %s", deleted.Code, deleted.Body.String())
			}
			var read declaredServiceJSON
			decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services/"+service.ID, nil), &read)
			if read.EnvironmentID != project.Environments[0].ID {
				t.Fatalf("un refus a désrangé le service : %+v", read)
			}
			requireKeyInEveryCatalog(t, server, "directory.managed_unplaced")
			requireKeyInEveryCatalog(t, server, "project.has_managed_services")
			continue
		}
		if put.Code != http.StatusOK {
			t.Fatalf("jamais déployé, PUT sans environnement : %d %s", put.Code, put.Body.String())
		}
		// Rangé de nouveau, puis le projet supprimé : il reste, non rangé.
		decodeAPI(t, callAPI(server.Server, http.MethodPut, "/api/directory/services/"+service.ID, request), &service)
		if got := callAPI(server.Server, http.MethodDelete, "/api/directory/projects/"+project.ID, nil); got.Code != http.StatusNoContent {
			t.Fatalf("jamais déployé, DELETE du projet : %d %s", got.Code, got.Body.String())
		}
	}
}

// succeededDeploy écrit un docker.deploy réussi pour le service, comme
// l'agent l'aurait rapporté.
func (ts *testServer) succeededDeploy(t *testing.T, serviceID string) {
	t.Helper()
	ctx := context.Background()
	status, err := ts.machines.Get(ctx, remoteID)
	if err != nil {
		t.Fatal(err)
	}
	run := action.Run{
		ID: "a0a0a0a0a0a0d001", Kind: agentwire.KindDockerDeploy, MachineID: remoteID, MachineName: status.Name, AgentID: status.Agent.ID,
		ServiceID: serviceID, State: action.StateSent, NotAfter: testNow.Add(action.OrderLifetime), RequestedAt: testNow,
		RequestedBy: "operator:" + testSessionID, RequestedByLabel: testUsername,
	}
	if _, err := ts.db.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := ts.db.SetRunState(ctx, run.ID, action.StateSucceeded, "", testNow); err != nil {
		t.Fatal(err)
	}
}
