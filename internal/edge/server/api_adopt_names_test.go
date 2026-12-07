package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const adoptNamesWitness = "S3cr3t-valeur-temoin-4d1c"

// adoptNamesSetup déclare le service « wiki », lancé à la main dans /opt/wiki,
// sur une machine dont l'agent tient docker.deploy et rapporte son conteneur.
func adoptNamesSetup(t *testing.T, server *testServer) (serviceID, token string) {
	t.Helper()
	enrolled, _ := server.enroll(t, "vps-paris-1", remoteID)
	session, err := server.machines.Connect(context.Background(), enrolled, "192.0.2.1", "v0.0.1", "observe,docker.deploy", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.machines.NoteRootDir(context.Background(), session.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
	created, err := server.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "wiki",
		Units: []directory.UnitDefinition{{Name: "app", Image: "ghcr.io/requarks/wiki", Version: "2.5"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wiki := container.Observed{
		ContainerID: strings.Repeat("c", 64), Name: "wiki-app-1", Group: "wiki", ComposeService: "app",
		ComposeDir: "/opt/wiki", ComposeFile: "/opt/wiki/compose.yml", Image: "ghcr.io/requarks/wiki:2.5",
		State: container.StateRunning, CreatedAt: testNow,
	}
	inventory := container.Report{Engine: &container.EngineReport{Present: true}, Complete: true, Inventory: []container.Observed{wiki}}
	if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Services: &inventory}); got.Code != http.StatusNoContent {
		t.Fatalf("signal: %d %s", got.Code, got.Body.String())
	}
	storetest.AnnounceKinds(t, server.machines, enrolled.Agent.ID)
	return created.ID, session.Token
}

// proposeAdoptionAnswering ouvre la page « Prendre en main » pendant que
// l'agent rend, pour son ordre de lecture, ces noms ; rend la réponse brute de
// POST …/propose-adoption et le code qu'a eu le rapport de l'agent. Un rapport
// refusé laisse la requête attendre : on la coupe alors par son contexte.
func proposeAdoptionAnswering(t *testing.T, server *testServer, serviceID, token string, names []string) (*httptest.ResponseRecorder, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		request := newAPIRequest(http.MethodPost, "/api/directory/services/"+serviceID+"/actions/propose-adoption", map[string]any{}).WithContext(ctx)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		answered <- recorder
	}()
	deadline := time.After(30 * time.Second)
	for {
		runs, err := server.db.ListActionRuns(context.Background(), action.Query{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range runs {
			if run.Kind != agentwire.KindDockerEnvNames || run.State.IsFinished() {
				continue
			}
			finished := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded, EnvNames: names}}}
			code := server.agentPost(token, "/agent/signal", agentwire.SignalRequest{Actions: &finished}).Code
			if code != http.StatusNoContent {
				cancel()
			}
			return <-answered, code
		}
		select {
		case <-deadline:
			t.Fatal("the read order never left")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// « Ni dans la réponse de l'API » : un agent qui rend « NOM=valeur » parmi
// les noms voit son résultat refusé en entier, et la réponse de la page ne
// porte pas un octet de la valeur ; les noms sont dits non lus.
func TestR_MODE_5_AValueSlippedIntoANameNeverReachesTheAPIResponse(t *testing.T) {
	server := newTestServer(t)
	serviceID, token := adoptNamesSetup(t, server)

	response, code := proposeAdoptionAnswering(t, server, serviceID, token, []string{"DB_HOST", "DB_PASSWORD=" + adoptNamesWitness})
	if code == http.StatusNoContent {
		t.Fatalf("a report with a value in a name was accepted")
	}
	if response.Code != http.StatusOK {
		t.Fatalf("propose: %d %s", response.Code, response.Body.String())
	}
	if bytes.Contains(response.Body.Bytes(), []byte(adoptNamesWitness)) || bytes.Contains(response.Body.Bytes(), []byte("DB_HOST")) {
		t.Fatalf("the response carries what the agent slipped in: %s", response.Body.String())
	}
	var page adoptionJSON
	decodeAPI(t, response, &page)
	if page.EnvNamesRead || len(page.EnvNames) != 0 {
		t.Fatalf("names read %v: %v", page.EnvNamesRead, page.EnvNames)
	}
}

// Les noms sains que l'agent lit vont à la page, « lus » ; les valeurs, il
// n'en rend aucune.
func TestR_MODE_5_TheNamesTheAgentReadsReachThePage(t *testing.T) {
	server := newTestServer(t)
	serviceID, token := adoptNamesSetup(t, server)

	response, code := proposeAdoptionAnswering(t, server, serviceID, token, []string{"DB_HOST", "DB_PASSWORD"})
	if code != http.StatusNoContent || response.Code != http.StatusOK {
		t.Fatalf("report %d, propose %d %s", code, response.Code, response.Body.String())
	}
	var page adoptionJSON
	decodeAPI(t, response, &page)
	if !page.EnvNamesRead || len(page.EnvNames) != 2 || page.EnvNames[0] != "DB_HOST" || page.EnvNames[1] != "DB_PASSWORD" {
		t.Fatalf("names read %v: %v\n%s", page.EnvNamesRead, page.EnvNames, response.Body.String())
	}
}
