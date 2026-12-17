package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T11-11 (D8, PR 3) : service.deploy et son corps units, par jeton.

const (
	unitsRights = "observe,docker.deploy,docker.update"
	unitsDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	unitsNewTag = "16.5"
)

// deployUnitsBody : le corps d'un jeton qui change l'unité db.
func deployUnitsBody(version, digest string) string {
	return `{"units":{"db":{"version":"` + version + `","digest":"` + digest + `"}}}`
}

func deployPath(serviceID string) string {
	return "/api/directory/services/" + serviceID + "/actions/deploy"
}

// finishOrder : l'agent dit l'ordre réussi.
func finishOrder(t *testing.T, server *testServer, session *machine.Session, runID string) {
	t.Helper()
	finishOrderAs(t, server, session, runID, agentwire.ActionSucceeded)
}

// finishOrderAs : l'agent dit l'ordre fini dans cet état.
func finishOrderAs(t *testing.T, server *testServer, session *machine.Session, runID string, state agentwire.ActionState) {
	t.Helper()
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: runID, State: state}}}
	if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("order result: %d %s", got.Code, got.Body.String())
	}
}

func runKindOf(t *testing.T, server *testServer, runID string) string {
	t.Helper()
	run, err := server.db.GetActionRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return string(run.Kind)
}

func deployReplyOf(t *testing.T, recorder *httptest.ResponseRecorder) deployReplyJSON {
	t.Helper()
	var reply deployReplyJSON
	decodeAPI(t, recorder, &reply)
	return reply
}

// unitsUnchanged : ce que l'annuaire et la liste des ordres disent avant un
// refus, relus après : rien n'a changé, rien n'est parti.
type unitsUnchanged struct {
	t         *testing.T
	server    *testServer
	serviceID string
	directory string
	orders    string
}

func snapshotOf(t *testing.T, server *testServer, serviceID string) unitsUnchanged {
	t.Helper()
	return unitsUnchanged{
		t: t, server: server, serviceID: serviceID,
		directory: callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil).Body.String(),
		orders:    callAPI(server.Server, http.MethodGet, "/api/actions", nil).Body.String(),
	}
}

func (before unitsUnchanged) requireSame(label string) {
	before.t.Helper()
	if now := callAPI(before.server.Server, http.MethodGet, "/api/directory/services/"+before.serviceID, nil).Body.String(); now != before.directory {
		before.t.Errorf("%s: the directory changed:\n%s\n%s", label, before.directory, now)
	}
	if now := callAPI(before.server.Server, http.MethodGet, "/api/actions", nil).Body.String(); now != before.orders {
		before.t.Errorf("%s: an order left: %s", label, now)
	}
}

// unitsBench : un service déployé et actif, un jeton qui porte service.deploy.
type unitsBench struct {
	*testServer
	serviceID, dbUnitID string
	session             *machine.Session
}

func newUnitsBench(t *testing.T) unitsBench {
	t.Helper()
	server := newTestServer(t)
	serviceID, dbUnitID, session := upgradeSetup(t, server, unitsRights)
	return unitsBench{testServer: server, serviceID: serviceID, dbUnitID: dbUnitID, session: session}
}

