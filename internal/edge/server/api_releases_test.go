package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les deux lectures de T06-16 (D2 §5, « Lecture … (0) »).
const (
	releasesRoute = "GET /api/directory/services/{id}/releases"
	releaseRoute  = "GET /api/directory/services/{id}/releases/{number}"
)

// releaseReply : ce que les tests lisent d'une version dans l'API. Le rang
// (number) est le seul moyen de viser une version (D2 R-D2-12) ; le nom
// (label, shown_label) vient avec T06-21.
type releaseReply struct {
	Number        int             `json:"number"`
	State         string          `json:"state"`
	JudgedBy      string          `json:"judged_by"`
	Reason        string          `json:"reason"`
	RunID         *string         `json:"run_id"`
	ActorKind     string          `json:"actor_kind"`
	ActorName     string          `json:"actor_name"`
	ComposeSHA256 string          `json:"compose_sha256"`
	Snapshot      json.RawMessage `json:"snapshot"`
	RequestedAt   string          `json:"requested_at"`
	SettledAt     *string         `json:"settled_at"`
}

type releasesReply struct {
	Releases       []releaseReply `json:"releases"`
	PendingChanges []string       `json:"pending_changes"`
}

// releaseSum : l'empreinte du compose.yml envoyé suit les identifiants tirés
// au hasard qu'il porte.
var releaseSum = regexp.MustCompile(`"compose_sha256":"[0-9a-f]{64}"`)

// releaseRun : le run de chaque version a un identifiant tiré au hasard.
var releaseRun = regexp.MustCompile(`"run_id":"[0-9a-f]{16}"`)

// normalizeReleases : normalize, puis l'empreinte et le run de chaque
// version.
func normalizeReleases(body string) string {
	return releaseRun.ReplaceAllString(releaseSum.ReplaceAllString(normalize(body), `"compose_sha256":"SUM"`), `"run_id":"run_ID"`)
}

// releaseBench : le service déployable de deploySetupSession et de quoi faire
// parler son agent.
type releaseBench struct {
	server  *testServer
	id      string
	session *machine.Session
}

func newReleaseBench(t *testing.T) *releaseBench {
	t.Helper()
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	return &releaseBench{server: server, id: id, session: session}
}

// send poste le geste avec ce corps et rend le run ; l'agent rapporte state
// si state n'est pas vide.
func (b *releaseBench) send(t *testing.T, path string, body map[string]any, state agentwire.ActionState, reason string) actionRunJSON {
	t.Helper()
	sent := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+path, body)
	if sent.Code != http.StatusCreated {
		t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	if state != "" {
		report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: state, Reason: reason}}}
		if got := b.server.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
			t.Fatalf("report: %d %s", got.Code, got.Body.String())
		}
	}
	return run
}

func (b *releaseBench) releases(t *testing.T) []releaseReply {
	t.Helper()
	got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("releases: %d %s", got.Code, got.Body.String())
	}
	var reply releasesReply
	decodeAPI(t, got, &reply)
	return reply.Releases
}

// R-VIE-1 par l'API : trois déploiements, trois versions, la plus récente en
// tête ; chacune se relit par son rang, avec son instantané.
func TestR_VIE_1_EverySentDeploymentIsARelease(t *testing.T) {
	b := newReleaseBench(t)
	first := b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	b.send(t, "/actions/redeploy", map[string]any{}, agentwire.ActionSucceeded, "")
	b.send(t, "/actions/redeploy", map[string]any{}, agentwire.ActionFailed, agentwire.ReasonComposeFailed)

	listed := b.releases(t)
	var shown []string
	for _, release := range listed {
		shown = append(shown, release.State)
	}
	if len(listed) != 3 || listed[0].Number != 3 || listed[2].Number != 1 || strings.Join(shown, ",") != "failed,active,superseded" {
		t.Fatalf("releases %+v", listed)
	}
	body := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil).Body.String()
	goldentest.Compare(t, filepath.Join("testdata", "service_releases.golden.json"), normalizeReleases(body))

	got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases/1", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("release 1: %d %s", got.Code, got.Body.String())
	}
	var one releaseReply
	decodeAPI(t, got, &one)
	if one.Number != 1 || one.State != "superseded" || one.RunID == nil || *one.RunID != first.ID || !json.Valid(one.Snapshot) || !strings.Contains(string(one.Snapshot), "29.0.4") {
		t.Fatalf("release 1 %+v", one)
	}
}

// R-D2-2 par l'API : machine hors ligne, 409, et la liste reste vide (200 :
// le service existe, il n'a pas de version).
func TestR_D2_2_AnOfflineMachineWritesNoRelease(t *testing.T) {
	b := newReleaseBench(t)
	b.server.machines.Disconnect(b.session)

	got := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/deploy", map[string]any{})

	if got.Code != http.StatusConflict {
		t.Fatalf("offline deploy: %d %s", got.Code, got.Body.String())
	}
	if releases := b.releases(t); len(releases) != 0 {
		t.Fatalf("releases %+v", releases)
	}
}

