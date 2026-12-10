package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le retour par l'API (R-D2-3, R-D2-9).

// revertBench : le service déployable de deploySetupSession et de quoi faire
// parler son agent.
type revertBench struct {
	server  *testServer
	id      string
	session *machine.Session
}

func newRevertBench(t *testing.T) *revertBench {
	t.Helper()
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	return &revertBench{server: server, id: id, session: session}
}

// deployment poste un geste de déploiement et fait rapporter state par
// l'agent, avec l'empreinte tirée de chaque unité.
func (b *revertBench) deployment(t *testing.T, path string, state agentwire.ActionState, reason string) actionRunJSON {
	t.Helper()
	digests := agentwire.ImageDigests{"app": "sha256:" + strings.Repeat("a", 64), "db": "sha256:" + strings.Repeat("d", 64)}
	return b.deploymentWith(t, path, state, reason, digests)
}

// deploymentWith : comme deployment, avec ces empreintes rapportées (aucune
// pour une version d'avant T06-17).
func (b *revertBench) deploymentWith(t *testing.T, path string, state agentwire.ActionState, reason string, digests agentwire.ImageDigests) actionRunJSON {
	t.Helper()
	sent := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+path, map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	result := agentwire.ActionResult{RunID: run.ID, State: state, Reason: reason, Deploy: &agentwire.DeployReport{ImageDigests: digests}}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{result}}
	if got := b.server.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", got.Code, got.Body.String())
	}
	return run
}

// revert poste le retour avec ce corps.
func (b *revertBench) revert(payload any) *httptest.ResponseRecorder {
	return callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/revert", payload)
}

// updateRuns compte les docker.update du service : un retour refusé n'en
// ajoute aucun.
func (b *revertBench) updateRuns(t *testing.T) int {
	t.Helper()
	runs, err := b.server.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, run := range runs {
		if run.ServiceID == b.id && run.Kind == agentwire.KindDockerUpdate {
			count++
		}
	}
	return count
}

// R-D2-9 par l'API (critère de D2 §8) : une version failed reste listée ;
// service.revert vers elle est refusé deploy.release_failed, et rien ne
// part. La 1 (ancienne) se vise : témoin que la route existe et répond.
func TestR_D2_9_RevertToAFailedReleaseIsRefused(t *testing.T) {
	b := newRevertBench(t)
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")                           // 1
	b.deployment(t, "/actions/redeploy", agentwire.ActionFailed, agentwire.ReasonComposeFailed) // 2 : failed
	b.deployment(t, "/actions/redeploy", agentwire.ActionRefused, agentwire.ReasonDiskFull)     // 3 : refused
	b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "")                         // 4 : active
	before := b.updateRuns(t)

	for _, number := range []int{2, 3} {
		got := b.revert(map[string]any{"number": number})
		if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.release_failed" {
			t.Errorf("revert to %d: %d %s, want 409 deploy.release_failed", number, got.Code, got.Body.String())
		}
	}
	if got := b.updateRuns(t); got != before {
		t.Fatalf("a refused revert sent %d orders", got-before)
	}

	if got := b.revert(map[string]any{"number": 1}); got.Code != http.StatusCreated {
		t.Errorf("revert to 1: %d %s", got.Code, got.Body.String())
	}
}

// R-D2-9, S-1 : le serveur dit d'avance ce qu'il refusera. Une version
// superseded sans empreinte n'est pas reprenable : l'API le montre avec la
// clé du refus, et le retour la répète en 409 sans rien envoyer.
func TestR_D2_9_AReleaseWithoutDigestIsShownNotRevertible(t *testing.T) {
	b := newRevertBench(t)
	b.deploymentWith(t, "/actions/deploy", agentwire.ActionSucceeded, "", agentwire.ImageDigests{}) // 1 : sans empreinte
	b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "")                             // 2 : active
	before := b.updateRuns(t)

	listed := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("releases: %d %s", listed.Code, listed.Body.String())
	}
	var got releasesJSON
	decodeAPI(t, listed, &got)
	for _, release := range got.Releases {
		switch release.Number {
		case 1:
			if release.Revertible || release.RevertRefusal != "deploy.release_unpinned" {
				t.Errorf("release 1: revertible %v, refusal %q", release.Revertible, release.RevertRefusal)
			}
		case 2:
			if release.Revertible || release.RevertRefusal != "" {
				t.Errorf("release 2: revertible %v, refusal %q", release.Revertible, release.RevertRefusal)
			}
		}
	}

	if reverted := b.revert(map[string]any{"number": 1}); reverted.Code != http.StatusConflict || errorCode(t, reverted) != "deploy.release_unpinned" {
		t.Errorf("revert to 1: %d %s, want 409 deploy.release_unpinned", reverted.Code, reverted.Body.String())
	}
	if after := b.updateRuns(t); after != before {
		t.Errorf("a refused revert sent %d orders", after-before)
	}
}

