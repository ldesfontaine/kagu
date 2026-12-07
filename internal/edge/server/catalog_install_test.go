package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/servertest"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// PREP T07-01 : « Installer le proxy sur cette machine » (D5, `catalog.install`
// borné au modèle du proxy). La route, le corps, les clés de refus et le champ
// de la fiche sont proposés (PREP-T07-01.md §6, P4, P6, P7) ; tout est ici en
// constantes. Rien de ceci n'existe : les tests rougissent (404 sur la route).
const (
	installPath = "/api/catalog/install"

	refusalPortsTaken    = "catalog.proxy_ports_taken"
	refusalPortsUnknown  = "catalog.proxy_ports_unknown"
	refusalProxyPresent  = "catalog.proxy_present"
	refusalModelUnknown  = "catalog.model_unknown"
	refusalNotTheBase    = "catalog.environment_not_base"
	actionCatalogInstall = audit.ServiceInstall
)

// installBench : une machine dont l'agent est connecté (il dit ses ports), le
// projet « socle » et le projet « blog ».
type installBench struct {
	*testServer
	machineID string
	session   string
	socleEnv  string
	blogEnv   string
}

func newInstallBench(t *testing.T) *installBench {
	t.Helper()
	server := newTestServer(t)
	enrolled, private := server.enroll(t, "vps-paris-1", remoteID)
	resp, session, _, cancel := servertest.OpenStream(t, server.Server, enrolled.ID, private)
	t.Cleanup(func() {
		cancel()
		resp.Body.Close()
	})
	bench := &installBench{testServer: server, machineID: remoteID, session: session}
	environmentOf := func(name string) string {
		project, err := server.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return project.Environments[0].ID
	}
	bench.socleEnv = environmentOf(directory.BaseProjectName)
	bench.blogEnv = environmentOf("blog")
	return bench
}

// listening : ce que l'agent dit des ports TCP à l'écoute. Aucune ligne :
// rien n'écoute (la clé est écrite et vide).
func (b *installBench) listening(t *testing.T, lines ...map[string]any) {
	t.Helper()
	if lines == nil {
		lines = []map[string]any{}
	}
	b.sendHostConnections(t, map[string]any{"available": true, "connections": []any{}, "listening": lines})
}

// sendHostConnections envoie un rapport tel quel : un agent d'avant (sans la
// clé), une table illisible.
func (b *installBench) sendHostConnections(t *testing.T, report map[string]any) {
	t.Helper()
	if got := b.postSignal(t, b.session, map[string]any{"host_connections": report}); got.Code != http.StatusNoContent {
		t.Fatalf("signal: %d %s", got.Code, got.Body.String())
	}
}

func port(number int, reach string) map[string]any {
	return map[string]any{"port": number, "reach": reach}
}

func (b *installBench) installBody(model string) map[string]any {
	return map[string]any{"model": model, "machine_id": b.machineID, "environment_id": b.socleEnv}
}

func (b *installBench) install(body map[string]any) *httptest.ResponseRecorder {
	return callAPI(b.Server, http.MethodPost, installPath, body)
}

