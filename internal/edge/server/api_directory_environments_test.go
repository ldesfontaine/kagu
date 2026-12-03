package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// R-C1-2 à l'écriture (ARB-10) : un service déployé — géré, depuis la 062
// (isManagedService) — ne se range nulle part, ni par un PUT sans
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

// succeededDeploy prend le service en main comme son premier déploiement :
// c'est son mode qui dit « déployé » (R-C1-2).
func (ts *testServer) succeededDeploy(t *testing.T, serviceID string) {
	t.Helper()
	if _, err := ts.directory.ManageService(context.Background(), serviceID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
}

// C1 : une déclaration qui nomme un environnement absent d'un projet qui
// existe le crée, dans la même transaction que le service ; un refus du
// service ne laisse pas l'environnement.
func TestR_C1_1_ADeclarationCreatesTheMissingEnvironmentOfAProject(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var project projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a"}), &project)

	request := nextcloudRequest(remoteID)
	request.NewEnvironment = &newEnvironmentRequest{ProjectID: project.ID, Name: "staging"}
	var service declaredServiceJSON
	created := callAPI(server.Server, http.MethodPost, "/api/directory/services", request)
	if created.Code != http.StatusCreated {
		t.Fatalf("POST : %d %s", created.Code, created.Body.String())
	}
	decodeAPI(t, created, &service)

	var read projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects/"+project.ID, nil), &read)
	if len(read.Environments) != 2 {
		t.Fatalf("environnements : %+v, want production et staging", read.Environments)
	}
	for _, environment := range read.Environments {
		if environment.Name == "staging" && (service.EnvironmentID != environment.ID || environment.Main) {
			t.Fatalf("le service n'est pas dans le staging neuf : %+v / %+v", service, environment)
		}
	}

	// Le même nom, un autre service : l'environnement qui existe sert.
	again := nextcloudRequest(remoteID)
	again.Name = "wiki"
	again.Units[0].Name = "wiki"
	again.ComposeProject = "wiki"
	again.NewEnvironment = request.NewEnvironment
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", again); got.Code != http.StatusCreated {
		t.Fatalf("second POST : %d %s", got.Code, got.Body.String())
	}
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects/"+project.ID, nil), &read)
	if len(read.Environments) != 2 {
		t.Fatalf("un second service a recréé l'environnement : %+v", read.Environments)
	}
}

func TestR_C1_1_ARefusedDeclarationLeavesNoEnvironment(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var project projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a"}), &project)

	request := nextcloudRequest(remoteID)
	request.MachineID = "machine-inconnue"
	request.NewEnvironment = &newEnvironmentRequest{ProjectID: project.ID, Name: "staging"}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", request); got.Code < 400 {
		t.Fatalf("POST d'une machine inconnue : %d", got.Code)
	}
	var read projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects/"+project.ID, nil), &read)
	if len(read.Environments) != 1 {
		t.Fatalf("le refus a laissé un environnement : %+v", read.Environments)
	}

	both := nextcloudRequest(remoteID)
	both.EnvironmentID = project.Environments[0].ID
	both.NewEnvironment = &newEnvironmentRequest{ProjectID: project.ID, Name: "staging"}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", both); got.Code != http.StatusUnprocessableEntity {
		t.Fatalf("environnement et nouvel environnement : %d %s", got.Code, got.Body.String())
	}
}

// C1 : une déclaration qui nomme un projet absent le crée avec son principal,
// dans la même transaction que le service ; refusée, elle ne laisse ni projet
// ni environnement.
func TestR_C1_1_ADeclarationCreatesTheMissingProject(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)

	request := nextcloudRequest(remoteID)
	request.NewProject = &newProjectRequest{Name: "blog", Environment: "production"}
	created := callAPI(server.Server, http.MethodPost, "/api/directory/services", request)
	if created.Code != http.StatusCreated {
		t.Fatalf("POST : %d %s", created.Code, created.Body.String())
	}
	var service declaredServiceJSON
	decodeAPI(t, created, &service)
	var project projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects/"+service.ProjectID, nil), &project)
	if project.Name != "blog" || len(project.Environments) != 1 || project.Environments[0].ID != service.EnvironmentID || !project.Environments[0].Main {
		t.Fatalf("projet %+v, service %+v : le service doit être dans le principal du projet neuf", project, service)
	}
}

func TestR_C1_1_ARefusedDeclarationLeavesNoProject(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)

	request := nextcloudRequest(remoteID)
	request.MachineID = "machine-inconnue"
	request.NewProject = &newProjectRequest{Name: "blog", Environment: "production"}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", request); got.Code < 400 {
		t.Fatalf("POST d'une machine inconnue : %d", got.Code)
	}
	var list struct {
		Projects []projectJSON `json:"projects"`
	}
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects", nil), &list)
	if len(list.Projects) != 0 {
		t.Fatalf("le refus a laissé un projet : %+v", list.Projects)
	}

	both := nextcloudRequest(remoteID)
	both.NewProject = &newProjectRequest{Name: "blog", Environment: "production"}
	both.NewEnvironment = &newEnvironmentRequest{ProjectID: "prj_x", Name: "staging"}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", both); got.Code != http.StatusUnprocessableEntity {
		t.Fatalf("new_project et new_environment : %d %s", got.Code, got.Body.String())
	}
}
