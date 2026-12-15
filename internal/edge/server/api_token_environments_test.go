package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// environmentBench : le projet « blog » (production, staging), le socle, et
// leurs services. web, wiki et docs sont de blog/production, stagingWeb de
// blog/staging, caddy du socle.
type environmentBench struct {
	*testServer
	projectID                       string
	production, staging, base       string
	web, wiki, docs, stagingWeb     string
	otherProjectID, otherProduction string
}

func newEnvironmentBench(t *testing.T) environmentBench {
	t.Helper()
	bench := environmentBench{testServer: newTestServer(t)}
	blog := bench.createProject(t, "blog")
	staging, err := bench.directory.CreateEnvironment(context.Background(), blog.ID, "staging")
	if err != nil {
		t.Fatal(err)
	}
	socle := bench.createProject(t, directory.BaseProjectName)
	other := bench.createProject(t, "autre")
	bench.projectID, bench.production, bench.staging, bench.base = blog.ID, blog.Environments[0].ID, staging.ID, socle.Environments[0].ID
	bench.otherProjectID, bench.otherProduction = other.ID, other.Environments[0].ID
	service := func(name, environmentID string) string {
		return bench.createService(t, directory.ServiceDefinition{
			MachineID: machine.LocalID, Name: name, Nature: directory.NatureApplication, Origin: directory.OriginContainer,
			Units:         []directory.UnitDefinition{{Name: name + "-" + environmentID, Image: "ghost", Version: "5.0", ContainerName: name + "-" + environmentID}},
			EnvironmentID: environmentID,
		}).ID
	}
	bench.web, bench.wiki, bench.docs = service("web", bench.production), service("wiki", bench.production), service("docs", bench.production)
	bench.stagingWeb = service("web", bench.staging)
	return bench
}

func (b environmentBench) issue(t *testing.T, name string, reach apitoken.Reach, verbs ...string) string {
	t.Helper()
	bearer, _, err := b.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: name, Scope: apitoken.ScopeWrite, Verbs: verbs, Reach: reach})
	if err != nil {
		t.Fatal(err)
	}
	return bearer
}

// call joue un verbe contre un objet : le {id} de sa route, ou le corps donné.
func (b environmentBench) call(t *testing.T, verbID, id, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	offered, ok := verb.Default.Lookup(verbID)
	if !ok {
		t.Fatalf("verb %s is not registered", verbID)
	}
	method, path, _ := strings.Cut(offered.Route, " ")
	return callBearerBody(b.Server, method, strings.ReplaceAll(path, "{id}", id), bearer, body)
}

func isOutOfScope(got *httptest.ResponseRecorder, t *testing.T) bool {
	t.Helper()
	return got.Code == http.StatusForbidden && errorCode(t, got) == codeAPITokenOutOfScope
}

// requireJudged : le verbe franchit la portée ou la ferme, rien d'autre.
func requireJudged(t *testing.T, label string, got *httptest.ResponseRecorder, inScope bool) {
	t.Helper()
	if isOutOfScope(got, t) == inScope {
		t.Errorf("%s : %d %s, in scope = %v attendu", label, got.Code, got.Body.String(), inScope)
	}
}

func environmentReach(ids ...string) apitoken.Reach {
	return apitoken.Reach{OnlyEnvironment: true, Environments: ids}
}

