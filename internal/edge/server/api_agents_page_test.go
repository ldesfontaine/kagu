package server

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// connectedAgent branche un agent IA comme la page « Agents IA » : les valeurs
// que l'API offre (connect), rien de plus, sans portée. Rend le jeton en clair.
func (b environmentBench) connectedAgent(t *testing.T, name string) (string, apiTokenCreated) {
	t.Helper()
	var offered apiTokensResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/settings/api-tokens", nil), &offered)
	got := callAPI(b.Server, http.MethodPost, "/api/settings/api-tokens", map[string]any{
		"client": "test", "name": name, "usage": offered.Connect.Usage, "scope": offered.Connect.Scope,
		"verbs": offered.Connect.Verbs, "expires_in_days": offered.Connect.Days,
	})
	if got.Code != http.StatusCreated {
		t.Fatalf("connect: %d %s", got.Code, got.Body.String())
	}
	var created apiTokenCreated
	decodeAPI(t, got, &created)
	return created.Token, created
}

// breakServices observe la machine Kagu et y pose, pour chacun de ces services,
// un conteneur qui redémarre sans fin : un service n'a un état montré que sur
// une machine qu'on observe, et ce conteneur le met en échec.
func (b environmentBench) breakServices(t *testing.T, serviceIDs ...string) {
	t.Helper()
	ctx := context.Background()
	local, err := b.machines.Get(ctx, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.machines.Connect(ctx, local.Machine, "127.0.0.1", "v0.0.1", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	report := container.Report{Complete: true}
	for index, id := range serviceIDs {
		found, err := b.db.GetDeclaredService(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		digit := strings.Repeat(string(rune('a'+index)), 64)
		report.Inventory = append(report.Inventory, container.Observed{
			ContainerID: digit, Name: found.Units[0].ContainerName, ImageID: "sha256:" + digit, State: container.StateRestarting, CreatedAt: testNow.Add(-time.Hour),
		})
	}
	if err := b.containers.Record(ctx, machine.LocalID, report); err != nil {
		t.Fatal(err)
	}
}

func (b environmentBench) baseService(t *testing.T) string {
	t.Helper()
	return b.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginContainer,
		Provides:      []directory.Capability{directory.CapabilityProxy},
		Units:         []directory.UnitDefinition{{Name: "caddy", Image: "caddy", Version: "2.8.4", ContainerName: "caddy-socle"}},
		EnvironmentID: b.base,
	}).ID
}

// R-G2-10 (critère 7 de G2) : « Brancher un agent IA » préremplit l'usage
// agent, l'écriture, les verbes de niveau 1 d'un service et « lire les
// journaux », 90 jours ; sans portée limitée, tous les environnements y sont,
// ceux créés plus tard aussi, et le socle jamais.
func TestR_G2_10_ConnectingAnAgentOnceCoversEveryEnvironmentButTheBase(t *testing.T) {
	bench := newEnvironmentBench(t)
	var offered apiTokensResponse
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/settings/api-tokens", nil), &offered)
	connect := offered.Connect
	if connect.Usage != "agent" || connect.Scope != "write" || connect.Days != 90 {
		t.Fatalf("connect = %+v", connect)
	}
	wanted := []string{verb.StartService, verb.StopService, verb.DeployService, verb.RevertService, verb.DeclareService, verb.DeclareLink, verb.RemoveLink, verb.LogsRead}
	if strings.Join(connect.Verbs, ",") != strings.Join(wanted, ",") {
		t.Errorf("verbs = %v, want %v", connect.Verbs, wanted)
	}
	for _, id := range connect.Verbs {
		if found, isVerb := verb.Default.Lookup(id); isVerb && found.Level != 1 {
			t.Errorf("%s is level %d, only level 1 is checked", id, found.Level)
		}
	}

	bearer, created := bench.connectedAgent(t, "agent")
	if created.Item.Usage != "agent" || created.Item.Environments != nil || created.Item.Machines != nil || created.Item.Services != nil {
		t.Fatalf("the default token is limited: %+v", created.Item)
	}
	requireJudged(t, "an environment of the token's day", bench.call(t, verb.StopService, bench.web, "{}", bearer), true)

	// Un environnement créé après le jeton est dans sa portée.
	later, err := bench.directory.CreateEnvironment(context.Background(), bench.projectID, "recette")
	if err != nil {
		t.Fatal(err)
	}
	laterService := bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "later", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: "later", Image: "ghost", Version: "5.0", ContainerName: "later"}},
		EnvironmentID: later.ID,
	}).ID
	requireJudged(t, "an environment created after the token", bench.call(t, verb.StopService, laterService, "{}", bearer), true)

	// Le socle reste fermé, et un verbe de niveau 2 n'est pas porté.
	got := bench.call(t, verb.StopService, bench.baseService(t), "{}", bearer)
	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenProtected {
		t.Errorf("the base: %d %s", got.Code, got.Body.String())
	}
	if got := bench.call(t, "service.remove", bench.web, "{}", bearer); got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenVerbForbidden {
		t.Errorf("a level 2 verb: %d %s", got.Code, got.Body.String())
	}

	// Créer avec « socle » dans la portée est refusé.
	refused := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", map[string]any{
		"client": "test", "name": "socle", "scope": "write", "verbs": connect.Verbs, "environments": []string{bench.base},
	})
	if refused.Code != http.StatusUnprocessableEntity || errorCode(t, refused) != "api_token.socle_out_of_reach" {
		t.Errorf("the base in a reach: %d %s", refused.Code, refused.Body.String())
	}
}

