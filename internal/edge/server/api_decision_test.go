package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Décider d'une version qui attend une décision (R-VIE-4, R-A4-12). Les
// noms (decision…) ne croisent ni ceux de T06-16 (release…) ni ceux de
// T06-19 (revert…).
const (
	decisionReasonUnhealthyKept = agentwire.ReasonUnhealthyKept
	decisionKeepVerb            = "service.keep"
	decisionRevertVerb          = "service.revert"
)

// decisionBench : le service déployable de deploySetupSession et de quoi
// faire parler son agent.
type decisionBench struct {
	server  *testServer
	id      string
	session *machine.Session
}

func newDecisionBench(t *testing.T) *decisionBench {
	t.Helper()
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	return &decisionBench{server: server, id: id, session: session}
}

// deployment poste un geste de déploiement par la session et fait
// rapporter state par l'agent.
func (b *decisionBench) deployment(t *testing.T, path string, state agentwire.ActionState, reason string) {
	t.Helper()
	sent := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+path, map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("%s: %d %s", path, sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	result := agentwire.ActionResult{RunID: run.ID, State: state, Reason: reason}
	if state == agentwire.ActionSucceeded {
		result.Deploy = &agentwire.DeployReport{ImageDigests: b.pinnedImages(t)}
	}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{result}}
	if got := b.server.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", got.Code, got.Body.String())
	}
}

// pinnedImages : une empreinte par unité, pour qu'une version réussie se
// reprenne (sans elle, le retour est refusé : deploy.release_unpinned).
func (b *decisionBench) pinnedImages(t *testing.T) agentwire.ImageDigests {
	t.Helper()
	found, err := b.server.reader.GetDeclaredService(context.Background(), b.id)
	if err != nil {
		t.Fatal(err)
	}
	digests := agentwire.ImageDigests{}
	for _, unit := range found.Units {
		digests[unit.Name] = imageDigest("a")
	}
	return digests
}

// awaitingDecision : une version 1 active, puis un redéploiement dont la
// santé est mauvaise après une migration ; l'agent n'est pas revenu.
func (b *decisionBench) awaitingDecision(t *testing.T) {
	t.Helper()
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")
	b.deployment(t, "/actions/redeploy", agentwire.ActionFailed, decisionReasonUnhealthyKept)
}

func (b *decisionBench) life(t *testing.T) directory.Life {
	t.Helper()
	found, err := b.server.reader.GetDeclaredService(context.Background(), b.id)
	if err != nil {
		t.Fatal(err)
	}
	return found.Life
}

// runCount compte les ordres partis pour le service.
func (b *decisionBench) runCount(t *testing.T) int {
	t.Helper()
	runs, err := b.server.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, run := range runs {
		if run.ServiceID == b.id {
			count++
		}
	}
	return count
}