// R-D8-1 : sans corps, service.deploy déploie la déclaration ; un service
// jamais déployé part en docker.deploy, le suivant en docker.update. La
// réponse est 202 avec le run, le rang de la version, pending et l'inverse.
func TestR_D8_1_WithoutBodyTheDeclarationIsDeployed(t *testing.T) {
	server := newTestServer(t)
	serviceID, session := deploySetupSession(t, server, unitsRights)
	bearer, _ := server.issueWriteToken(t, "ci-nextcloud", verb.DeployService)

	first := callBearerBody(server.Server, http.MethodPost, deployPath(serviceID), bearer, "")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first deploy: %d %s, want 202", first.Code, first.Body.String())
	}
	reply := deployReplyOf(t, first)
	if reply.RunID == nil || reply.Release == nil || *reply.Release != 1 || reply.State != "pending" || reply.ReverseWith != verb.RevertService {
		t.Errorf("first reply: %+v", reply)
	}
	if kind := runKindOf(t, server, *reply.RunID); kind != string(agentwire.KindDockerDeploy) {
		t.Errorf("a service never deployed sent %s, want docker.deploy", kind)
	}
	finishOrder(t, server, session, *reply.RunID)

	next := callBearerBody(server.Server, http.MethodPost, deployPath(serviceID), bearer, "")
	if next.Code != http.StatusAccepted {
		t.Fatalf("second deploy: %d %s, want 202", next.Code, next.Body.String())
	}
	if kind := runKindOf(t, server, *deployReplyOf(t, next).RunID); kind != string(agentwire.KindDockerUpdate) {
		t.Errorf("a deployed service sent %s, want docker.update", kind)
	}
}

// R-D8-1 : avec units, la version et l'empreinte de l'unité changent d'abord ;
// la version écrite a pour auteur le jeton (ARB-221), rejouer rend le même
// run (200), un autre appel pendant qu'il tourne reçoit 409.
func TestR_D8_1_UnitsChangeTheVersionAndTheTokenIsTheAuthor(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)

	first := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, deployUnitsBody(unitsNewTag, unitsDigest))
	if first.Code != http.StatusAccepted {
		t.Fatalf("units: %d %s, want 202", first.Code, first.Body.String())
	}
	reply := deployReplyOf(t, first)
	if reply.Release == nil || reply.State != "pending" || reply.ReverseWith != verb.RevertService {
		t.Errorf("reply: %+v", reply)
	}
	if got := bench.versionOf(t, bench.dbUnitID); got != unitsNewTag {
		t.Errorf("unit db is at %q, want %s", got, unitsNewTag)
	}
	var releases releasesJSON
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/directory/services/"+bench.serviceID+"/releases", nil), &releases)
	if latest := releases.Releases[0]; latest.ActorKind != "api" || latest.ActorName != "ci-nextcloud" {
		t.Errorf("the release is by %s %q, want api ci-nextcloud", latest.ActorKind, latest.ActorName)
	}

	again := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, deployUnitsBody(unitsNewTag, unitsDigest))
	if again.Code != http.StatusOK || *deployReplyOf(t, again).RunID != *reply.RunID {
		t.Errorf("replay: %d %s, want 200 and the same run %s", again.Code, again.Body.String(), *reply.RunID)
	}
	other := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, deployUnitsBody("16.6", unitsDigest))
	if other.Code != http.StatusConflict || errorCode(t, other) != "deploy.service_busy" {
		t.Errorf("another call while it runs: %d %s, want 409 deploy.service_busy", other.Code, other.Body.String())
	}
}

