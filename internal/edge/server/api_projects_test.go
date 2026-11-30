package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Un petit VPS : « socle » ne porte que le proxy, deux projets d'un service
// chacun, un service lancé à la main que rien ne range.
func (ts *testServer) seedSmallVPS(t *testing.T) (socle directory.Project) {
	t.Helper()
	socle = ts.createProject(t, directory.BaseProjectName)
	ts.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Provides:      []directory.Capability{directory.CapabilityProxy, directory.CapabilityTLS},
		Units:         []directory.UnitDefinition{{Name: "caddy", Version: "2.8.4", SystemdUnit: "caddy.service", Ports: []string{"443"}}},
		EnvironmentID: socle.Environments[0].ID,
	})
	for _, name := range []string{"blog", "nextcloud"} {
		project := ts.createProject(t, name)
		ts.createService(t, directory.ServiceDefinition{
			MachineID: machine.LocalID, Name: name, Nature: directory.NatureApplication, Origin: directory.OriginContainer,
			Units:         []directory.UnitDefinition{{Name: name, Image: "ghost", Version: "5.0", ContainerName: name}},
			EnvironmentID: project.Environments[0].ID,
		})
	}
	ts.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "whoami", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "whoami", Image: "traefik/whoami", Version: "v1.10", ContainerName: "whoami"}},
	})
	return socle
}

func (ts *testServer) createProject(t *testing.T, name string) directory.Project {
	t.Helper()
	project, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func (ts *testServer) createService(t *testing.T, definition directory.ServiceDefinition) directory.Service {
	t.Helper()
	created, err := ts.directory.CreateService(context.Background(), definition)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func shownNames(t *testing.T, server *testServer) (names []string, base []string, unfiled int) {
	t.Helper()
	var listed shownProjectsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/projects", nil), &listed)
	for _, project := range listed.Projects {
		names = append(names, project.Name)
		if project.Base {
			base = append(base, project.Name)
		}
	}
	return names, base, listed.Unfiled
}

// R-C1-10 : « socle » ne paraît pas dans la liste Projets tant qu'il ne
// contient que le proxy ; dès qu'il porte autre chose, il paraît, rangé en
// dernier. Les non rangés sont comptés pour leur tuile (R-OBJ-3).
func TestR_C1_10_TheSocleWithOnlyTheProxyIsNotListed(t *testing.T) {
	server := newTestServer(t)
	socle := server.seedSmallVPS(t)

	names, base, unfiled := shownNames(t, server)
	if !slices.Equal(names, []string{"blog", "nextcloud"}) || len(base) != 0 {
		t.Fatalf("listed %v, base %v: want blog, nextcloud, no socle", names, base)
	}
	// Le chiffre de l'entrée Projets compte la même liste.
	var counts countsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/counts", nil), &counts)
	if counts.Projects != 2 {
		t.Fatalf("counts.projects %d, want 2", counts.Projects)
	}
	if unfiled != 1 {
		t.Fatalf("unfiled %d, want 1 (whoami)", unfiled)
	}
	// La liste des formulaires, elle, garde « socle » : on y range encore.
	var all projectsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects", nil), &all)
	if !slices.ContainsFunc(all.Projects, func(project projectJSON) bool { return project.Name == directory.BaseProjectName }) {
		t.Fatal("socle missing from /api/directory/projects")
	}

	// Le SSO rejoint le socle : il ne contient plus que le proxy.
	server.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "authelia", Nature: directory.NatureInfra, Origin: directory.OriginContainer,
		Provides:      []directory.Capability{directory.CapabilitySSO},
		Units:         []directory.UnitDefinition{{Name: "authelia", Image: "authelia/authelia", Version: "4.38", ContainerName: "authelia"}},
		EnvironmentID: socle.Environments[0].ID,
	})
	names, base, _ = shownNames(t, server)
	if !slices.Equal(names, []string{"blog", "nextcloud", directory.BaseProjectName}) || !slices.Equal(base, []string{directory.BaseProjectName}) {
		t.Fatalf("listed %v, base %v: want socle last, as base", names, base)
	}
}

// Un projet dont chaque service a la nature infra se range avec le socle,
// en dernier (C1 §5) ; un projet vide reste parmi les autres.
func TestAPI_ShownProjects_RanksInfraProjectsLast(t *testing.T) {
	server := newTestServer(t)
	edge := server.createProject(t, "edge")
	server.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "dns", Nature: directory.NatureInfra, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: "dns", Image: "coredns/coredns", Version: "1.11.1", ContainerName: "dns"}},
		EnvironmentID: edge.Environments[0].ID,
	})
	server.createProject(t, "zeta")
	names, base, unfiled := shownNames(t, server)
	if !slices.Equal(names, []string{"zeta", "edge"}) || !slices.Equal(base, []string{"edge"}) || unfiled != 0 {
		t.Fatalf("listed %v, base %v, unfiled %d", names, base, unfiled)
	}
}