func (b *decisionBench) keepBy(bearer string) *httptest.ResponseRecorder {
	return callBearerBody(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/keep", bearer, "{}")
}

func (b *decisionBench) revertBy(bearer string) *httptest.ResponseRecorder {
	return callBearerBody(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/revert", bearer, `{"number":1}`)
}

// decisionToken : un jeton qui porte service.keep et service.revert.
func (b *decisionBench) decisionToken(t *testing.T) string {
	t.Helper()
	for _, id := range []string{decisionKeepVerb, decisionRevertVerb} {
		if _, found := verb.Default.Lookup(id); !found {
			t.Fatalf("%s is not in the registry", id)
		}
	}
	bearer, _ := b.server.issueWriteToken(t, "agent", decisionKeepVerb, decisionRevertVerb)
	return bearer
}

// requireDecisionRequest : 202, le verbe, une demande en attente sur ce
// service.
func (b *decisionBench) requireDecisionRequest(t *testing.T, label, verbID string, got *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != http.StatusAccepted {
		t.Fatalf("%s: %d %s, want 202", label, got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != verbID || reply.RequestID == "" || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
	pending, err := b.server.requests.ListPending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(pending, func(request verbrequest.Request) bool {
		return request.ID == reply.RequestID && request.Verb == verbID && request.ObjectID() == b.id
	}) {
		t.Fatalf("%s: request %s not pending on %s", label, reply.RequestID, b.id)
	}
}

// R-A4-12 (ferme le ticket) : un jeton qui appelle service.keep sur un
// service qui attend une décision reçoit 202 et une demande ; service.revert
// aussi, quel que soit le diff de la version visée (T06-22, ARB-94). Rien ne part, la vie reste « attend ta décision » tant qu'une personne n'a
// pas confirmé (critère de D2 §8, E11-11).
func TestR_A4_12_KeepAndRevertFromAwaitingDecisionAreLevelTwo(t *testing.T) {
	b := newDecisionBench(t)
	b.awaitingDecision(t)
	bearer := b.decisionToken(t)
	before := b.runCount(t)

	b.requireDecisionRequest(t, "keep", decisionKeepVerb, b.keepBy(bearer))
	b.requireDecisionRequest(t, "revert", decisionRevertVerb, b.revertBy(bearer))
	pending, err := b.server.requests.ListPending(context.Background())
	if err != nil || len(pending) != 2 {
		t.Fatalf("%d pending requests (%v), want the keep and the revert", len(pending), err)
	}

	if got := b.runCount(t); got != before {
		t.Fatalf("%d orders left before a person confirmed", got-before)
	}
	if got := b.life(t); got != directory.LifeAwaitingDecision {
		t.Fatalf("life %q, want %q", got, directory.LifeAwaitingDecision)
	}
}

// R-A4-12 : la visée est la version active, sans aucune différence avec ce
// qui tourne ; une décision attend, le retour par jeton dépose quand même une
// demande, et sans décision le même retour agit.
func TestR_A4_12_AnIdenticalRevertFromAwaitingDecisionStillAsks(t *testing.T) {
	b := newDecisionBench(t)
	b.awaitingDecision(t)
	_, redefines, err := b.server.deploy.RevertChangesOf(context.Background(), b.id, 1)
	if err != nil || len(redefines) != 0 {
		t.Fatalf("the target must not redefine anything: %v %v", redefines, err)
	}
	b.requireDecisionRequest(t, "revert to the active release", decisionRevertVerb, b.revertBy(b.decisionToken(t)))
}

// R-A4-12 : sans décision en attente, service.revert reste de niveau 1 :
// pas de demande (il agit, ou il est fermé aux jetons tant que T06-22 n'a
// pas jugé ce qu'il exécute, PREP-T06-19 P10).
func TestR_A4_12_ARevertWithoutADecisionIsNoRequest(t *testing.T) {
	b := newDecisionBench(t)
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")
	b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "")
	bearer := b.decisionToken(t)
	if got := b.revertBy(bearer); got.Code == http.StatusAccepted {
		t.Fatalf("a revert without a decision became a request: %s", got.Body.String())
	}
}

// R-VIE-4 : quand la base a pu migrer, rien ne revient seul. Le rapport
// unhealthy_kept met le service en « attend ta décision » ; aucun ordre ne
// part après lui (ni docker.rollback, ni docker.update), et la décision
// appartient à une personne.
func TestR_VIE_4_AwaitingDecisionAsksAPerson(t *testing.T) {
	b := newDecisionBench(t)
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")
	before := b.runCount(t)
	b.deployment(t, "/actions/redeploy", agentwire.ActionFailed, decisionReasonUnhealthyKept)

	if got := b.life(t); got != directory.LifeAwaitingDecision {
		t.Fatalf("life %q, want %q", got, directory.LifeAwaitingDecision)
	}
	if got := b.runCount(t); got != before+1 {
		t.Fatalf("%d orders after the redeployment, want only the redeployment", got-before)
	}
}

// service.keep par une personne : la version qui attend devient l'active,
// le service est « en marche », aucun ordre ne part (elle tourne déjà). Une
// seconde fois, ou sur un service qui n'attend rien, c'est un refus, sans
// ordre ; un service inconnu, 404.
func TestKeep_APersonKeepsWhatAwaitsAndNothingIsSent(t *testing.T) {
	b := newDecisionBench(t)
	b.awaitingDecision(t)
	before := b.runCount(t)
	keep := func() *httptest.ResponseRecorder {
		return callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/keep", map[string]any{})
	}

	if got := keep(); got.Code < 200 || got.Code >= 300 {
		t.Fatalf("keep: %d %s", got.Code, got.Body.String())
	}
	if got := b.life(t); got != directory.LifeRunning {
		t.Fatalf("life %q after keep", got)
	}
	if got := keep(); got.Code < 400 || got.Code >= 500 {
		t.Fatalf("a second keep: %d %s", got.Code, got.Body.String())
	}
	if got := b.runCount(t); got != before {
		t.Fatalf("keep sent %d orders", got-before)
	}
	unknown := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/svc_inconnu/actions/keep", map[string]any{})
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown service: %d %s", unknown.Code, unknown.Body.String())
	}
}

// R-VIE-4 dans le plan de l'API : après un redéploiement unhealthy_kept, le
// plan rend l'active comme cible du retour et la version qui attend comme
// non-cible (le domaine est tenu par deploy, ici c'est le passage au JSON).
func TestR_VIE_4_PlanJSONCarriesTheDecisionToRevertible(t *testing.T) {
	b := newDecisionBench(t)
	b.awaitingDecision(t)

	var plan deployPlanJSON
	decodeAPI(t, callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/deploy-plan", nil), &plan)

	if plan.ActiveRelease == nil || plan.LatestRelease == nil {
		t.Fatalf("plan releases: active %v, latest %v", plan.ActiveRelease, plan.LatestRelease)
	}
	if !plan.ActiveRelease.Revertible {
		t.Error("the active release is not revertible while a decision awaits")
	}
	if plan.LatestRelease.Revertible {
		t.Error("the release that awaits a decision is revertible")
	}
}