// R-D8-2 : le corps d'un jeton ne porte que des versions et des empreintes
// d'unités déclarées ; une valeur est 403, une unité inconnue 422, et ni
// l'annuaire ni les ordres ne bougent.
func TestR_D8_2_TheBodyCarriesVersionsAndDigestsOfDeclaredUnits(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)
	cases := []struct {
		name, body, code string
		status           int
	}{
		{"an env", `{"env":{"SMTP_PASSWORD":"x"}}`, "deploy.variables_from_token", http.StatusForbidden},
		{"variables", `{"variables":{"SMTP_PASSWORD":"x"}}`, "deploy.variables_from_token", http.StatusForbidden},
		{"an unknown unit", `{"units":{"cache":{"version":"7.2","digest":"` + unitsDigest + `"}}}`, "deploy.unit_unknown", http.StatusUnprocessableEntity},
		{"no unit in units", `{"units":{}}`, "directory.version_invalid", http.StatusUnprocessableEntity},
		{"a unit without version", `{"units":{"db":{"digest":"` + unitsDigest + `"}}}`, "directory.version_invalid", http.StatusUnprocessableEntity},
		{"latest", deployUnitsBody("latest", unitsDigest), "directory.version_latest", http.StatusUnprocessableEntity},
		{"a version that is not a tag", deployUnitsBody("16 5", unitsDigest), "directory.version_invalid", http.StatusUnprocessableEntity},
		{"a digest that is not a digest", deployUnitsBody(unitsNewTag, "sha256:zz"), "directory.digest_invalid", http.StatusUnprocessableEntity},
		{"a unit that is not text", `{"units":{"db":"16.5"}}`, "deploy.body_versions_only", http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		before := snapshotOf(t, bench.testServer, bench.serviceID)
		got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, c.body)
		if got.Code != c.status || errorCode(t, got) != c.code {
			t.Errorf("%s: %d %s, want %d %s", c.name, got.Code, got.Body.String(), c.status, c.code)
		}
		if strings.Contains(got.Body.String(), "SMTP_PASSWORD") {
			t.Errorf("%s: the refusal repeats the value: %s", c.name, got.Body.String())
		}
		before.requireSame(c.name)
	}
}

// R-D8-3 : un jeton donne l'empreinte de chaque unité ; sans elle, 422
// deploy.digest_required. Le bouton de l'interface passe sans corps.
func TestR_D8_3_ATokenMustGiveTheDigest(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)
	for name, body := range map[string]string{
		"no digest":           `{"units":{"db":{"version":"16.5"}}}`,
		"an empty digest":     deployUnitsBody(unitsNewTag, ""),
		"one unit of two":     `{"units":{"db":{"version":"16.5","digest":"` + unitsDigest + `"},"app":{"version":"29.0.5"}}}`,
		"no digest on a typo": `{"units":{"cache":{"version":"7.2"}}}`,
	} {
		before := snapshotOf(t, bench.testServer, bench.serviceID)
		got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, body)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.digest_required" {
			t.Errorf("%s: %d %s, want 422 deploy.digest_required", name, got.Code, got.Body.String())
		}
		before.requireSame(name)
	}

	// L'interface : le même geste, sans corps, passe (la sauvegarde d'avant, le
	// verrou et le reste se jugent comme toujours).
	if got := callAPI(bench.Server, http.MethodPost, "/api/directory/services/"+bench.serviceID+"/actions/redeploy", map[string]any{}); got.Code != http.StatusCreated {
		t.Errorf("the interface without digest: %d %s, want 201", got.Code, got.Body.String())
	}
}

// R-D8-4 : un jeton borné à un service n'atteint que lui ; un autre service
// est 403 out_of_scope, et rien n'y change.
func TestR_D8_4_ATokenLimitedToAServiceReachesOnlyIt(t *testing.T) {
	bench := newUnitsBench(t)
	other := bench.declareSecondService(t)
	cleartext, token, err := bench.apiTokens.Create(t.Context(), apitoken.Request{
		Client: "test", Name: "ci-wiki", Scope: apitoken.ScopeWrite, Verbs: []string{verb.DeployService},
		Reach: apitoken.Reach{OnlyServices: true, Services: []string{other}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = token

	before := snapshotOf(t, bench.testServer, bench.serviceID)
	got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), cleartext, deployUnitsBody(unitsNewTag, unitsDigest))
	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenOutOfScope {
		t.Errorf("another service: %d %s, want 403 %s", got.Code, got.Body.String(), codeAPITokenOutOfScope)
	}
	before.requireSame("another service")

	// Un service inconnu ne se distingue pas d'un service hors portée.
	if got := callBearerBody(bench.Server, http.MethodPost, deployPath("svc_inconnu"), cleartext, ""); got.Code != http.StatusForbidden {
		t.Errorf("an unknown service: %d, want 403", got.Code)
	}

	// Un jeton qui ne porte pas le verbe : 403 verb_forbidden.
	noVerb, _ := bench.issueWriteToken(t, "ci-sans-verbe", verb.StopService)
	if got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), noVerb, ""); got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenVerbForbidden {
		t.Errorf("without the verb: %d %s, want 403 %s", got.Code, got.Body.String(), codeAPITokenVerbForbidden)
	}
}