// R-A4-5 : un jeton borné à « production de blog » reçoit 403 sur un service de
// staging, journalisé avec l'objet visé (ARB-12) ; l'environnement et le projet
// se jugent par la liste des environnements, le projet par tous les siens ;
// un verbe sans objet reste refusé.
func TestR_A4_5_ATokenBoundToAnEnvironmentActsThereOnly(t *testing.T) {
	bench := newEnvironmentBench(t)
	stop := verb.StopService
	production := bench.issue(t, "production", environmentReach(bench.production), stop, verb.UpdateProject, verb.DeleteEnvironment, verb.CreateProject)
	both := bench.issue(t, "deux", environmentReach(bench.production, bench.staging), verb.UpdateProject, verb.DeleteEnvironment)
	before := bench.latestAuditID(t)

	requireJudged(t, "service of the environment", bench.call(t, stop, bench.web, "{}", production), true)
	requireJudged(t, "service of staging", bench.call(t, stop, bench.stagingWeb, "{}", production), false)
	requireJudged(t, "service of another project", bench.call(t, stop, bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "ailleurs", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: "ailleurs", Image: "ghost", Version: "5.0", ContainerName: "ailleurs"}},
		EnvironmentID: bench.otherProduction,
	}).ID, "{}", production), false)
	requireJudged(t, "unknown service", bench.call(t, stop, "svc_inconnu", "{}", production), false)

	requireJudged(t, "own environment", bench.call(t, verb.DeleteEnvironment, bench.production, "{}", production), true)
	requireJudged(t, "other environment of the project", bench.call(t, verb.DeleteEnvironment, bench.staging, "{}", production), false)
	// Un projet se juge par tous ses environnements : « production » seul ne
	// couvre pas blog.
	update := `{"name":"blog"}`
	requireJudged(t, "project partly covered", bench.call(t, verb.UpdateProject, bench.projectID, update, production), false)
	requireJudged(t, "project fully covered", bench.call(t, verb.UpdateProject, bench.projectID, update, both), true)
	requireJudged(t, "project outside", bench.call(t, verb.UpdateProject, bench.otherProjectID, `{"name":"autre"}`, both), false)
	// Aucune portée limitée par environnement ne contient un objet à venir.
	requireJudged(t, "verb without an object", bench.call(t, verb.CreateProject, "", `{"name":"neuf"}`, production), false)

	var denied []audit.Event
	for _, event := range bench.auditSince(t, before) {
		if event.Action == audit.APITokenDeny {
			denied = append(denied, event)
		}
	}
	if len(denied) == 0 {
		t.Fatal("no refusal reached the audit")
	}
	first := denied[0]
	if first.Details["verb"] != stop || first.Details["reason"] != "out_of_scope" || first.Details["object"] != bench.stagingWeb || first.Details["machine"] != "" {
		t.Errorf("the refusal does not name the object aimed at: %+v", first.Details)
	}
	if projects, err := bench.reader.ListProjects(context.Background()); err != nil || len(projects) != 3 {
		t.Errorf("a refused verb created or removed a project: %d, %v", len(projects), err)
	}
}

// R-A4-5 : resserré au service « wiki », un jeton reçoit 403 sur un autre
// service du même environnement ; jugé après les environnements, jamais à leur
// place ; aucun environnement entier ni projet, ni création.
func TestR_A4_5_AServiceListNarrowsWithinTheEnvironments(t *testing.T) {
	bench := newEnvironmentBench(t)
	verbs := []string{verb.StopService, verb.DeleteEnvironment, verb.UpdateProject, verb.DeclareService, verb.MoveService}
	narrowed := apitoken.Reach{OnlyEnvironment: true, Environments: []string{bench.production}, OnlyServices: true, Services: []string{bench.wiki}}
	jeton := bench.issue(t, "wiki", narrowed, verbs...)

	requireJudged(t, "the service", bench.call(t, verb.StopService, bench.wiki, "{}", jeton), true)
	requireJudged(t, "another service of the environment", bench.call(t, verb.StopService, bench.docs, "{}", jeton), false)
	requireJudged(t, "a service of another environment", bench.call(t, verb.StopService, bench.stagingWeb, "{}", jeton), false)
	requireJudged(t, "the whole environment", bench.call(t, verb.DeleteEnvironment, bench.production, "{}", jeton), false)
	requireJudged(t, "the project", bench.call(t, verb.UpdateProject, bench.projectID, `{"name":"blog"}`, jeton), false)
	requireJudged(t, "a new service", bench.call(t, verb.DeclareService, "", `{"environment_id":"`+bench.production+`"}`, jeton), false)
	// Le service que le jeton tient arrive dans un environnement de la liste,
	// jamais ailleurs, ni dans un projet nommé.
	move := func(body string) *httptest.ResponseRecorder {
		return bench.call(t, verb.MoveService, bench.wiki, body, jeton)
	}
	requireJudged(t, "move into the environment", move(`{"environment_id":"`+bench.production+`"}`), true)
	requireJudged(t, "move into another environment", move(`{"environment_id":"`+bench.staging+`"}`), false)
	requireJudged(t, "move into a named project", move(`{"project_name":"neuf"}`), false)

	// La liste des services seule ne remplace pas celle des environnements :
	// sans limite d'environnement, elle juge encore par le service.
	servicesOnly := bench.issue(t, "wiki-seul", apitoken.Reach{OnlyServices: true, Services: []string{bench.wiki}}, verb.StopService)
	requireJudged(t, "services only, the service", bench.call(t, verb.StopService, bench.wiki, "{}", servicesOnly), true)
	requireJudged(t, "services only, another service", bench.call(t, verb.StopService, bench.stagingWeb, "{}", servicesOnly), false)

	// Une liste vide ne laisse rien passer.
	nothing := bench.issue(t, "rien", apitoken.Reach{OnlyEnvironment: true, Environments: []string{}}, verb.StopService)
	requireJudged(t, "empty environments", bench.call(t, verb.StopService, bench.web, "{}", nothing), false)
	noService := bench.issue(t, "aucun-service", apitoken.Reach{OnlyServices: true, Services: []string{}}, verb.StopService)
	requireJudged(t, "empty services", bench.call(t, verb.StopService, bench.web, "{}", noService), false)
}