func (b *installBench) serviceCount(t *testing.T) int {
	t.Helper()
	found, err := b.reader.ListDeclaredServices(context.Background(), directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

func (b *installBench) requireRefused(t *testing.T, label string, got *httptest.ResponseRecorder, status int, key string) {
	t.Helper()
	if got.Code != status || errorCode(t, got) != key {
		t.Errorf("%s: %d %s, want %d %s", label, got.Code, got.Body.String(), status, key)
	}
}

// R-D5-13 (ferme avec les deux suivants) : sur des ports libres (la clé est
// écrite, ni 80 ni 443 n'y sont), le geste déclare le modèle du proxy dans
// « socle » sur la machine : `proxy`, infra, qui fournit proxy et tls, une
// unité Traefik. Il ne déploie rien. L'audit le nomme.
func TestR_D5_13_FreePortsOfferAndInstallTheProxyInSocle(t *testing.T) {
	for label, lines := range map[string][]map[string]any{
		"nothing listens":      nil,
		"other ports listen":   {port(22, "any"), port(8080, "loopback"), port(8081, "address")},
		"an udp-only neighbor": {port(5353, "any")},
	} {
		b := newInstallBench(t)
		b.listening(t, lines...)
		before := b.latestAuditID(t)

		got := b.install(b.installBody("proxy"))
		if got.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s, want 201", label, got.Code, got.Body.String())
		}
		var created declaredServiceJSON
		decodeAPI(t, got, &created)
		if created.Name != "proxy" || created.Nature != "infra" || created.MachineID != b.machineID || created.EnvironmentID != b.socleEnv ||
			!slices.Equal(created.Provides, []string{"proxy", "tls"}) || created.CategoryShown != "web" {
			t.Fatalf("%s: declared %+v", label, created)
		}
		if len(created.Units) != 1 || !strings.HasSuffix(created.Units[0].Image, "traefik") {
			t.Fatalf("%s: units %+v, want the unit of Traefik", label, created.Units)
		}
		if _, err := b.reader.GetDeclaredService(context.Background(), created.ID); err != nil {
			t.Fatalf("%s: the service is not in the directory: %v", label, err)
		}
		if !slices.ContainsFunc(b.auditSince(t, before), func(event audit.Event) bool { return event.Action == actionCatalogInstall }) {
			t.Errorf("%s: no %s event in the audit", label, actionCatalogInstall)
		}
	}
}

// R-D5-13, R-ADR-6 : 80 ou 443 pris, rien n'est installé. Tout ce qui écoute
// compte, quelle que soit la portée : un `127.0.0.1:80` fait échouer la
// publication de `0.0.0.0:80`. Le refus est motivé, le serveur ne se fie pas à
// l'écran, et rien ne s'écrit (ni service, ni événement d'installation).
func TestR_D5_13_TakenPortsRefuseTheInstallAndWriteNothing(t *testing.T) {
	cases := map[string][]map[string]any{
		"80 on any address":      {port(80, "any")},
		"443 on any address":     {port(443, "any")},
		"80 on loopback only":    {port(80, "loopback")},
		"443 on one address":     {port(443, "address")},
		"both":                   {port(80, "any"), port(443, "any")},
		"80 among other ports":   {port(22, "any"), port(80, "address"), port(8080, "loopback")},
		"the same port twice":    {port(80, "loopback"), port(80, "any")},
		"443 beside a free 8443": {port(8443, "any"), port(443, "loopback")},
	}
	for label, lines := range cases {
		b := newInstallBench(t)
		b.listening(t, lines...)
		count, before := b.serviceCount(t), b.latestAuditID(t)

		b.requireRefused(t, label, b.install(b.installBody("proxy")), http.StatusConflict, refusalPortsTaken)

		if b.serviceCount(t) != count {
			t.Errorf("%s: a refused install wrote a service", label)
		}
		for _, event := range b.auditSince(t, before) {
			if event.Action == actionCatalogInstall {
				t.Errorf("%s: a refused install is audited as done: %+v", label, event)
			}
		}
	}
}

// R-D5-13 (le doute ferme) : « libre » s'établit, il ne se suppose pas. Une
// machine qui n'a rien dit, un agent d'avant sans la clé, une table illisible :
// l'installation est refusée, avec sa propre clé (« on ne sait pas » n'est pas
// « pris »).
func TestR_D5_13_UnknownPortsRefuseTheInstall(t *testing.T) {
	silent := newInstallBench(t)
	older := newInstallBench(t)
	older.sendHostConnections(t, map[string]any{"available": true, "connections": []any{}})
	unreadable := newInstallBench(t)
	unreadable.sendHostConnections(t, map[string]any{"available": false, "reason": "unreadable", "connections": []any{}})

	for label, b := range map[string]*installBench{"no report at all": silent, "an agent without the key": older, "an unreadable table": unreadable} {
		count := b.serviceCount(t)
		b.requireRefused(t, label, b.install(b.installBody("proxy")), http.StatusConflict, refusalPortsUnknown)
		if b.serviceCount(t) != count {
			t.Errorf("%s: a refused install wrote a service", label)
		}
	}
}

// R-D5-13 : un rapport plus récent remplace le précédent. Les ports se
// libèrent : le geste passe ; ils se reprennent : il est refusé de nouveau.
func TestR_D5_13_TheLatestReportDecides(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t, port(80, "any"))
	b.requireRefused(t, "taken", b.install(b.installBody("proxy")), http.StatusConflict, refusalPortsTaken)
	b.listening(t)
	if got := b.install(b.installBody("proxy")); got.Code != http.StatusCreated {
		t.Fatalf("freed: %d %s", got.Code, got.Body.String())
	}
}