// R-D8-12 : le corps ne change que des versions, pour tout jeton : image ou
// command, au sommet ou dans une unité, est 422, et l'annuaire ne change pas.
func TestR_D8_12_AnImageOrACommandInTheBodyIsRefusedToAnyToken(t *testing.T) {
	bench := newUnitsBench(t)
	unlimited, _ := bench.issueWriteToken(t, "ci-libre", verb.DeployService)
	limited, _, err := bench.apiTokens.Create(t.Context(), apitoken.Request{
		Client: "test", Name: "ci-nextcloud", Scope: apitoken.ScopeWrite, Verbs: []string{verb.DeployService},
		Reach: apitoken.Reach{OnlyServices: true, Services: []string{bench.serviceID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	inUnit := func(field string) string {
		return `{"units":{"db":{"version":"16.5","digest":"` + unitsDigest + `","` + field + `":"evil"}}}`
	}
	bodies := map[string]string{
		"image at the top":     `{"image":"evil/postgres"}`,
		"command at the top":   `{"command":"sh -c evil"}`,
		"image in a unit":      inUnit("image"),
		"command in a unit":    inUnit("command"),
		"another case":         inUnit("Image"),
		"image beside a unit":  `{"units":{"db":{"version":"16.5","digest":"` + unitsDigest + `"}},"image":"evil"}`,
		"a field of the model": `{"ports":["80:80"]}`,
	}
	for tokenName, bearer := range map[string]string{"unlimited": unlimited, "limited to the service": limited} {
		for name, body := range bodies {
			before := snapshotOf(t, bench.testServer, bench.serviceID)
			got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, body)
			if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.body_versions_only" {
				t.Errorf("%s, %s: %d %s, want 422 deploy.body_versions_only", tokenName, name, got.Code, got.Body.String())
			}
			before.requireSame(tokenName + ", " + name)
		}
	}
}

// R-D8-12 : une autre casse n'est pas un champ de versions, au sommet ou dans
// une unité : 422 et l'annuaire ne change pas.
func TestR_D8_12_AnotherCaseIsNotAVersionField(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)
	bodies := map[string]string{
		"Units":   `{"Units":{"db":{"version":"16.5","digest":"` + unitsDigest + `"}}}`,
		"Version": `{"units":{"db":{"Version":"16.5","digest":"` + unitsDigest + `"}}}`,
		"Digest":  `{"units":{"db":{"version":"16.5","Digest":"` + unitsDigest + `"}}}`,
		"both":    `{"units":{"db":{"Version":"16.5","Digest":"` + unitsDigest + `"}}}`,
	}
	for name, body := range bodies {
		before := snapshotOf(t, bench.testServer, bench.serviceID)
		got := callBearerBody(bench.Server, http.MethodPost, deployPath(bench.serviceID), bearer, body)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.body_versions_only" {
			t.Errorf("%s: %d %s, want 422 deploy.body_versions_only", name, got.Code, got.Body.String())
		}
		before.requireSame(name)
	}
}

// declareSecondService déclare un autre service sur la machine, dans un autre
// projet Compose.
func (b unitsBench) declareSecondService(t *testing.T) string {
	t.Helper()
	request := nextcloudRequest(remoteID)
	request.Name, request.Title, request.ComposeProject = "wiki", "Wiki", "wiki"
	created := callAPI(b.Server, http.MethodPost, "/api/directory/services", request)
	if created.Code != http.StatusCreated {
		t.Fatalf("second service: %d %s", created.Code, created.Body.String())
	}
	var service struct {
		ID string `json:"id"`
	}
	decodeAPI(t, created, &service)
	return service.ID
}
