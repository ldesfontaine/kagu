package server

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func nextcloudRequest(machineID string) declaredServiceRequest {
	return declaredServiceRequest{
		MachineID: machineID, Name: "nextcloud", Title: "Nextcloud", Nature: "application", Origin: "compose",
		ComposeProject: "nextcloud",
		Units: []unitRequest{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	}
}

// L'annuaire pour des réponses parlantes : un projet, une application
// Compose sur la machine distante qui en fait partie, un proxy en binaire
// qui fournit deux choses, un conteneur seul sans projet.
func (ts *testServer) seedDirectory(t *testing.T) (serviceID string) {
	t.Helper()
	ctx := context.Background()
	project, err := ts.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "client-a", Title: "Client A", Publication: directory.PublicationDefinition{Slug: "client-a", Announcement: "Maintenance samedi.", Language: "fr"}})
	if err != nil {
		t.Fatal(err)
	}
	cloud := declaredServiceDefinition(nextcloudRequest(remoteID))
	cloud.EnvironmentID = project.Environments[0].ID
	created, err := ts.directory.CreateService(ctx, cloud)
	if err != nil {
		t.Fatal(err)
	}
	// Une public_url d'avant la 065 : plus aucune écriture n'en pose.
	storetest.SetLegacyPublicURL(t, ts.state, created.ID, "https://cloud.exemple.fr")
	proxy := directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Provides: []directory.Capability{directory.CapabilityTLS, directory.CapabilityProxy},
		Units:    []directory.UnitDefinition{{Name: "caddy", Version: "2.8.4", SystemdUnit: "caddy.service", Ports: []string{"80/tcp", "443"}}},
	}
	if _, err := ts.directory.CreateService(ctx, proxy); err != nil {
		t.Fatal(err)
	}
	whoami := directory.ServiceDefinition{
		MachineID: remoteID, Name: "whoami", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "whoami", Image: "traefik/whoami", Version: "v1.10", ContainerName: "whoami"}},
	}
	if _, err := ts.directory.CreateService(ctx, whoami); err != nil {
		t.Fatal(err)
	}
	return created.ID
}

func TestDirectoryAPI_ReadsMatchGoldenFiles(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	serviceID := server.seedDirectory(t)
	cases := map[string]string{
		"declared_services": "/api/directory/services",
		"declared_service":  "/api/directory/services/" + serviceID,
		"projects":          "/api/directory/projects",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := callAPI(server.Server, http.MethodGet, path, nil)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			goldentest.Compare(t, filepath.Join("testdata", name+".golden.json"), normalize(recorder.Body.String()))
		})
	}
}

func TestDirectoryAPI_FiltersByMachineAndProject(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedDirectory(t)
	var onLocal declaredServicesResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services?machine=local", nil), &onLocal)
	if len(onLocal.Services) != 1 || onLocal.Services[0].Name != "caddy" {
		t.Fatalf("machine locale: %+v", onLocal.Services)
	}
	var projects projectsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	var inProject declaredServicesResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services?project="+projects.Projects[0].ID, nil), &inProject)
	if len(inProject.Services) != 1 || inProject.Services[0].Name != "nextcloud" {
		t.Fatalf("projet: %+v", inProject.Services)
	}
}