// Un environnement se lit seul, avec son projet ; un identifiant inconnu
// répond 404.
func TestAPI_GetEnvironment(t *testing.T) {
	server := newTestServer(t)
	project := server.createProject(t, "blog")
	var got environmentDetailJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/environments/"+project.Environments[0].ID, nil), &got)
	if got.ProjectID != project.ID || got.ProjectName != "blog" || got.Name != directory.MainEnvironmentName || !got.Main {
		t.Fatalf("environment %+v", got)
	}
	if unknown := callAPI(server.Server, http.MethodGet, "/api/environments/env_0000000000000000", nil); unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown environment: %d", unknown.Code)
	}
}

// La recherche à plat filtre par environnement et sur les non rangés.
func TestAPI_DeclaredServices_FilterByEnvironmentAndUnplaced(t *testing.T) {
	server := newTestServer(t)
	server.seedSmallVPS(t)
	var projects projectsResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	blog := projects.Projects[slices.IndexFunc(projects.Projects, func(project projectJSON) bool { return project.Name == "blog" })]
	var inBlog declaredServicesResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services?environment="+blog.Environments[0].ID, nil), &inBlog)
	if len(inBlog.Services) != 1 || inBlog.Services[0].Name != "blog" {
		t.Fatalf("environment: %+v", inBlog.Services)
	}
	var unplaced declaredServicesResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services?unplaced=1", nil), &unplaced)
	if len(unplaced.Services) != 1 || unplaced.Services[0].Name != "whoami" || len(unplaced.Services[0].Units) != 1 {
		t.Fatalf("unplaced: %+v", unplaced.Services)
	}
}

// R-OBJ-3 (FIX-E0506) : la tuile des non rangés compte aussi les piles vues
// sur les machines et pas déclarées (les propositions), pour que ranger tienne
// en deux gestes ; une pile ignorée n'y est pas.
func TestR_OBJ_3_TheUnfiledTileCountsSeenStacksToo(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	server.seedContainers(t)
	server.seedGaps(t)
	proposals, err := server.directory.Proposals(context.Background())
	if err != nil || len(proposals) == 0 {
		t.Fatalf("proposals %v, err %v: the fixture must offer at least one", proposals, err)
	}
	seen := len(proposals)

	read := func() shownProjectsResponse {
		var listed shownProjectsResponse
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/projects", nil), &listed)
		return listed
	}
	before := read()
	if before.UnfiledSeen != seen {
		t.Fatalf("unfiled_seen %d, want %d (the proposals)", before.UnfiledSeen, seen)
	}
	if before.Unfiled < before.UnfiledSeen {
		t.Fatalf("unfiled %d must include the %d seen", before.Unfiled, before.UnfiledSeen)
	}

	body := ignoredRequest{MachineID: remoteID, Kind: "compose_project", Value: "nextcloud"}
	if got := callAPI(server.Server, http.MethodPost, "/api/directory/ignored", body); got.Code != http.StatusNoContent {
		t.Fatalf("ignore: %d %s", got.Code, got.Body.String())
	}
	after := read()
	if after.UnfiledSeen >= before.UnfiledSeen || after.Unfiled != before.Unfiled-(before.UnfiledSeen-after.UnfiledSeen) {
		t.Fatalf("ignored stack still counted: before %+v after %+v", before, after)
	}
}

type unreadableContainers struct{ directory.Containers }

func (unreadableContainers) List(context.Context, string) ([]container.Container, error) {
	return nil, errors.New("containers unreadable")
}

// FIX-E0506 : les compteurs du menu ne lisent pas les conteneurs ; leur panne
// ne les fait pas tomber, la liste Projets (qui compte les propositions) si.
func TestAPI_CountsSurviveUnreadableContainers(t *testing.T) {
	server := newTestServer(t)
	server.seedSmallVPS(t)
	server.directory.SetObserved(unreadableContainers{}, nil)

	var counts countsResponse
	response := callAPI(server.Server, http.MethodGet, "/api/counts", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("counts: %d %s", response.Code, response.Body.String())
	}
	decodeAPI(t, response, &counts)
	if counts.Projects != 2 {
		t.Fatalf("counts.projects %d, want 2", counts.Projects)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/projects", nil); got.Code == http.StatusOK {
		t.Fatal("the Projects list must fail when the containers cannot be read")
	}
}
