package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

func TestAPI_CreateMachineToken_ShowsTheTokenOnceAndListsItAsPending(t *testing.T) {
	server := joinServer(t)
	recorder := callAPI(server.Server, http.MethodPost, "/api/machines/tokens", tokenRequest{Name: "vps-paris-1", Set: "manage"})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response tokenResponse
	decodeAPI(t, recorder, &response)
	_, fingerprint, _ := server.actions.ServerKey()
	want := "curl -fsSL " + brand.ReleaseBaseURL + "/" + version.Number() + "/install.sh | sudo sh -s -- join --server https://kagu.exemple.fr --server-key " + fingerprint + " --rights manage"
	if !tokenValue.MatchString(response.Token) || response.Command != want || response.Set != "manage" || len(response.ReenrollLines) != 0 {
		t.Fatalf("token response %+v\nwant command %q", response, want)
	}
	if !strings.HasPrefix(response.CloudInit, "#cloud-config\n") || strings.Count(response.CloudInit, response.Token) != 1 || !strings.Contains(response.CloudInit, "--server-key "+fingerprint) {
		t.Fatalf("cloud-init block: %q", response.CloudInit)
	}
	pending, err := server.machines.PendingTokens(context.Background())
	if err != nil || len(pending) != 1 || pending[0].Name != "vps-paris-1" {
		t.Fatalf("pending %+v %v", pending, err)
	}
	list := callAPI(server.Server, http.MethodGet, "/api/machines", nil)
	if !strings.Contains(list.Body.String(), pending[0].Masked()) || tokenValue.MatchString(list.Body.String()) {
		t.Fatal("the list must show the masked token and never the cleartext")
	}

	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/tokens/"+pending[0].ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodDelete, "/api/machines/tokens/"+pending[0].ID, nil); got.Code != http.StatusNoContent {
		t.Fatalf("cancel again: %d", got.Code)
	}
	if pending, _ := server.machines.PendingTokens(context.Background()); len(pending) != 0 {
		t.Fatalf("still pending %+v", pending)
	}
}

// R-DROIT-6, N-M8 : le jeu est dans la ligne, en clair, jamais dans le
// jeton ; la ligne lance le script de l'adresse des versions, jamais une
// adresse du serveur en tête de curl, et ne porte pas le jeton. Le jeton ne
// garde que le jeu affiché, pour l'écran. Un jeu inconnu, ou pas de jeu, ne
// fait naître aucun jeton.
func TestR_DROIT_6_TheRightsSetIsInTheLineNeverInTheToken(t *testing.T) {
	for _, set := range agentpolicy.Sets() {
		server := joinServer(t)
		var response tokenResponse
		decodeAPI(t, callAPI(server.Server, http.MethodPost, "/api/machines/tokens", tokenRequest{Name: "vps-paris-1", Set: string(set)}), &response)
		if !strings.HasSuffix(response.Command, " --rights "+string(set)) {
			t.Errorf("%s: the line does not carry the set: %q", set, response.Command)
		}
		fetched := strings.Fields(response.Command)[2]
		if strings.Contains(response.Command, response.Token) || strings.HasPrefix(fetched, server.publicURL) || !strings.HasPrefix(fetched, brand.ReleaseBaseURL+"/") {
			t.Errorf("%s: the line carries the token or fetches from serve: %q", set, response.Command)
		}
		pending, _ := server.machines.PendingTokens(context.Background())
		shown, _ := agentpolicy.NormalizePolicyRights(setRightsShown(set))
		if len(pending) != 1 || agentpolicy.FormatCapabilities(pending[0].Capabilities) != agentpolicy.FormatCapabilities(shown) {
			t.Errorf("%s: the token keeps %+v", set, pending)
		}
	}
	server := joinServer(t)
	for _, request := range []map[string]any{{"name": "vps-lyon-2"}, {"name": "vps-lyon-2", "set": "everything"}, {"name": "vps-lyon-2", "capabilities": []map[string]any{{"name": "docker.deploy"}}}} {
		if got := callAPI(server.Server, http.MethodPost, "/api/machines/tokens", request); got.Code == http.StatusCreated {
			t.Errorf("%v: a token was issued", request)
		}
	}
	if pending, _ := server.machines.PendingTokens(context.Background()); len(pending) != 0 {
		t.Fatalf("tokens issued without a set: %+v", pending)
	}
}

// R-B1-13 : sans adresse publique en https, aucune ligne et aucun jeton ;
// la liste dit que l'ajout attend un domaine, avec la commande.
func TestAPI_CreateMachineToken_NeedsADomain(t *testing.T) {
	for _, address := range []string{"", "http://kagu.exemple.fr"} {
		server := newTestServer(t)
		server.publicURL = address
		got := callAPI(server.Server, http.MethodPost, "/api/machines/tokens", tokenRequest{Name: "vps-paris-1", Set: "observe"})
		if got.Code != http.StatusConflict || errorCode(t, got) != "machine.join_needs_domain" {
			t.Fatalf("%q: %d %s", address, got.Code, got.Body.String())
		}
		if pending, _ := server.machines.PendingTokens(context.Background()); len(pending) != 0 {
			t.Fatalf("%q: a token was issued", address)
		}
		var list machinesResponse
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/machines", nil), &list)
		if list.Join == nil || list.Join.Ready || list.Join.DomainLine != "sudo kagu setup --domain" || len(list.Join.Sets) != 3 {
			t.Fatalf("%q: join offer %+v", address, list.Join)
		}
	}
	var list machinesResponse
	decodeAPI(t, callAPI(joinServer(t).Server, http.MethodGet, "/api/machines", nil), &list)
	if list.Join == nil || !list.Join.Ready {
		t.Fatalf("join offer with a domain: %+v", list.Join)
	}
}