func TestAPI_CreateDeclaredService_RefusesWithTheKey(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)); got.Code != http.StatusCreated {
		t.Fatalf("création: %d %s", got.Code, got.Body.String())
	}
	cases := []struct {
		name  string
		build func(declaredServiceRequest) declaredServiceRequest
		key   string
	}{
		{"nom pris", func(r declaredServiceRequest) declaredServiceRequest { r.ComposeProject = "autre"; return r }, "directory.name_taken"},
		{"service Compose pris", func(r declaredServiceRequest) declaredServiceRequest { r.Name = "autre"; return r }, "directory.compose_service_taken"},
		{"version latest", func(r declaredServiceRequest) declaredServiceRequest {
			r.Name, r.ComposeProject = "autre", "autre"
			r.Units[0].Version = "latest"
			return r
		}, "directory.version_latest"},
		{"fourniture sur une application", func(r declaredServiceRequest) declaredServiceRequest {
			r.Name, r.ComposeProject = "autre", "autre"
			r.Provides = []string{"proxy"}
			return r
		}, "directory.provides_need_infra"},
		{"machine inconnue", func(r declaredServiceRequest) declaredServiceRequest {
			r.MachineID = "inconnue"
			return r
		}, "machine.unknown"},
		{"environnement inconnu", func(r declaredServiceRequest) declaredServiceRequest {
			r.Name, r.ComposeProject = "autre", "autre"
			r.EnvironmentID = "env_inconnu"
			return r
		}, "directory.environment_invalid"},
		{"nom illisible", func(r declaredServiceRequest) declaredServiceRequest { r.Name = "Nextcloud"; return r }, "directory.name_invalid"},
		// R-C1-13 : 22 caractères, ou un « _ ».
		{"nom de 22", func(r declaredServiceRequest) declaredServiceRequest {
			r.Name, r.ComposeProject = "nextcloud-de-lucas-123", "autre"
			return r
		}, "directory.name_invalid"},
		{"nom avec _", func(r declaredServiceRequest) declaredServiceRequest {
			r.Name, r.ComposeProject = "next_cloud", "autre"
			return r
		}, "directory.name_invalid"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := callAPI(server.Server, http.MethodPost, "/api/directory/services", testCase.build(nextcloudRequest(remoteID)))
			// Un nom ou un projet Compose déjà pris est un état, pas une faute
			// de saisie : un conflit, comme la seconde acceptation d'une proposition.
			want := http.StatusUnprocessableEntity
			if testCase.key == "directory.name_taken" || testCase.key == "directory.compose_service_taken" {
				want = http.StatusConflict
			}
			if got.Code != want || errorCode(t, got) != testCase.key {
				t.Fatalf("%d %s, attendu %d %s", got.Code, got.Body.String(), want, testCase.key)
			}
		})
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/services", map[string]any{"inconnu": 1}); got.Code != http.StatusBadRequest {
		t.Fatalf("champ inconnu: %d", got.Code)
	}
}

func TestAPI_UpdateDeclaredService_KeepsUnitIDAndAnswersNotFound(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var created declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &created)

	request := nextcloudRequest(remoteID)
	request.Units = []unitRequest{{ID: created.Units[0].ID, Name: "app", Image: "nextcloud", Version: "29.0.6"}}
	got := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+created.ID, request)
	if got.Code != http.StatusOK {
		t.Fatalf("édition: %d %s", got.Code, got.Body.String())
	}
	var updated declaredServiceJSON
	decodeAPI(t, got, &updated)
	if len(updated.Units) != 1 || updated.Units[0].ID != created.Units[0].ID || updated.Units[0].Version != "29.0.6" {
		t.Fatalf("unités %+v", updated.Units)
	}

	twice := nextcloudRequest(remoteID)
	twice.Units = []unitRequest{
		{ID: created.Units[0].ID, Name: "app", Image: "nextcloud", Version: "29.0.6"},
		{ID: created.Units[0].ID, Name: "db", Image: "postgres", Version: "16.4"},
	}
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+created.ID, twice); got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "directory.unit_invalid" {
		t.Fatalf("même identifiant d'unité deux fois: %d %s", got.Code, got.Body.String())
	}

	if got := callAPI(server.Server, http.MethodPut, "/api/directory/services/svc_inconnu", request); got.Code != http.StatusNotFound {
		t.Fatalf("service inconnu: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/svc_inconnu", nil); got.Code != http.StatusNotFound {
		t.Fatalf("suppression d'un inconnu: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+created.ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("suppression: %d", got.Code)
	}
}

func TestAPI_Projects_CreateRefuseAndDeleteKeepsServices(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var project projectJSON
	got := callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a", Title: "Client A"})
	if got.Code != http.StatusCreated {
		t.Fatalf("création: %d %s", got.Code, got.Body.String())
	}
	decodeAPI(t, got, &project)
	// R-C1-1 : le projet naît avec son principal, « production » par défaut.
	if len(project.Environments) != 1 || project.Environments[0].Name != "production" || !project.Environments[0].Main {
		t.Fatalf("environnements : %+v", project.Environments)
	}
	var prod projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "blog", Environment: "prod"}), &prod)
	if len(prod.Environments) != 1 || prod.Environments[0].Name != "prod" || !prod.Environments[0].Main {
		t.Fatalf("environnement tapé : %+v", prod.Environments)
	}

	refusals := []struct {
		name    string
		request projectRequest
		key     string
	}{
		{"nom pris", projectRequest{Name: "client-a"}, "project.name_taken"},
		{"nom illisible", projectRequest{Name: "Client A"}, "project.name_invalid"},
		{"titre trop long", projectRequest{Name: "client-b", Title: strings.Repeat("a", 81)}, "project.title_invalid"},
		// R-C1-13 : par l'API comme à la saisie.
		{"nom avec _", projectRequest{Name: "client_a"}, "project.name_invalid"},
		{"nom de 25", projectRequest{Name: strings.Repeat("c", 25)}, "project.name_invalid"},
		{"environnement pre-prod", projectRequest{Name: "client-b", Environment: "pre-prod"}, "project.environment_name_invalid"},
	}
	for _, refusal := range refusals {
		got := callAPI(server.Server, http.MethodPost, "/api/directory/projects", refusal.request)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != refusal.key {
			t.Errorf("%s: %d %s, attendu %s", refusal.name, got.Code, got.Body.String(), refusal.key)
		}
	}

	request := nextcloudRequest(remoteID)
	request.EnvironmentID = project.Environments[0].ID
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", request), &service)

	if got := callAPI(server.Server, http.MethodDelete, "/api/directory/projects/"+project.ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("suppression du projet: %d", got.Code)
	}
	kept := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+service.ID, nil)
	if kept.Code != http.StatusOK {
		t.Fatalf("le service a suivi son projet: %d", kept.Code)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/directory/projects/"+project.ID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("projet supprimé: %d", got.Code)
	}
}