// Un service retiré sort de la liste sans l'élargir : le jeton resserré à
// « wiki » qui perd wiki n'agit plus sur rien.
func TestR_A4_5_ARemovedServiceLeavesTheListWithoutWideningIt(t *testing.T) {
	bench := newEnvironmentBench(t)
	narrowed := apitoken.Reach{OnlyEnvironment: true, Environments: []string{bench.production}, OnlyServices: true, Services: []string{bench.wiki}}
	bearer := bench.issue(t, "wiki", narrowed, verb.StopService)
	if err := bench.directory.DeleteService(context.Background(), bench.wiki); err != nil {
		t.Fatal(err)
	}
	tokens, err := bench.apiTokens.List(context.Background())
	if err != nil || len(tokens) != 1 {
		t.Fatalf("tokens %+v, %v", tokens, err)
	}
	if reach := tokens[0].Reach; !reach.OnlyServices || len(reach.Services) != 0 {
		t.Fatalf("the list widened: %+v", reach)
	}
	requireJudged(t, "another service", bench.call(t, verb.StopService, bench.docs, "{}", bearer), false)
}

// R-A4-5 : la portée se juge à la création : un environnement inconnu, un
// service inconnu, un service hors des environnements choisis, le socle ; un
// jeton en lecture n'en porte pas.
func TestR_A4_5_TheReachIsJudgedAtCreation(t *testing.T) {
	bench := newEnvironmentBench(t)
	attempts := 0
	create := func(scope apitoken.Scope, reach apitoken.Reach) error {
		attempts++
		_, _, err := bench.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "essai " + strconv.Itoa(attempts), Scope: scope, Reach: reach})
		return err
	}
	baseService := bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: "caddy", Image: "caddy", Version: "2", ContainerName: "caddy"}},
		EnvironmentID: bench.base,
	}).ID
	proxyOutside := bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginContainer,
		Units:         []directory.UnitDefinition{{Name: "edge", Image: "caddy", Version: "2", ContainerName: "edge"}},
		EnvironmentID: bench.production, Provides: []directory.Capability{directory.CapabilityProxy},
	}).ID
	for name, c := range map[string]struct {
		scope apitoken.Scope
		reach apitoken.Reach
		want  error
	}{
		"a proxy outside the base": {apitoken.ScopeWrite, apitoken.Reach{OnlyServices: true, Services: []string{proxyOutside}}, apitoken.ErrBaseOutOfReach},
		"a base service":           {apitoken.ScopeWrite, apitoken.Reach{OnlyServices: true, Services: []string{baseService}}, apitoken.ErrBaseOutOfReach},
		"unknown environment":      {apitoken.ScopeWrite, environmentReach("env_inconnu"), apitoken.ErrEnvironmentUnknown},
		"the base":                 {apitoken.ScopeWrite, environmentReach(bench.production, bench.base), apitoken.ErrBaseOutOfReach},
		"unknown service":          {apitoken.ScopeWrite, apitoken.Reach{OnlyServices: true, Services: []string{"svc_inconnu"}}, apitoken.ErrServiceUnknown},
		"service outside": {apitoken.ScopeWrite, apitoken.Reach{OnlyEnvironment: true, Environments: []string{bench.production},
			OnlyServices: true, Services: []string{bench.stagingWeb}}, apitoken.ErrServiceOutsideEnvironments},
		"a reach on a read token": {apitoken.ScopeRead, environmentReach(bench.production), apitoken.ErrReachNeedsWrite},
	} {
		if err := create(c.scope, c.reach); err == nil || !strings.Contains(err.Error(), c.want.Error()) {
			t.Errorf("%s : %v, %v attendu", name, err, c.want)
		}
	}
	if tokens, _ := bench.apiTokens.List(context.Background()); len(tokens) != 0 {
		t.Errorf("a refused request left %d token(s)", len(tokens))
	}
	// La liste à cocher n'offre ni le service du socle ni le proxy rangé ailleurs.
	var offered apiTokensResponse
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/settings/api-tokens", nil), &offered)
	for _, service := range offered.Services {
		if service.ID == proxyOutside || service.ID == baseService {
			t.Errorf("the reach offers %s, which holds the door", service.ID)
		}
	}
	if !slices.ContainsFunc(offered.Services, func(service reachServiceJSON) bool { return service.ID == bench.web }) {
		t.Errorf("the reach does not offer an ordinary service: %+v", offered.Services)
	}
	// Par l'API : la clé du refus est celle du catalogue.
	got := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", map[string]any{
		"client": "test", "name": "socle", "scope": "write", "verbs": []string{verb.StopService}, "environments": []string{bench.base},
	})
	if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "api_token.socle_out_of_reach" {
		t.Errorf("the base in a reach: %d %s", got.Code, got.Body.String())
	}
}

