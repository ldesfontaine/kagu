package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// seedSharedService range wordpress dans blog/production, sur la machine
// distante, et matomo dans son propre projet, sur la machine Kagu : le
// service partagé vit dans son projet, une seule fois.
func (ts *testServer) seedSharedService(t *testing.T) (wordpress, matomo directory.Service) {
	t.Helper()
	ctx := context.Background()
	place := func(project, machineID, name string) directory.Service {
		created, err := ts.directory.CreateProject(ctx, directory.ProjectDefinition{Name: project})
		if err != nil {
			t.Fatal(err)
		}
		service, err := ts.directory.CreateService(ctx, directory.ServiceDefinition{
			MachineID: machineID, Name: name, Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: name,
			EnvironmentID: created.Environments[0].ID, Units: []directory.UnitDefinition{{Name: name, Image: name}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return service
	}
	return place("blog", remoteID, "wordpress"), place("matomo", machine.LocalID, "matomo")
}

// R-C1-6 : un service partagé se montre par un lien « dépend de », jamais par
// un second rangement. Un jeton limité à la machine de blog/production (la
// portée par environnement attend T11-03) déclare le lien de wordpress vers
// matomo, reçoit son identifiant, puis le retire avec lui ; aucun des deux ne
// change d'environnement. Le lien d'un service hors de sa portée lui est
// refusé, à la déclaration comme au retrait, même s'il arrive chez lui.
func TestR_C1_6_ASharedServiceIsShownByALinkNeverPlacedTwice(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	wordpress, matomo := server.seedSharedService(t)
	bearer, _, err := server.apiTokens.Create(context.Background(), apitoken.Request{
		Client: "test", Name: "blog", Scope: apitoken.ScopeWrite, Verbs: []string{"link.declare", "link.remove"},
		Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	link := func(from, to directory.Service) string {
		return `{"from_service_id":"` + from.ID + `","to_service_id":"` + to.ID + `","port":8080}`
	}

	declared := verbDone(t, "declare", callBearerBody(server.Server, http.MethodPost, "/api/directory/links", bearer, link(wordpress, matomo)))
	if declared.Verb != "link.declare" || declared.ObjectID == nil || *declared.ObjectID == "" || declared.RunID != nil || declared.ReverseWith != "link.remove" {
		t.Fatalf("declare: %+v, want the link identifier and link.remove", declared)
	}
	shown := serviceLinksOf(t, server, matomo.ID).Links
	if len(shown) != 1 || shown[0].ID != *declared.ObjectID || shown[0].Direction != "incoming" || shown[0].Peer.ServiceID != wordpress.ID {
		t.Fatalf("matomo shows %+v, want the link from wordpress", shown)
	}
	requireEnvironments(t, server, wordpress, matomo)

	removed := verbDone(t, "remove", callBearerBody(server.Server, http.MethodDelete, "/api/directory/links/"+*declared.ObjectID, bearer, ""))
	if removed.Verb != "link.remove" || removed.ReverseWith != "link.declare" {
		t.Fatalf("remove: %+v", removed)
	}
	if shown := serviceLinksOf(t, server, wordpress.ID).Links; len(shown) != 0 {
		t.Errorf("the link is still there: %+v", shown)
	}
	requireEnvironments(t, server, wordpress, matomo)

	before := server.latestAuditID(t)
	requireOutOfScope(t, "declare from matomo", callBearerBody(server.Server, http.MethodPost, "/api/directory/links", bearer, link(matomo, wordpress)))
	written, err := server.directory.DeclareLink(context.Background(), directory.LinkDefinition{FromServiceID: matomo.ID, ToServiceID: wordpress.ID, Port: 80})
	if err != nil {
		t.Fatal(err)
	}
	requireOutOfScope(t, "remove from matomo", callBearerBody(server.Server, http.MethodDelete, "/api/directory/links/"+written.ID, bearer, ""))
	requireOutOfScope(t, "unknown link", callBearerBody(server.Server, http.MethodDelete, "/api/directory/links/lnk_inconnu", bearer, ""))
	if shown := serviceLinksOf(t, server, wordpress.ID).Links; len(shown) != 1 || shown[0].ID != written.ID {
		t.Errorf("a refused verb changed the links: %+v", shown)
	}
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.LinkDelete || (event.Action == audit.LinkCreate && event.ObjectID != written.ID) {
			t.Errorf("a refused verb was written: %+v", event)
		}
	}
}

// verbDone : le verbe a été fait (200), sa réponse lue.
func verbDone(t *testing.T, label string, got *httptest.ResponseRecorder) verbReplyJSON {
	t.Helper()
	if got.Code != http.StatusOK {
		t.Fatalf("%s: %d %s, want 200", label, got.Code, got.Body.String())
	}
	return replyOf(t, got)
}

// requireEnvironments : chaque service reste rangé où il était, une fois.
func requireEnvironments(t *testing.T, ts *testServer, services ...directory.Service) {
	t.Helper()
	for _, want := range services {
		read, err := ts.reader.GetDeclaredService(context.Background(), want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if read.EnvironmentID != want.EnvironmentID {
			t.Errorf("%s moved from %s to %s", want.Name, want.EnvironmentID, read.EnvironmentID)
		}
	}
}

// La route de l'opérateur rend l'identifiant du lien qu'elle écrit, celui
// que son retrait vise.
func TestAPI_CreateLink_ReturnsTheLinkIdentifier(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	wordpress, matomo := server.seedSharedService(t)
	got := callAPI(server.Server, http.MethodPost, "/api/directory/links", map[string]any{"from_service_id": wordpress.ID, "to_service_id": matomo.ID, "port": 8080})
	if got.Code != http.StatusCreated {
		t.Fatalf("create: %d %s, want 201", got.Code, got.Body.String())
	}
	var created linkCreatedJSON
	decodeAPI(t, got, &created)
	if shown := serviceLinksOf(t, server, wordpress.ID).Links; len(shown) != 1 || shown[0].ID != created.ID {
		t.Fatalf("created %q, the service shows %+v", created.ID, shown)
	}
	goldentest.Compare(t, filepath.Join("testdata", "link_created.golden.json"), normalize(got.Body.String()))
}