// proxyInstallOf lit le champ de la fiche de la machine : ce que l'écran
// affiche, calculé par le serveur (« une règle, un côté »).
func proxyInstallOf(t *testing.T, b *installBench) (offered bool, reason string) {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, "/api/machines/"+b.machineID, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("machine sheet: %d %s", got.Code, got.Body.String())
	}
	var sheet struct {
		ProxyInstall *struct {
			Offered bool   `json:"offered"`
			Reason  string `json:"reason"`
		} `json:"proxy_install"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &sheet); err != nil {
		t.Fatal(err)
	}
	if sheet.ProxyInstall == nil {
		t.Fatalf("the sheet has no proxy_install: %s", got.Body.String())
	}
	return sheet.ProxyInstall.Offered, sheet.ProxyInstall.Reason
}

// R-D5-13 : « Installer le proxy » est offert à la fiche seulement si le
// serveur accepterait le geste. Le champ dit pourquoi pas : `ports_taken` (la
// machine est notée « proxy déjà en place »), `ports_unknown`, `present`.
func TestR_D5_13_TheSheetOffersTheInstallOnlyWhenTheServerWouldAcceptIt(t *testing.T) {
	b := newInstallBench(t)
	if offered, reason := proxyInstallOf(t, b); offered || reason != "ports_unknown" {
		t.Errorf("before any report: offered %v, reason %q, want not offered, ports_unknown", offered, reason)
	}
	b.listening(t, port(443, "any"))
	if offered, reason := proxyInstallOf(t, b); offered || reason != "ports_taken" {
		t.Errorf("443 taken: offered %v, reason %q, want not offered, ports_taken", offered, reason)
	}
	b.listening(t, port(22, "any"))
	if offered, reason := proxyInstallOf(t, b); !offered || reason != "" {
		t.Errorf("free: offered %v, reason %q, want offered", offered, reason)
	}
	if got := b.install(b.installBody("proxy")); got.Code != http.StatusCreated {
		t.Fatalf("install: %d %s", got.Code, got.Body.String())
	}
	if offered, reason := proxyInstallOf(t, b); offered || reason != "present" {
		t.Errorf("proxy declared: offered %v, reason %q, want not offered, present", offered, reason)
	}
}

// R-D5-1 : au plus un proxy par machine, déclaré ou installé. Le second
// refus passe avant les ports : un proxy déclaré mais pas encore déployé ne
// tient encore rien, et des ports libres ne l'autorisent pas.
func TestR_D5_1_AMachineHasAtMostOneProxy(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	if got := b.install(b.installBody("proxy")); got.Code != http.StatusCreated {
		t.Fatalf("first install: %d %s", got.Code, got.Body.String())
	}
	count := b.serviceCount(t)
	b.requireRefused(t, "second install", b.install(b.installBody("proxy")), http.StatusConflict, refusalProxyPresent)
	if b.serviceCount(t) != count {
		t.Fatal("a second proxy was declared")
	}

	// Un service qui fournit le proxy, où qu'il soit rangé, est un proxy.
	other := newInstallBench(t)
	other.listening(t)
	_, err := other.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: other.machineID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "caddy",
		EnvironmentID: other.blogEnv, Provides: []directory.Capability{directory.CapabilityProxy},
		Units: []directory.UnitDefinition{{Name: "caddy", Image: "caddy", Version: "2.8"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	other.requireRefused(t, "a proxy declared by hand", other.install(other.installBody("proxy")), http.StatusConflict, refusalProxyPresent)
}

// meetingListening fait attendre à chaque lecture des ports que l'autre geste
// la fasse aussi, une demi-seconde au plus : sans verrou, les deux jugent la
// machine sans proxy avant que l'un n'écrive ; avec, le second attend le
// premier et l'attente tombe d'elle-même.
type meetingListening struct {
	ListeningService
	arrivals atomic.Int32
	both     chan struct{}
}

func (m *meetingListening) Listening(machineID string) ([]hostconn.Listener, bool) {
	if m.arrivals.Add(1) == 2 {
		close(m.both)
	}
	select {
	case <-m.both:
	case <-time.After(500 * time.Millisecond):
	}
	return m.ListeningService.Listening(machineID)
}

// R-D5-1 (ARB-91) : deux installations simultanées sur une machine, vers deux
// environnements de « socle », n'écrivent qu'un proxy ; l'autre est refusée.
// Le jugement et l'écriture tiennent ensemble sous le verrou de l'annuaire.
func TestR_D5_1_TwoConcurrentInstallsDeclareOneProxy(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	sideEnv := b.socleEnvironment(t, "secours")
	b.Server.listening = &meetingListening{ListeningService: b.Server.listening, both: make(chan struct{})}
	count := b.serviceCount(t)

	answers := make([]*httptest.ResponseRecorder, 2)
	var group sync.WaitGroup
	for index, environmentID := range []string{b.socleEnv, sideEnv} {
		group.Add(1)
		go func() {
			defer group.Done()
			body := b.installBody("proxy")
			body["environment_id"] = environmentID
			answers[index] = b.install(body)
		}()
	}
	group.Wait()

	codes := []int{answers[0].Code, answers[1].Code}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{http.StatusCreated, http.StatusConflict}) {
		t.Fatalf("answers: %d %s / %d %s, want one 201 and one 409", answers[0].Code, answers[0].Body.String(), answers[1].Code, answers[1].Body.String())
	}
	for _, answer := range answers {
		if answer.Code == http.StatusConflict && errorCode(t, answer) != refusalProxyPresent {
			t.Errorf("refusal: %s, want %s", answer.Body.String(), refusalProxyPresent)
		}
	}
	if got := b.serviceCount(t); got != count+1 {
		t.Errorf("services: %d, want %d (one proxy)", got, count+1)
	}
}

// socleEnvironment ajoute un environnement à « socle », par la déclaration
// d'un service ordinaire qui le crée : l'annuaire n'en crée pas autrement.
func (b *installBench) socleEnvironment(t *testing.T, name string) string {
	t.Helper()
	projects, err := b.reader.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var socleID string
	for _, project := range projects {
		if project.IsTheBase() {
			socleID = project.ID
		}
	}
	created, err := b.directory.CreateServiceInNewEnvironment(context.Background(), directory.ServiceDefinition{
		MachineID: b.machineID, Name: "whoami", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "whoami",
		Units: []directory.UnitDefinition{{Name: "whoami", Image: "traefik/whoami", Version: "1.10"}},
	}, directory.NewEnvironment{ProjectID: socleID, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return created.EnvironmentID
}

// R-D5-1 : une machine a son proxy ; celui d'une autre machine ne compte pas.
func TestR_D5_1_TheProxyOfAnotherMachineDoesNotCount(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	const otherID = "99999999-2222-4333-8444-555555555555"
	other, otherKey := b.enroll(t, "vps-lyon-2", otherID)
	resp, otherSession, _, cancel := servertest.OpenStream(t, b.Server, other.ID, otherKey)
	defer resp.Body.Close()
	defer cancel()
	if got := b.postSignal(t, otherSession, map[string]any{"host_connections": map[string]any{"available": true, "connections": []any{}, "listening": []any{}}}); got.Code != http.StatusNoContent {
		t.Fatalf("signal: %d %s", got.Code, got.Body.String())
	}
	for _, machineID := range []string{b.machineID, otherID} {
		body := b.installBody("proxy")
		body["machine_id"] = machineID
		if got := b.install(body); got.Code != http.StatusCreated {
			t.Fatalf("install on %s: %d %s", machineID, got.Code, got.Body.String())
		}
	}
}

// R-D5-1, R-GESTE-6 : le geste cible un environnement de « socle », et lui
// seul ; une machine inconnue ou un environnement inconnu n'écrit rien.
func TestR_D5_1_TheProxyIsInstalledInAnEnvironmentOfSocleOnly(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	count := b.serviceCount(t)
	for label, change := range map[string]func(map[string]any){
		"another project":     func(body map[string]any) { body["environment_id"] = b.blogEnv },
		"no environment":      func(body map[string]any) { body["environment_id"] = "" },
		"a missing field":     func(body map[string]any) { delete(body, "environment_id") },
		"an unknown environ.": func(body map[string]any) { body["environment_id"] = "env_inconnu" },
	} {
		body := b.installBody("proxy")
		change(body)
		got := b.install(body)
		if got.Code < 400 || got.Code >= 500 {
			t.Errorf("%s: %d %s, want a refusal", label, got.Code, got.Body.String())
		}
		if label == "another project" && errorCode(t, got) != refusalNotTheBase {
			t.Errorf("%s: %s, want %s", label, errorCode(t, got), refusalNotTheBase)
		}
	}
	body := b.installBody("proxy")
	body["machine_id"] = "99999999-0000-4000-8000-000000000000"
	if got := b.install(body); got.Code != http.StatusNotFound {
		t.Errorf("an unknown machine: %d %s, want 404", got.Code, got.Body.String())
	}
	if b.serviceCount(t) != count {
		t.Fatal("a refused install wrote a service")
	}
}

// R-D5-14 : le geste est borné au modèle du proxy ; D6 l'ouvre aux autres.
// Un autre nom, un nom mal écrit, un chemin, un champ de plus : refusés, sans
// rien écrire.
func TestR_D5_14_OnlyTheProxyModelIsInstalled(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	count := b.serviceCount(t)
	for _, model := range []string{"nextcloud", "", "Proxy", " proxy", "proxy ", "../proxy", "proxy/../proxy", "proxy\x00", strings.Repeat("a", 4096)} {
		b.requireRefused(t, fmt.Sprintf("model %.12q", model), b.install(b.installBody(model)), http.StatusUnprocessableEntity, refusalModelUnknown)
	}
	body := b.installBody("proxy")
	body["image"] = "ghcr.io/evil/proxy:latest"
	if got := b.install(body); got.Code != http.StatusBadRequest {
		t.Errorf("an extra field (an image of the caller): %d %s, want 400", got.Code, got.Body.String())
	}
	if b.serviceCount(t) != count {
		t.Fatal("a refused install wrote a service")
	}
}

// R-GESTE-6 : aucun jeton n'appelle catalog.install. Un jeton ne peut pas le
// porter (la création refuse un verbe fermé), et un jeton qui porte tous les
// verbes ouverts, limité ou non, reçoit 403 `route_forbidden` sur la route,
// comme pour un geste de niveau 3 ou 4 : la route d'un verbe fermé n'est pas
// une route de jeton, le refus vient avant toute vérification du jeton. Ports
// libres, pour que le refus soit celui du jeton et non des ports. Rien ne
// s'écrit.
func TestR_GESTE_6_ACatalogInstallIsRefusedToEveryToken(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t)
	ctx := context.Background()

	// Sans le verbe au registre, la route n'existe pas et tout refus est vide.
	if installer, registered := verb.Default.Lookup("catalog.install"); !registered || installer.Token {
		t.Fatalf("catalog.install: registered %v, open to tokens %v: want registered and closed", registered, installer.Token)
	}
	if _, _, err := b.apiTokens.Create(ctx, apitoken.Request{Name: "installeur", Scope: apitoken.ScopeWrite, Verbs: []string{"catalog.install"}}); err == nil {
		t.Fatal("a token was created with catalog.install")
	}
	everyVerb := allVerbIDs()
	if slices.Contains(everyVerb, "catalog.install") {
		t.Fatal("catalog.install is among the verbs a token can hold")
	}
	unlimited, _, err := b.apiTokens.Create(ctx, apitoken.Request{Name: "tout", Scope: apitoken.ScopeWrite, Verbs: everyVerb})
	if err != nil {
		t.Fatal(err)
	}
	limited, _, err := b.apiTokens.Create(ctx, apitoken.Request{
		Name: "limité", Scope: apitoken.ScopeWrite, Verbs: everyVerb, Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reader, _, err := b.apiTokens.Create(ctx, apitoken.Request{Name: "lecture", Scope: apitoken.ScopeRead})
	if err != nil {
		t.Fatal(err)
	}
	count, before := b.serviceCount(t), b.latestAuditID(t)
	body, _ := json.Marshal(b.installBody("proxy"))

	for label, bearer := range map[string]string{"every verb": unlimited, "every verb, limited": limited} {
		got := callBearerBody(b.Server, http.MethodPost, installPath, bearer, string(body))
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenRouteForbidden {
			t.Errorf("%s: %d %s, want 403 %s", label, got.Code, got.Body.String(), codeAPITokenRouteForbidden)
		}
	}
	if got := callBearerBody(b.Server, http.MethodPost, installPath, reader, string(body)); got.Code != http.StatusForbidden {
		t.Errorf("a read token: %d %s, want 403", got.Code, got.Body.String())
	}
	if got := callBearerBody(b.Server, http.MethodPost, installPath, "kagu_pas_un_jeton", string(body)); got.Code != http.StatusForbidden {
		t.Errorf("an unknown token: %d, want the same 403", got.Code)
	}
	if b.serviceCount(t) != count {
		t.Fatal("a token installed a proxy")
	}
	for _, event := range b.auditSince(t, before) {
		if event.Action == actionCatalogInstall {
			t.Fatalf("a token's install reached the audit as done: %+v", event)
		}
	}
}

// R-GESTE-6 : le client d'un jeton ne voit pas le verbe, et le registre ne le
// propose pas (la liste des verbes ouverts, lue par tokenVerbsResponse).
func TestR_GESTE_6_TheTokenVerbListNeverOffersTheInstall(t *testing.T) {
	b := newInstallBench(t)
	bearer, _ := b.issueWriteToken(t, "tout", allVerbIDs()...)
	var response tokenVerbsResponse
	decodeAPI(t, callBearerWith(b.Server, http.MethodGet, "/api/token/verbs", bearer, ""), &response)
	for _, offered := range response.Verbs {
		if offered.Path == installPath || offered.ID == "catalog.install" {
			t.Errorf("the token is offered %+v", offered)
		}
	}
	if _, registered := verb.Default.Lookup("catalog.install"); !registered {
		t.Fatal("catalog.install is not registered: the list above proves nothing")
	}
}

// R-ADR-6 : un proxy déjà en place n'est pas remplacé. Les ports sont pris
// par un proxy que Kagu ne connaît pas (nginx, Caddy, un Traefik à la main) :
// aucun service n'est déclaré, aucun ordre ne part à l'agent, les services de
// la machine sont intacts, et la fiche de la machine le dit.
func TestR_ADR_6_AProxyAlreadyInPlaceIsNeverReplaced(t *testing.T) {
	b := newInstallBench(t)
	b.listening(t, port(80, "any"), port(443, "any"))
	blog, err := b.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: b.machineID, Name: "blog", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "blog",
		EnvironmentID: b.blogEnv, Units: []directory.UnitDefinition{{Name: "app", Image: "ghost", Version: "5.80", Ports: []string{"2368"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	count, before := b.serviceCount(t), b.latestAuditID(t)

	b.requireRefused(t, "ports taken by another proxy", b.install(b.installBody("proxy")), http.StatusConflict, refusalPortsTaken)

	if b.serviceCount(t) != count {
		t.Error("a service was declared")
	}
	if kept, err := b.reader.GetDeclaredService(context.Background(), blog.ID); err != nil || kept.Name != "blog" {
		t.Errorf("the service of the machine changed: %+v %v", kept, err)
	}
	for _, event := range b.auditSince(t, before) {
		if event.Action == actionCatalogInstall || strings.HasPrefix(string(event.Action), "docker.") {
			t.Errorf("a refused install left %+v", event)
		}
	}
	if offered, reason := proxyInstallOf(t, b); offered || reason != "ports_taken" {
		t.Errorf("sheet: offered %v, reason %q, want not offered, ports_taken (« proxy déjà en place »)", offered, reason)
	}
}