// R-A4-5 : l'échéance est obligatoire, de 7, 30 ou 90 jours ; « jamais » et 365
// jours sont refusés par la clé du catalogue.
func TestR_A4_5_TheLifetimeIsRequiredAndAtMostNinetyDays(t *testing.T) {
	server := newTestServer(t)
	for _, days := range []int{0, 365, 14, -1, 91} {
		got := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens", apiTokenRequest{Client: "test", Name: "refus", ExpiresInDays: &days})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "api_token.lifetime_invalid" {
			t.Errorf("%d jours : %d %s", days, got.Code, got.Body.String())
		}
	}
	var listed apiTokensResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/settings/api-tokens", nil), &listed)
	if len(listed.Tokens) != 0 || len(listed.Lifetimes.Days) != 3 || listed.Lifetimes.DefaultDays != 90 {
		t.Fatalf("refused lifetimes left tokens, or the offer is wrong: %+v", listed)
	}
	for _, days := range listed.Lifetimes.Days {
		var created apiTokenCreated
		got := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens", apiTokenRequest{Client: "test", Name: "ok-" + time.Duration(days).String(), ExpiresInDays: &days})
		decodeAPI(t, got, &created)
		if got.Code != http.StatusCreated || created.Item.ExpiresAt.IsZero() || created.Item.ExpiresAt.After(time.Now().Add(91*24*time.Hour)) {
			t.Errorf("%d jours : %d %+v", days, got.Code, created.Item)
		}
	}
}