// Piège du ticket : seul le rang vise une version, jamais son nom (T06-21),
// et le corps n'a que lui. Un corps mal formé est refusé à la lecture (400),
// avant tout jugement ; un rang qui n'est pas celui d'une ancienne version
// du service (la 2 est l'active) ne part pas. Aucun cas n'envoie d'ordre ni ne répond 500.
func TestRevert_OnlyTheNumberTargetsARelease(t *testing.T) {
	b := newRevertBench(t)
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")
	b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "")
	before := b.updateRuns(t)

	malformed := map[string]any{
		"by name":            map[string]any{"name": "29.0.4"},
		"by label":           map[string]any{"label": "29.0.4"},
		"number and name":    map[string]any{"number": 1, "name": "29.0.4"},
		"number as text":     map[string]any{"number": "1"},
		"decimal number":     map[string]any{"number": 1.5},
		"number and env":     map[string]any{"number": 1, "env": "A=1"},
		"number and data":    map[string]any{"number": 1, "with_data": true},
		"huge number":        map[string]any{"number": 1e30},
		"number as an array": map[string]any{"number": []int{1}},
	}
	for name, payload := range malformed {
		t.Run(name, func(t *testing.T) {
			if got := b.revert(payload); got.Code != http.StatusBadRequest {
				t.Errorf("%d %s, want 400", got.Code, got.Body.String())
			}
		})
	}
	// Un corps vide ou un rang nul se lisent comme le rang 0 : aucune
	// version ne le porte, 404 ; l'active (la 2) se refuse.
	unknown := []map[string]any{{}, {"number": nil}, {"number": 0}, {"number": -1}, {"number": 99}}
	for _, payload := range unknown {
		if got := b.revert(payload); got.Code != http.StatusNotFound {
			t.Errorf("revert %v: %d %s, want 404", payload, got.Code, got.Body.String())
		}
	}
	if got := b.revert(map[string]any{"number": 2}); got.Code != http.StatusConflict || errorCode(t, got) != "deploy.release_not_superseded" {
		t.Errorf("revert to the active one: %d %s", got.Code, got.Body.String())
	}
	if got := b.updateRuns(t); got != before {
		t.Errorf("%d orders sent", got-before)
	}
}

// Sécurité : un service inconnu répond 404 sans rien envoyer, comme deploy
// et redeploy.
func TestRevert_AnUnknownServiceIsNotFound(t *testing.T) {
	server := newTestServer(t)
	got := callAPI(server.Server, http.MethodPost, "/api/directory/services/svc_inconnu/actions/revert", map[string]any{"number": 1})
	if got.Code != http.StatusNotFound {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.") {
		t.Fatalf("an order left: %s", runs.Body.String())
	}
}