func TestAPI_RemoveMachine_WithDeclaredServices_Answers409(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var created declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &created)

	got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, nil)
	if got.Code != http.StatusConflict || errorCode(t, got) != "machine.has_declared_services" {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/machines/"+remoteID, nil); got.Code != http.StatusOK {
		t.Fatalf("la machine a disparu malgré le refus: %d", got.Code)
	}

	callAPI(server.Server, http.MethodDelete, "/api/directory/services/"+created.ID, nil)
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/"+remoteID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("machine sans service: %d %s", got.Code, got.Body.String())
	}
}

func requireKeyInEveryCatalog(t *testing.T, server *testServer, key string) {
	t.Helper()
	for _, code := range lang.Codes() {
		if strings.HasPrefix(server.catalogs.For(code).Get(key), "[") {
			t.Errorf("la clé %q manque dans %s", key, code)
		}
	}
}

func TestAPI_UpdateProject_RenamesKeepsServicesAndRefuses(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var project, other projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-a", Title: "Client A"}), &project)
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: "client-b"}), &other)
	request := nextcloudRequest(remoteID)
	request.EnvironmentID = project.Environments[0].ID
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", request), &service)

	path := "/api/directory/projects/" + project.ID
	got := callAPI(server.Server, http.MethodPut, path, projectRequest{Name: "client-renomme", Title: "Client renommé"})
	if got.Code != http.StatusOK {
		t.Fatalf("modification: %d %s", got.Code, got.Body.String())
	}
	var renamed projectJSON
	decodeAPI(t, got, &renamed)
	if renamed.ID != project.ID || renamed.Name != "client-renomme" || renamed.Title != "Client renommé" {
		t.Fatalf("projet %+v", renamed)
	}
	if len(renamed.ServiceIDs) != 1 || renamed.ServiceIDs[0] != service.ID {
		t.Fatalf("le service a quitté son projet : %+v", renamed.ServiceIDs)
	}
	var reread projectJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, path, nil), &reread)
	if reread.Name != "client-renomme" {
		t.Fatalf("relecture : %+v", reread)
	}
	// Garder son propre nom n'est pas le prendre à un autre.
	if got := callAPI(server.Server, http.MethodPut, path, projectRequest{Name: "client-renomme"}); got.Code != http.StatusOK {
		t.Fatalf("même nom : %d %s", got.Code, got.Body.String())
	}

	refusals := []struct {
		name string
		path string
		body projectRequest
		code int
		key  string
	}{
		{"inconnu", "/api/directory/projects/prj_inconnu", projectRequest{Name: "x"}, http.StatusNotFound, "not_found"},
		{"nom pris", path, projectRequest{Name: other.Name}, http.StatusUnprocessableEntity, "project.name_taken"},
		{"nom illisible", path, projectRequest{Name: "Client A"}, http.StatusUnprocessableEntity, "project.name_invalid"},
		{"titre trop long", path, projectRequest{Name: "client-renomme", Title: strings.Repeat("a", 81)}, http.StatusUnprocessableEntity, "project.title_invalid"},
	}
	for _, refusal := range refusals {
		got := callAPI(server.Server, http.MethodPut, refusal.path, refusal.body)
		if got.Code != refusal.code || errorCode(t, got) != refusal.key {
			t.Errorf("%s : %d %s, attendu %d %s", refusal.name, got.Code, got.Body.String(), refusal.code, refusal.key)
		}
	}
	decodeAPI(t, callAPI(server.Server, http.MethodGet, path, nil), &reread)
	if reread.Name != "client-renomme" || reread.Title != "" {
		t.Fatalf("un refus a touché la base : %+v", reread)
	}
}