// R-A4-6 : un verbe ajouté au registre n'est porté par aucun jeton existant :
// le jeton garde les verbes cochés, sa route neuve lui répond verb_forbidden
// et le verbe n'est pas dans sa liste.
func TestR_A4_6_ANewVerbIsCarriedByNoExistingToken(t *testing.T) {
	server := newTestServer(t)
	bearer, token, err := server.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "avant", Scope: apitoken.ScopeWrite, Verbs: []string{verb.StopService}})
	if err != nil {
		t.Fatal(err)
	}
	newcomer := verb.Verb{
		ID: "thing.poke", Route: "POST /api/things/{id}/poke", Params: []string{"id"}, Body: []string{},
		Target: verb.TargetMachine, Label: "l", Summary: "s", Reverse: "thing.poke", Level: 1, Token: true,
	}
	useRegistry(t, registryWith(t, verb.Default, newcomer))

	verified, err := server.apiTokens.Verify(context.Background(), bearer)
	if err != nil {
		t.Fatal(err)
	}
	if verified.CanDo(newcomer.ID) || len(verified.Verbs) != 1 || verified.Verbs[0] != verb.StopService || verified.ID != token.ID {
		t.Fatalf("the new verb reached an old token: %+v", verified.Verbs)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/things/x/poke", strings.NewReader("{}"))
	request.SetPathValue("id", "x")
	recorder := httptest.NewRecorder()
	if _, admitted := server.admitVerbRights(recorder, request, verified, newcomer); admitted {
		t.Fatal("the new verb was admitted for an old token")
	}
	if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != codeAPITokenVerbForbidden {
		t.Errorf("%d %s, 403 %s attendu", recorder.Code, recorder.Body.String(), codeAPITokenVerbForbidden)
	}
	var offered tokenVerbsResponse
	decodeAPI(t, callBearer(server.Server, "/api/token/verbs", bearer), &offered)
	for _, listed := range offered.Verbs {
		if listed.ID == newcomer.ID {
			t.Errorf("the new verb is listed for an old token")
		}
	}
}

// R-GESTE-2 : un jeton a une portée, une liste de verbes, une échéance de 90
// jours au plus ; la portée est faite d'environnements et de machines, et se
// resserre à des services ; elle se relit telle qu'elle a été écrite.
func TestR_GESTE_2_ATokenHasAReachVerbsAndAnExpiryOfNinetyDaysAtMost(t *testing.T) {
	bench := newEnvironmentBench(t)
	reach := apitoken.Reach{
		OnlyMachines: true, Machines: []string{machine.LocalID},
		OnlyEnvironment: true, Environments: []string{bench.production},
		OnlyServices: true, Services: []string{bench.wiki},
	}
	bearer, created, err := bench.apiTokens.Create(context.Background(), apitoken.Request{
		Client: "test", Name: "ci", Scope: apitoken.ScopeWrite, Verbs: []string{verb.StopService, verb.StartService}, Reach: reach,
	})
	if err != nil {
		t.Fatal(err)
	}
	if limit := created.CreatedAt.Add(90 * 24 * time.Hour); created.ExpiresAt.After(limit) || !created.ExpiresAt.After(created.CreatedAt) {
		t.Errorf("expiry %v, created %v", created.ExpiresAt, created.CreatedAt)
	}
	verified, err := bench.apiTokens.Verify(context.Background(), bearer)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Scope != apitoken.ScopeWrite || strings.Join(verified.Verbs, ",") != verb.StartService+","+verb.StopService {
		t.Errorf("scope or verbs: %+v", verified)
	}
	got := verified.Reach
	if !got.OnlyMachines || !got.OnlyEnvironment || !got.OnlyServices ||
		got.Machines[0] != machine.LocalID || got.Environments[0] != bench.production || got.Services[0] != bench.wiki {
		t.Errorf("reach changed on the way: %+v", got)
	}
	for _, days := range apitoken.Lifetimes() {
		if days > 90 || days < 1 {
			t.Errorf("a lifetime of %d days is offered", days)
		}
	}
}