// R-G2-10 : aucune route ne crée un jeton depuis la fiche d'un service ; le
// jeton se crée à un seul endroit, sous /api/settings/api-tokens.
func TestR_G2_10_NoRouteCreatesATokenFromAService(t *testing.T) {
	routes, err := os.ReadFile("testdata/routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range strings.Split(string(routes), "\n") {
		if strings.Contains(route, "service") && strings.Contains(route, "token") && strings.HasPrefix(route, "POST ") {
			t.Errorf("a route creates a token from a service: %s", route)
		}
	}
}

// R-GESTE-9 (critère 8 de G1, partie jeton) : un jeton créé par défaut lit
// GET /api/attention, y voit l'échec d'un service, et rien du socle ni des
// demandes en attente (W-M3, troisième clause, ARB-405 §3.3).
func TestR_GESTE_9_ADefaultTokenReadsTheAttentionListWithoutTheBase(t *testing.T) {
	bench := newEnvironmentBench(t)
	baseService := bench.baseService(t)
	bench.breakServices(t, bench.web, baseService)
	bearer, _ := bench.connectedAgent(t, "agent")
	bench.fileVerbRequest(t, remoteID)
	// Une alerte d'une sonde du socle et celle du compte : la portée les juge
	// par la machine et le service de l'alerte, jamais par le genre de l'objet.
	baseProbe, err := bench.probes.Create(context.Background(), probe.Definition{
		Name: "base caddy", Kind: probe.KindTCP, Target: "127.0.0.1:2019", MachineID: machine.LocalID, ServiceID: baseService,
	})
	if err != nil {
		t.Fatal(err)
	}
	bench.alerts.ProbeCredentialsRemoved(context.Background(), baseProbe)
	bench.alerts.TOTPLocked(context.Background(), auth.TOTPLock{Username: "operator", Source: "203.0.113.5", Until: testNow.Add(time.Hour)})
	lines := bench.attentionLines(t)
	if !hasLineOf(lines, baseService) || !hasLineOf(lines, bench.web) || len(lines) < 3 {
		t.Fatalf("the session does not see both failures and the request: %+v", lines)
	}
	if !hasLineOf(lines, baseProbe.ID) || !hasLineOf(lines, "operator") {
		t.Fatalf("the session does not see the probe and account alerts: %+v", lines)
	}

	got := callBearer(bench.Server, "/api/attention", bearer)
	if got.Code != http.StatusOK {
		t.Fatalf("attention by token: %d %s", got.Code, got.Body.String())
	}
	var response attentionResponse
	decodeAPI(t, got, &response)
	var seen []attentionLineJSON
	for _, group := range response.Groups {
		if len(group.Lines) == 0 {
			t.Errorf("empty group %s", group.Kind)
		}
		seen = append(seen, group.Lines...)
	}
	if !hasLineOf(seen, bench.web) {
		t.Errorf("the token does not see the failed service: %s", got.Body.String())
	}
	for _, line := range seen {
		if line.Object.ID == baseService || line.Object.Type == "verb_request" || line.Object.ID == baseProbe.ID || line.Object.Type == "account" {
			t.Errorf("the token sees %+v", line)
		}
	}
}

// Un jeton limité à un environnement ne lit que les lignes de cet environnement.
func TestAttention_ALimitedTokenReadsItsReachOnly(t *testing.T) {
	bench := newEnvironmentBench(t)
	bench.breakServices(t, bench.web, bench.stagingWeb)
	bearer := bench.issue(t, "staging", environmentReach(bench.staging), verb.StopService)
	got := callBearer(bench.Server, "/api/attention", bearer)
	var response attentionResponse
	decodeAPI(t, got, &response)
	var seen []attentionLineJSON
	for _, group := range response.Groups {
		seen = append(seen, group.Lines...)
	}
	if !hasLineOf(seen, bench.stagingWeb) || hasLineOf(seen, bench.web) {
		t.Errorf("lines of a staging token: %+v", seen)
	}
}

func hasLineOf(lines []attentionLineJSON, objectID string) bool {
	for _, line := range lines {
		if line.Object.ID == objectID {
			return true
		}
	}
	return false
}

// R-G2-1 : l'entrée « Agents IA » compte les demandes en attente ; le
// compteur est celui du serveur.
func TestR_G2_1_TheCountsSayHowManyRequestsWait(t *testing.T) {
	server := newTestServer(t)
	read := func() int {
		var counts countsResponse
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/counts", nil), &counts)
		return counts.VerbRequests.Pending
	}
	if got := read(); got != 0 {
		t.Fatalf("pending = %d without request", got)
	}
	server.issueAPIToken(t, "mcp-maison")
	server.fileVerbRequest(t, remoteID)
	if got := read(); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}
}