// R-D2-3, D2 §5 : revenir à une version dont une variable obligatoire n'est
// plus dans l'.env de la machine est refusé avant l'envoi, avec son nom ;
// aucun ordre, rien d'écrit. Une fois posée, le retour passe.
func TestR_D2_3_ARevertThatNeedsAMissingVariableIsRefusedBeforeSending(t *testing.T) {
	b := newVariablesBench(t)
	service := b.createMailService(t, "mail-revert")
	b.declareVariables(t, service.ID, typedSecret("SMTP_PASSWORD", true), typedSecret("SMTP_HINT", false), generatedSecret("SESSION_KEY"))
	digests := agentwire.ImageDigests{"app": "sha256:" + strings.Repeat("a", 64)}
	deploy := func(path string, names ...string) {
		t.Helper()
		// Un nom posé par le geste voyage avec lui (R-D3-8) : sans lui, le
		// déploiement serait refusé avant l'envoi.
		body := map[string]any{}
		if len(names) > 0 {
			body["variables"] = map[string]string{names[0]: "valeur-exemple"}
		}
		sent := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+service.ID+path, body)
		if sent.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
		}
		var run actionRunJSON
		decodeAPI(t, sent, &run)
		section := &agentwire.DeployReport{JudgedBy: agentwire.JudgedByStable, EnvNames: names, ImageDigests: digests}
		report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded, Deploy: section}}}
		if got := b.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
			t.Fatalf("report: %d %s", got.Code, got.Body.String())
		}
	}
	revert := func() *httptest.ResponseRecorder {
		return callAPI(b.Server, http.MethodPost, "/api/directory/services/"+service.ID+"/actions/revert", map[string]any{"number": 1})
	}
	updates := func() int {
		runs, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, run := range runs {
			if run.ServiceID == service.ID && run.Kind == agentwire.KindDockerUpdate {
				count++
			}
		}
		return count
	}
	deploy("/actions/deploy", "SMTP_PASSWORD") // 1 : la variable est posée
	deploy("/actions/redeploy")                // 2 : l'.env ne la porte plus
	before := updates()

	refused := revert()
	if refused.Code != http.StatusConflict || errorCode(t, refused) != "deploy.variable_missing" {
		t.Fatalf("revert: %d %s, want 409 deploy.variable_missing", refused.Code, refused.Body.String())
	}
	var body struct {
		Variables []string `json:"variables"`
	}
	decodeAPI(t, refused, &body)
	if !slices.Equal(body.Variables, []string{"SMTP_PASSWORD"}) {
		t.Errorf("named variables %v, want only the required typed one", body.Variables)
	}
	if got := updates(); got != before {
		t.Errorf("a refused revert sent %d orders", got-before)
	}

	// Posée de nouveau (un déploiement dont l'.env la porte), le retour passe.
	deploy("/actions/redeploy", "SMTP_PASSWORD") // 3
	if got := revert(); got.Code != http.StatusCreated {
		t.Errorf("revert once set: %d %s", got.Code, got.Body.String())
	}
}

// R-D2-3 et R-D3-8 : un retour se juge sur la version visée, pas sur la
// déclaration qu'il quitte. Revenir à une version qui n'attend pas la
// variable obligatoire manquante passe.
func TestR_D2_3_ARevertToAVersionWithoutTheMissingVariablePasses(t *testing.T) {
	b := newVariablesBench(t)
	service := b.createMailService(t, "mail-revert-away")
	digests := agentwire.ImageDigests{"app": "sha256:" + strings.Repeat("a", 64)}
	deploy := func(path string, body map[string]any) {
		t.Helper()
		sent := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+service.ID+path, body)
		if sent.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
		}
		var run actionRunJSON
		decodeAPI(t, sent, &run)
		section := &agentwire.DeployReport{JudgedBy: agentwire.JudgedByStable, ImageDigests: digests}
		report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded, Deploy: section}}}
		if got := b.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
			t.Fatalf("report: %d %s", got.Code, got.Body.String())
		}
	}
	deploy("/actions/deploy", map[string]any{}) // 1 : aucune variable attendue
	b.declareVariables(t, service.ID, typedSecret("SMTP_PASSWORD", true))
	// 2 : attend SMTP_PASSWORD, que l'agent ne rapporte jamais vue.
	deploy("/actions/redeploy", map[string]any{"variables": map[string]string{"SMTP_PASSWORD": "valeur-exemple"}})

	if got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+service.ID+"/actions/redeploy", map[string]any{}); errorCode(t, got) != "deploy.variable_missing" {
		t.Fatalf("redeploy: %d %s, want the variable missing", got.Code, got.Body.String())
	}
	if got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+service.ID+"/actions/revert", map[string]any{"number": 1}); got.Code != http.StatusCreated {
		t.Errorf("revert to a version without the variable: %d %s", got.Code, got.Body.String())
	}
}