// Le remplacement de la portée d'un jeton passe par les mêmes jugements, et
// remet à « tout » ce que la requête ne nomme pas.
func TestSetReach_JudgesEnvironmentsAndServicesLikeTheCreation(t *testing.T) {
	bench := newEnvironmentBench(t)
	_, token, err := bench.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "ci", Scope: apitoken.ScopeWrite, Verbs: []string{verb.StopService}})
	if err != nil {
		t.Fatal(err)
	}
	put := func(body any) *httptest.ResponseRecorder {
		return callAPI(bench.Server, http.MethodPut, "/api/settings/api-tokens/"+token.ID+"/reach", body)
	}
	if got := put(map[string]any{"environments": []string{bench.base}}); got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "api_token.socle_out_of_reach" {
		t.Errorf("the base: %d %s", got.Code, got.Body.String())
	}
	var narrowed apiTokenJSON
	got := put(map[string]any{"environments": []string{bench.production}, "services": []string{bench.wiki}})
	decodeAPI(t, got, &narrowed)
	if got.Code != http.StatusOK || len(narrowed.Environments) != 1 || len(narrowed.Services) != 1 || narrowed.Machines != nil {
		t.Fatalf("narrow: %d %s", got.Code, got.Body.String())
	}
	got = put(map[string]any{})
	decodeAPI(t, got, &narrowed)
	if got.Code != http.StatusOK || narrowed.Environments != nil || narrowed.Services != nil {
		t.Fatalf("a request that names nothing widens back to everything, on purpose: %d %s", got.Code, got.Body.String())
	}
}

// Le débit de lecture d'un jeton : dix par seconde, une rafale de vingt ; au-delà
// 429 avec Retry-After, par jeton, sans toucher l'opérateur ni un autre jeton.
func TestAPIToken_ReadsAreRatedPerToken(t *testing.T) {
	server := newTestServer(t)
	busy := server.issueAPIToken(t, "bavard")
	calm := server.issueAPIToken(t, "calme")
	for i := range DefaultAPIReadBurst {
		if got := callBearer(server.Server, "/api/counts", busy); got.Code != http.StatusOK {
			t.Fatalf("read %d: %d %s", i+1, got.Code, got.Body.String())
		}
	}
	got := callBearer(server.Server, "/api/counts", busy)
	if got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
		t.Fatalf("beyond the burst: %d %v", got.Code, got.Header())
	}
	if got := callBearer(server.Server, "/api/counts", calm); got.Code != http.StatusOK {
		t.Errorf("another token is slowed down: %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/counts", nil); got.Code != http.StatusOK {
		t.Errorf("the operator is slowed down: %d", got.Code)
	}
}

// Les bornes se règlent : un serveur à 2 lectures de rafale refuse la troisième.
func TestAPIToken_TheReadRateIsTunable(t *testing.T) {
	server := newTestServer(t, func(opts *Options) { opts.APIReadPerSecond, opts.APIReadBurst = 1, 2 })
	bearer := server.issueAPIToken(t, "lecteur")
	for range 2 {
		if got := callBearer(server.Server, "/api/counts", bearer); got.Code != http.StatusOK {
			t.Fatalf("within the burst: %d", got.Code)
		}
	}
	if got := callBearer(server.Server, "/api/counts", bearer); got.Code != http.StatusTooManyRequests {
		t.Fatalf("beyond the tuned burst: %d", got.Code)
	}
}

// La liste à cocher n'offre ni le socle ni ses services (R-A4-14), ni un
// service rangé nulle part.
func TestAPITokensList_OffersNoBaseEnvironmentAndNoUnplacedService(t *testing.T) {
	bench := newEnvironmentBench(t)
	bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Provides:      []directory.Capability{directory.CapabilityProxy},
		Units:         []directory.UnitDefinition{{Name: "caddy", Version: "2.8.4", SystemdUnit: "caddy.service"}},
		EnvironmentID: bench.base,
	})
	bench.createService(t, directory.ServiceDefinition{
		MachineID: machine.LocalID, Name: "libre", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "libre", Image: "ghost", Version: "5.0", ContainerName: "libre"}},
	})
	var listed apiTokensResponse
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/settings/api-tokens", nil), &listed)
	offered := map[string]bool{}
	for _, environment := range listed.Environments {
		offered[environment.ID] = true
		if environment.ID == bench.base {
			t.Errorf("the base environment is offered: %+v", environment)
		}
	}
	for _, id := range []string{bench.production, bench.staging, bench.otherProduction} {
		if !offered[id] {
			t.Errorf("environment %s is not offered", id)
		}
	}
	names := []string{}
	for _, service := range listed.Services {
		names = append(names, service.Name)
	}
	if len(listed.Services) != 4 || strings.Contains(strings.Join(names, " "), "caddy") || strings.Contains(strings.Join(names, " "), "libre") {
		t.Errorf("services offered: %v", names)
	}
}