// R-G2-1 : la lecture des demandes est fermée aux jetons, leur nombre aussi ;
// ni le jeton par défaut ni le jeton limité à un environnement ne le lisent.
func TestR_G2_1_ATokenDoesNotCountTheRequests(t *testing.T) {
	bench := newEnvironmentBench(t)
	defaultBearer, _ := bench.connectedAgent(t, "agent")
	limitedBearer := bench.issue(t, "staging", environmentReach(bench.staging), verb.StopService)
	bench.fileVerbRequest(t, remoteID)
	for name, bearer := range map[string]string{"default": defaultBearer, "limited": limitedBearer} {
		got := callBearer(bench.Server, "/api/counts", bearer)
		if got.Code != http.StatusOK {
			t.Fatalf("%s: counts by token: %d %s", name, got.Code, got.Body.String())
		}
		if strings.Contains(got.Body.String(), "verb_requests") {
			t.Errorf("%s: the token reads the requests: %s", name, got.Body.String())
		}
	}
	var counts countsResponse
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/counts", nil), &counts)
	if counts.VerbRequests == nil || counts.VerbRequests.Pending != 1 {
		t.Errorf("the session reads %+v, want 1", counts.VerbRequests)
	}
}

// R-G2-6 : l'usage de chaque jeton est rendu, agent ou ci, pour que la page
// l'affiche et le filtre.
func TestR_G2_6_EachTokenSaysItsUsage(t *testing.T) {
	bench := newEnvironmentBench(t)
	bench.connectedAgent(t, "agent")
	got := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", ciRequest(bench.web))
	if got.Code != http.StatusCreated {
		t.Fatalf("ci token: %d %s", got.Code, got.Body.String())
	}
	var listed apiTokensResponse
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/settings/api-tokens", nil), &listed)
	usages := map[string]string{}
	for _, token := range listed.Tokens {
		usages[token.Name] = token.Usage
	}
	if len(usages) != 2 || usages["agent"] != "agent" || usages["ci-web"] != "ci" {
		t.Errorf("usages = %v", usages)
	}
}

// R-G2-10 : le nombre de jetons d'agent qui couvrent un service est jugé par
// le serveur, par la portée (serviceInReach), l'usage, et l'échéance ; le jeton
// de CI et un jeton qui ne couvre pas le service ne comptent pas ; le socle
// n'est couvert par aucun ; un jeton ne lit pas ce nombre.
func TestR_G2_10_TheServerCountsTheAgentTokensThatCoverAService(t *testing.T) {
	bench := newEnvironmentBench(t)
	releases := func(serviceID string) releasesJSON {
		var read releasesJSON
		decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/directory/services/"+serviceID+"/releases", nil), &read)
		return read
	}
	if read := releases(bench.web); read.Agents == nil || read.Agents.Tokens != 0 {
		t.Fatalf("without token: %+v", read.Agents)
	}
	bearer, created := bench.connectedAgent(t, "agent")
	bench.issue(t, "staging seul", environmentReach(bench.staging), verb.StopService)
	if got := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", ciRequest(bench.web)); got.Code != http.StatusCreated {
		t.Fatalf("ci token: %d %s", got.Code, got.Body.String())
	}
	if read := releases(bench.web); read.Agents.Reference != "web ("+bench.web+")" {
		t.Errorf("reference = %q", read.Agents.Reference)
	}
	if read := releases(bench.web); read.Agents.Tokens != 1 || read.Agents.AtTheDoor {
		t.Errorf("web: %d agents, door %v; want 1, false", read.Agents.Tokens, read.Agents.AtTheDoor)
	}
	if read := releases(bench.stagingWeb); read.Agents.Tokens != 2 {
		t.Errorf("staging web: %d agents, want 2", read.Agents.Tokens)
	}
	if read := releases(bench.baseService(t)); read.Agents.Tokens != 0 || !read.Agents.AtTheDoor {
		t.Errorf("the base: %d agents, door %v; want 0, true", read.Agents.Tokens, read.Agents.AtTheDoor)
	}
	// Un jeton ne lit pas ce nombre : il ne voit pas les autres jetons.
	read := callBearer(bench.Server, "/api/directory/services/"+bench.web+"/releases", bearer)
	if read.Code == http.StatusOK && !strings.Contains(read.Body.String(), `"agents":null`) {
		t.Errorf("a token reads the agent cover: %s", read.Body.String())
	}
	// Révoqué, le jeton ne couvre plus rien.
	revoked := callAPI(bench.Server, http.MethodDelete, "/api/settings/api-tokens/"+created.Item.ID, nil)
	if revoked.Code != http.StatusNoContent && revoked.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", revoked.Code, revoked.Body.String())
	}
	if read := releases(bench.web); read.Agents.Tokens != 0 {
		t.Errorf("a revoked token still covers: %d", read.Agents.Tokens)
	}
}