// P11 de T06-31 : l'écran et l'API ne portent pas les fichiers déclarés, posés
// par apply seul. Une édition par l'API garde ceux de chaque unité gardée ;
// une unité nouvelle n'en a pas.
func TestAPI_UpdateDeclaredService_KeepsTheDeclaredFiles(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var created declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &created)
	ctx := context.Background()
	read, err := server.Server.reader.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	byApply := read.Definition()
	byApply.Units[0].Files = []directory.FileDefinition{{Name: "php.ini", Path: "/usr/local/etc/php/php.ini", Content: "memory_limit = 512M\n"}}
	if _, err := server.Server.directory.UpdateService(ctx, created.ID, byApply); err != nil {
		t.Fatal(err)
	}

	request := nextcloudRequest(remoteID)
	request.Units = []unitRequest{{ID: created.Units[0].ID, Name: "app", Image: "nextcloud", Version: "29.0.6"}, {Name: "redis", Image: "redis", Version: "7.4"}}
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+created.ID, request); got.Code != http.StatusOK {
		t.Fatalf("édition: %d %s", got.Code, got.Body.String())
	}
	after, err := server.Server.reader.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Units) != 2 || after.Units[0].Version != "29.0.6" {
		t.Fatalf("unités %+v", after.Units)
	}
	if files := after.Units[0].Files; len(files) != 1 || files[0].Name != "php.ini" || files[0].Content != "memory_limit = 512M\n" {
		t.Fatalf("les fichiers de l'unité gardée : %+v", files)
	}
	if len(after.Units[1].Files) != 0 {
		t.Fatalf("une unité nouvelle a des fichiers : %+v", after.Units[1].Files)
	}
}

// T06-20 : l'écran et l'API ne portent pas les commandes (pre_deploy,
// migrates_on_start, first_start), posées par apply seul. Une édition par
// l'API les garde : elle n'effacerait pas une migration sans le dire.
func TestAPI_UpdateDeclaredService_KeepsTheCommands(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	var created declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/directory/services", nextcloudRequest(remoteID)), &created)
	ctx := context.Background()
	read, err := server.Server.reader.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	byApply := read.Definition()
	byApply.Units[0].PreDeploy, byApply.Units[0].MigratesOnStart = [][]string{{"php", "occ", "upgrade"}}, true
	byApply.FirstStart = &agentwire.UnitCommand{Unit: "app", Command: []string{"php", "occ", "maintenance:install"}}
	if _, err := server.Server.directory.UpdateService(ctx, created.ID, byApply); err != nil {
		t.Fatal(err)
	}

	request := nextcloudRequest(remoteID)
	request.Units = []unitRequest{{ID: created.Units[0].ID, Name: "app", Image: "nextcloud", Version: "29.0.6"}}
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/services/"+created.ID, request); got.Code != http.StatusOK {
		t.Fatalf("édition: %d %s", got.Code, got.Body.String())
	}
	after, err := server.Server.reader.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	app := after.Units[0]
	if app.Version != "29.0.6" || !slices.Equal(app.PreDeploy[0], []string{"php", "occ", "upgrade"}) || !app.MigratesOnStart {
		t.Fatalf("l'unité gardée : %+v", app)
	}
	if after.FirstStart == nil || after.FirstStart.Unit != "app" {
		t.Fatalf("first_start : %+v", after.FirstStart)
	}
}