// R-D2-8 par l'API : cent jours sans run, la version active se lit toujours ;
// son run est parti.
func TestR_D2_8_TheActiveReleaseOutlivesTheRunPurge(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	if err := b.server.db.PurgeRuns(context.Background(), testNow.Add(100*24*time.Hour-action.Retention)); err != nil {
		t.Fatal(err)
	}

	releases := b.releases(t)
	if len(releases) != 1 || releases[0].State != "active" || releases[0].RunID != nil {
		t.Fatalf("releases after the purge %+v", releases)
	}
}

// Sécurité : une version se vise par son service et son rang, rien d'autre.
// Un rang d'un autre service, un service inconnu, un rang mal formé : 404 ou
// 400, jamais 200 ni 500.
func TestReleases_AServiceReadsOnlyItsOwn(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	other := nextcloudRequest(remoteID)
	other.Name, other.ComposeProject = "wiki", "wiki"
	created := callAPI(b.server.Server, http.MethodPost, "/api/directory/services", other)
	if created.Code != http.StatusCreated {
		t.Fatalf("second service: %d %s", created.Code, created.Body.String())
	}
	var wiki declaredServiceJSON
	decodeAPI(t, created, &wiki)

	paths := []string{
		"/api/directory/services/" + wiki.ID + "/releases/1",
		"/api/directory/services/svc_0000000000000000/releases",
		"/api/directory/services/svc_0000000000000000/releases/1",
		"/api/directory/services/" + b.id + "/releases/2",
		"/api/directory/services/" + b.id + "/releases/0",
		"/api/directory/services/" + b.id + "/releases/-1",
		"/api/directory/services/" + b.id + "/releases/1.0",
		"/api/directory/services/" + b.id + "/releases/01",
		"/api/directory/services/" + b.id + "/releases/x",
		"/api/directory/services/" + b.id + "/releases/99999999999999999999999",
		"/api/directory/services/" + b.id + "/releases/1%20OR%201=1",
	}
	for _, path := range paths {
		got := callAPI(b.server.Server, http.MethodGet, path, nil)
		if got.Code != http.StatusNotFound && got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", path, got.Code, got.Body.String())
		}
	}
	if wikiReleases := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+wiki.ID+"/releases", nil); wikiReleases.Code != http.StatusOK ||
		strings.Contains(wikiReleases.Body.String(), `"number"`) {
		t.Fatalf("the other service lists: %d %s", wikiReleases.Code, wikiReleases.Body.String())
	}
}

// Sécurité, D2 §7 : aucune valeur de secret dans une version, ni dans la
// liste ni dans la lecture d'une seule.
func TestReleases_NoSecretValueIsRead(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{"variables": map[string]string{"POSTGRES_PASSWORD": deployVariableValue}}, agentwire.ActionSucceeded, "")
	secret := deployVariableValue
	for _, path := range []string{"/releases", "/releases/1"} {
		got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+path, nil)
		if got.Code != http.StatusOK || strings.Contains(got.Body.String(), secret) {
			t.Fatalf("%s: %d %s", path, got.Code, got.Body.String())
		}
	}
}

// Niveau 0 : les deux lectures sont ouvertes aux jetons, et à eux seuls en
// lecture ; aucune route n'écrit une version (T06-16 ne pose aucun geste),
// hors son nom (T06-21, service.release.label), qui ne touche ni l'état ni
// l'instantané.
func TestReleases_ATokenReadsThemAtLevelZero(t *testing.T) {
	for _, route := range []string{releasesRoute, releaseRoute} {
		if _, found := verb.Default.ReadByRoute(route); !found {
			t.Errorf("%s is not a reading of the registry", route)
		}
	}
	server := newTestServer(t)
	for _, route := range server.routes() {
		if strings.Contains(route.pattern, "/releases") && route.method != http.MethodGet && route.method+" "+route.pattern != releaseLabelRoute {
			t.Errorf("%s %s writes a release", route.method, route.pattern)
		}
	}
}

// Le bandeau : la déclaration changée après le dernier déploiement réussi se
// lit dans pending_changes, champ par champ ; redéployée, plus rien n'attend.
func TestReleases_PendingChangesCompareTheDeclarationToTheActiveRelease(t *testing.T) {
	b := newReleaseBench(t)
	if got := b.pendingChanges(t); len(got) != 0 {
		t.Fatalf("pending changes before any release: %v", got)
	}
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	if got := b.pendingChanges(t); len(got) != 0 {
		t.Fatalf("pending changes right after the deploy: %v", got)
	}
	current, err := b.server.db.GetDeclaredService(context.Background(), b.id)
	if err != nil {
		t.Fatal(err)
	}
	definition := current.Definition()
	definition.Title = "Nuage"
	if _, err := b.server.directory.UpdateService(context.Background(), b.id, definition); err != nil {
		t.Fatal(err)
	}
	if got := b.pendingChanges(t); !slices.Contains(got, "title") {
		t.Fatalf("pending changes after a title change: %v", got)
	}
	b.send(t, "/actions/redeploy", map[string]any{}, agentwire.ActionSucceeded, "")
	if got := b.pendingChanges(t); len(got) != 0 {
		t.Fatalf("pending changes after the redeploy: %v", got)
	}
}

func (b *releaseBench) pendingChanges(t *testing.T) []string {
	t.Helper()
	got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil)
	var reply releasesReply
	decodeAPI(t, got, &reply)
	return reply.PendingChanges
}