func TestAPI_CreateMachineToken_RefusesABadNameWithItsKey(t *testing.T) {
	server := joinServer(t)
	got := callAPI(server.Server, http.MethodPost, "/api/machines/tokens", tokenRequest{Name: "VPS Paris", Set: "observe"})
	if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "machine.name_invalid" {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/tokens", map[string]any{"name": "x", "extra": 1}); got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadJSON {
		t.Fatalf("unknown field: %d %s", got.Code, got.Body.String())
	}
}

func TestAPI_Reenroll_IssuesATokenForTheSameMachine(t *testing.T) {
	server := joinServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	recorder := callAPI(server.Server, http.MethodPost, "/api/machines/"+remoteID+"/actions/reenroll", reenrollRequest{Set: "observe"})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response tokenResponse
	decodeAPI(t, recorder, &response)
	if response.Name != "vps-paris-1" || !tokenValue.MatchString(response.Token) || !strings.HasSuffix(response.Command, " --rights observe") || !slices.Equal(response.ReenrollLines, machine.ReenrollLines()) {
		t.Fatalf("token response %+v", response)
	}
	// Une machine qui revient n'est pas une VM neuve : pas de cloud-init.
	if response.CloudInit != "" {
		t.Fatalf("a re-enrollment offered a cloud-init block: %q", response.CloudInit)
	}
	pending, _ := server.machines.PendingTokens(context.Background())
	if len(pending) != 1 || pending[0].MachineID != remoteID {
		t.Fatalf("pending %+v", pending)
	}
	// La machine Kagu ne s'enrôle que par sa socket : setup la refait.
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/local/actions/reenroll", reenrollRequest{Set: "observe"}); got.Code != http.StatusConflict || errorCode(t, got) != "machine.local_reenroll_by_setup" {
		t.Fatalf("reenroll local: %d %s", got.Code, got.Body.String())
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/nope/actions/reenroll", reenrollRequest{Set: "observe"}); got.Code != http.StatusNotFound {
		t.Fatalf("reenroll unknown: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/machines/"+remoteID+"/actions/reenroll", nil); got.Code == http.StatusCreated {
		t.Fatalf("reenroll without a set: %d", got.Code)
	}
}

// R-B1-11 : la tuile lit l'avancement sur le jeton par
// GET /api/machines/tokens/{id}/progress, sans le jeton ; un jeton d'API le
// lit aussi (niveau 0). Enrôlée, la fiche rend la même frise ; un jeton
// inconnu répond 404.
func TestAPI_TokenProgress_TheTileThenTheSheetReadTheSameSteps(t *testing.T) {
	server := joinServer(t)
	ctx := context.Background()
	cleartext, token, err := server.machines.CreateToken(ctx, "vps-paris-1", machine.RoleGeneric, nil)
	if err != nil {
		t.Fatal(err)
	}
	checked := []step.Step{{Key: step.EnrollSystem, State: step.StateDone, Detail: "Debian 12, amd64", At: time.Unix(1_800_000_000, 0)}}
	if err := server.machines.RecordJoinProgress(ctx, cleartext, checked); err != nil {
		t.Fatal(err)
	}
	var tile arrivalJSON
	read := callBearer(server.Server, "/api/machines/tokens/"+token.ID+"/progress", server.issueAPIToken(t, "mcp-maison"))
	decodePlainAPI(t, read, &tile)
	if tile.State != machine.ArrivalPending || len(tile.Steps) != 1 || tile.Steps[0].Detail != "Debian 12, amd64" || strings.Contains(read.Body.String(), cleartext) {
		t.Fatalf("progress %s", read.Body.String())
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/machines/tokens/0000000000000000/progress", nil); got.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", got.Code)
	}

	public, _, _ := ed25519.GenerateKey(rand.Reader)
	enrolled, err := server.machines.Enroll(ctx, machine.Enrollment{MachineID: remoteID, PublicKey: public, Token: cleartext, Hostname: "vps", OS: "Debian 12", Arch: "amd64", AgentVersion: "v0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var sheet machineSheetJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/machines/"+enrolled.ID, nil), &sheet)
	if len(sheet.Arrival) != 1 || sheet.Arrival[0].Key != step.EnrollSystem {
		t.Fatalf("sheet arrival %+v", sheet.Arrival)
	}
}

// SECU-LISTE-2 : les gestes d'enrôlement vivent seuls dans api_enrollment.go,
// pour que la liste des fichiers de sécurité ne nomme pas api_machines.go.
func TestR_SECU_LISTE_2_EnrollmentHandlersLiveInAPIEnrollment(t *testing.T) {
	handlers := []string{"createMachineToken", "cancelMachineToken", "reenrollMachine", "getTokenProgress", "getAgentMigration"}
	declaredIn := func(file string) map[string]bool {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, declaration := range parsed.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok {
				names[function.Name.Name] = true
			}
		}
		return names
	}
	enrollment, machines := declaredIn("api_enrollment.go"), declaredIn("api_machines.go")
	for _, handler := range handlers {
		if !enrollment[handler] {
			t.Errorf("%s is missing from api_enrollment.go", handler)
		}
		if machines[handler] {
			t.Errorf("%s is still in api_machines.go", handler)
		}
	}
}
