package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// upgradeSetup déploie le service (l'agent dit l'ordre réussi), puis fait
// remonter ce que la machine montre : le conteneur de la base et le constat
// d'image qui propose 16.5. Rend le service, l'unité de la base et la session.
func upgradeSetup(t *testing.T, server *testServer, rights string) (serviceID, dbUnitID string, session *machine.Session) {
	t.Helper()
	serviceID, session = deploySetupSession(t, server, rights)
	server.makeServiceRollbackCapable(t, session)
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	finished := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded}}}
	if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &finished}); got.Code != http.StatusNoContent {
		t.Fatalf("deploy result: %d %s", got.Code, got.Body.String())
	}
	server.offer(t, session, "")
	return serviceID, server.unitIDOf(t, serviceID, "db"), session
}

// offer fait voir à l'agent le conteneur de la base, et dire que 16.5 suit
// postgres:16.4, avec l'empreinte qu'il a lue pour ce tag au registre (vide :
// il ne l'a pas lue).
func (ts *testServer) offer(t *testing.T, session *machine.Session, newerDigest string) {
	t.Helper()
	// Le projet Compose et le dossier que le déploiement fige (R-D1-7).
	database := container.Observed{
		ContainerID: strings.Repeat("b", 64), Name: "nextcloud-db-1", Group: "cloud_nextcloud-production", Image: "postgres:16.4",
		ComposeService: "db", ComposeDir: "/srv/workspace/cloud/nextcloud-production", State: container.StateRunning, CreatedAt: testNow,
	}
	inventory := container.Report{Complete: true, Inventory: []container.Observed{database}}
	checks := update.Report{Results: []update.Result{{
		Image: "postgres:16.4", CheckedAt: testNow, Outcome: update.OutcomeOK,
		LocalDigest: "sha256:" + strings.Repeat("1", 64), RemoteDigest: "sha256:" + strings.Repeat("1", 64), NewerTag: "16.5", NewerDigest: newerDigest,
	}}}
	if got := ts.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Services: &inventory, Images: &checks}); got.Code != http.StatusNoContent {
		t.Fatalf("signal: %d %s", got.Code, got.Body.String())
	}
}

// makeServiceRollbackCapable : l'agent dit, à l'ouverture de son flux, qu'il
// revient seul à la version d'avant d'un service ; sans cela la montée est
// refusée.
func (ts *testServer) makeServiceRollbackCapable(t *testing.T, session *machine.Session) {
	t.Helper()
	status, err := ts.machines.Get(context.Background(), session.MachineID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.machines.NoteServiceRollbackVersion(context.Background(), status.Agent.ID, "1"); err != nil {
		t.Fatal(err)
	}
}

func (ts *testServer) versionOf(t *testing.T, unitID string) string {
	t.Helper()
	unit, err := ts.db.GetUnit(context.Background(), unitID)
	if err != nil {
		t.Fatal(err)
	}
	return unit.Version
}

// docker.update compte les ordres de redéploiement partis pour ce service.
func (ts *testServer) updateOrders(t *testing.T) int {
	t.Helper()
	runs, err := ts.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, run := range runs {
		if run.Kind == agentwire.KindDockerUpdate {
			count++
		}
	}
	return count
}

// Le geste écrit la version offerte et envoie le redéploiement : l'ordre porte
// le compose du nouveau tag, la fiche du service le nouveau tag, le journal
// dit l'unité et les deux versions.
func TestUpgrade_ChangesTheVersionAndRedeploysInOneGesture(t *testing.T) {
	server := newTestServer(t)
	serviceID, unitID, _ := upgradeSetup(t, server, "observe,docker.deploy,docker.update")

	sent := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unitID+"/actions/upgrade", map[string]any{"version": "16.5"})

	if sent.Code != http.StatusCreated {
		t.Fatalf("upgrade: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	if run.Kind != string(agentwire.KindDockerUpdate) || run.ServiceID == nil || *run.ServiceID != serviceID {
		t.Fatalf("run %+v", run)
	}
	if !strings.Contains(sent.Body.String(), "image: postgres:16.5") || strings.Contains(sent.Body.String(), "postgres:16.4") || strings.Contains(sent.Body.String(), `"env_change"`) {
		t.Fatalf("the order must carry the new compose and no variable: %s", sent.Body.String())
	}
	goldentest.Compare(t, filepath.Join("testdata", "deploy_upgrade.golden.json"), normalize(sent.Body.String()))
	if got := server.versionOf(t, unitID); got != "16.5" {
		t.Fatalf("declared version %q", got)
	}

	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Action == audit.ServiceUpdate && event.Details["via"] == "upgrade" {
			found = event.ObjectID == serviceID && event.Details["unit"] == "db" &&
				event.Details["version_before"] == "16.4" && event.Details["version_after"] == "16.5"
		}
	}
	if !found {
		t.Fatalf("no audit line for the upgrade: %+v", events)
	}
}

// Chaque refus arrive par sa clé, avec le statut de sa nature, et n'écrit
// rien : la version déclarée reste, aucun redéploiement ne part.
func TestUpgrade_RefusesWhatTheStateForbidsAndWritesNothing(t *testing.T) {
	server := newTestServer(t)
	serviceID, unitID, session := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	binary, err := server.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: remoteID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Units: []directory.UnitDefinition{{Name: "caddy", SystemdUnit: "caddy.service"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	call := func(unit string, payload any, status int, key string) {
		t.Helper()
		got := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unit+"/actions/upgrade", payload)
		if got.Code != status || errorCode(t, got) != key {
			t.Fatalf("%s %v: %d %s, want %d %s", unit, payload, got.Code, got.Body.String(), status, key)
		}
		if server.versionOf(t, unitID) != "16.4" || server.updateOrders(t) != 0 {
			t.Fatalf("a refusal wrote or sent (%s)", key)
		}
	}
	version := map[string]any{"version": "16.5"}

	call("unt_inconnue", version, http.StatusNotFound, "directory.unit_not_found")
	call(unitID, map[string]any{"version": "16.5", "force": true}, http.StatusBadRequest, "bad_json")
	call(binary.Units[0].ID, version, http.StatusUnprocessableEntity, "directory.unit_not_container")
	// Une autre version que celle que l'agent propose, même proche.
	call(unitID, map[string]any{"version": "16.6"}, http.StatusConflict, "deploy.version_not_offered")
	call(unitID, map[string]any{"version": "16.5 "}, http.StatusConflict, "deploy.version_not_offered")
	call(unitID, map[string]any{"version": ""}, http.StatusConflict, "deploy.version_not_offered")

	// Épinglée, l'unité n'a plus d'offre.
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+unitID+"/update-policy", unitPolicyRequest{Policy: "hold"}); got.Code != http.StatusNoContent {
		t.Fatalf("hold: %d", got.Code)
	}
	call(unitID, version, http.StatusConflict, "deploy.version_not_offered")
	if got := callAPI(server.Server, http.MethodPut, "/api/directory/units/"+unitID+"/update-policy", unitPolicyRequest{Policy: "watch"}); got.Code != http.StatusNoContent {
		t.Fatalf("watch: %d", got.Code)
	}

	// Une empreinte épinglée appartient à l'ancien tag : sans celle que
	// l'agent a lue pour le nouveau, refusée.
	found, err := server.db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	pinned := found.Definition()
	pinned.Units[1].Digest = "sha256:" + strings.Repeat("a", 64)
	if _, err := server.directory.UpdateService(context.Background(), serviceID, pinned); err != nil {
		t.Fatal(err)
	}
	call(unitID, version, http.StatusConflict, "deploy.unit_pinned_digest")
	pinned.Units[1].Digest = ""
	if _, err := server.directory.UpdateService(context.Background(), serviceID, pinned); err != nil {
		t.Fatal(err)
	}

	// La machine ne répond plus : l'ordre ne partirait pas, la version non plus.
	server.machines.Disconnect(session)
	call(unitID, version, http.StatusConflict, "machine.offline")
}

// Une unité épinglée passe par la route de montée à la version offerte, avec
// l'empreinte que l'agent a lue pour elle : on ne retire pas l'épingle à la
// main, et le compose qui part l'épingle à la nouvelle.
func TestUpgrade_APinnedUnitMovesWithTheOfferedDigest(t *testing.T) {
	server := newTestServer(t)
	serviceID, unitID, session := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	found, err := server.db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	pinned := found.Definition()
	pinned.Units[1].Digest = "sha256:" + strings.Repeat("a", 64)
	if _, err := server.directory.UpdateService(context.Background(), serviceID, pinned); err != nil {
		t.Fatal(err)
	}
	newer := "sha256:" + strings.Repeat("e", 64)
	server.offer(t, session, newer)

	sent := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unitID+"/actions/upgrade", map[string]any{"version": "16.5"})

	if sent.Code != http.StatusCreated || !strings.Contains(sent.Body.String(), "postgres:16.5@"+newer) {
		t.Fatalf("upgrade: %d %s", sent.Code, sent.Body.String())
	}
	unit, err := server.db.GetUnit(context.Background(), unitID)
	if err != nil || unit.Version != "16.5" || unit.Digest != newer {
		t.Fatalf("unit %+v %v", unit, err)
	}
}

// R-D2-2 par la route : machine hors ligne, 409 et rien d'écrit, ni version
// déclarée, ni version du service, ni run.
func TestR_D2_2_TheUpgradeRouteOfAnOfflineMachineWritesNothing(t *testing.T) {
	server := newTestServer(t)
	serviceID, unitID, session := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	releases, err := server.db.ListServiceReleases(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := server.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	server.machines.Disconnect(session)

	got := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unitID+"/actions/upgrade", map[string]any{"version": "16.5"})

	if got.Code != http.StatusConflict || errorCode(t, got) != "machine.offline" {
		t.Fatalf("offline: %d %s", got.Code, got.Body.String())
	}
	after, err := server.db.ListServiceReleases(context.Background(), serviceID)
	if err != nil || len(after) != len(releases) {
		t.Fatalf("releases %d -> %d (%v): a release was written", len(releases), len(after), err)
	}
	afterRuns, err := server.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil || len(afterRuns) != len(runs) {
		t.Fatalf("runs %d -> %d (%v): a run was written", len(runs), len(afterRuns), err)
	}
	if server.versionOf(t, unitID) != "16.4" {
		t.Fatal("the declared version moved")
	}
}

// Sans le droit docker.update, ou avant le premier déploiement, rien non plus.
func TestUpgrade_RefusesWithoutTheRightOrBeforeTheFirstDeployment(t *testing.T) {
	server := newTestServer(t)
	_, unitID, _ := upgradeSetup(t, server, "observe,docker.deploy")
	got := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unitID+"/actions/upgrade", map[string]any{"version": "16.5"})
	// La raison donne la ligne grant (A3, B-6) : le droit, sa machine, et la
	// ligne constante que root colle (R-DROIT-8), jamais « ré-enrôler ».
	var refused apiError
	decodeAPI(t, got, &refused)
	wantFix := fixJSON{Right: "docker.update", Machine: remoteID, Command: agentpolicy.PendingLine()}
	if got.Code != http.StatusConflict || refused.Error != "deploy.right_missing" || refused.Fix == nil || *refused.Fix != wantFix || server.versionOf(t, unitID) != "16.4" {
		t.Fatalf("without the right: %d %s, want the fix %+v", got.Code, got.Body.String(), wantFix)
	}

	// Jamais déployé, le service n'a aucun conteneur rattaché, donc pas
	// d'offre : refusé avant DeployImages, qui dirait deploy.not_deployed
	// (TestUpgrade_EachRefusalWritesNothing, « never deployed »).
	fresh := newTestServer(t)
	serviceID, freshSession := deploySetupSession(t, fresh, "observe,docker.deploy,docker.update")
	fresh.offer(t, freshSession, "")
	freshUnit := fresh.unitIDOf(t, serviceID, "db")
	got = callAPI(fresh.Server, http.MethodPost, "/api/directory/units/"+freshUnit+"/actions/upgrade", map[string]any{"version": "16.5"})
	if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.version_not_offered" || fresh.versionOf(t, freshUnit) != "16.4" || fresh.updateOrders(t) != 0 {
		t.Fatalf("before the first deployment: %d %s", got.Code, got.Body.String())
	}
}

// Un tag hostile n'arrive pas jusqu'au compose : celui que l'agent rapporte
// (un registre piégé) ne devient pas une offre, et celui que la requête
// porte, différent de l'offre, est refusé sans rien écrire.
func TestUpgrade_AHostileTagIsNeverOfferedNorWritten(t *testing.T) {
	server := newTestServer(t)
	_, unitID, session := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	hostile := []string{
		"16.5$x", "16.5${POSTGRES_PASSWORD}", "16.5#x", "16.5\nprivileged: true", "16.5:x", "evil.example/postgres:16.5",
		"16.5@sha256:" + strings.Repeat("0", 64), "latest",
	}
	for _, tag := range hostile {
		checks := update.Report{Results: []update.Result{{
			Image: "postgres:16.4", CheckedAt: testNow, Outcome: update.OutcomeOK, NewerTag: tag,
		}}}
		if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Images: &checks}); got.Code != http.StatusNoContent {
			t.Fatalf("signal %q: %d %s", tag, got.Code, got.Body.String())
		}
		offered, _, ok, err := server.directory.OfferedVersion(context.Background(), unitID)
		if err != nil || ok {
			t.Fatalf("%q reported by the agent became an offer: %q %v", tag, offered, err)
		}
		got := callAPI(server.Server, http.MethodPost, "/api/directory/units/"+unitID+"/actions/upgrade", map[string]any{"version": tag})
		if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.version_not_offered" {
			t.Fatalf("%q: %d %s", tag, got.Code, got.Body.String())
		}
		if server.versionOf(t, unitID) != "16.4" || server.updateOrders(t) != 0 {
			t.Fatalf("%q wrote or sent", tag)
		}
	}
}

// failingSender : l'ordre ne part pas, rien n'est écrit.
type failingSender struct{}

func (failingSender) SendAndAwait(context.Context, action.ServiceOrder, time.Duration) (action.Result, error) {
	return action.Result{}, action.ErrMachineOffline
}

func (failingSender) SendForService(context.Context, action.ServiceOrder) (action.Run, error) {
	return action.Run{}, action.ErrMachineOffline
}

// unitGap rend l'état de l'unité dans l'écart de l'annuaire, et la raison
// de son seul conteneur ; vide si l'unité n'y est pas.
func unitGap(t *testing.T, server *testServer, unitID string) (state, reason string) {
	t.Helper()
	var gaps struct {
		Services []struct {
			Units []struct {
				UnitID     string `json:"unit_id"`
				State      string `json:"state"`
				Containers []struct {
					Reason string `json:"reason"`
				} `json:"containers"`
			} `json:"units"`
		} `json:"services"`
	}
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/gaps", nil), &gaps)
	for _, service := range gaps.Services {
		for _, unit := range service.Units {
			if unit.UnitID == unitID {
				if len(unit.Containers) == 1 {
					reason = unit.Containers[0].Reason
				}
				return unit.State, reason
			}
		}
	}
	return "", ""
}

// L'ordre est écrit avec la nouvelle version, puis il n'arrive jamais (aucun
// flux pour le porter) : le run finit en échec, la version aussi, et l'annuaire
// retrouve l'image d'avant (R-D2-2). Rien ne reste divergent.
func TestUpgrade_AnUndeliveredOrderPutsTheVersionBack(t *testing.T) {
	server := newTestServer(t)
	serviceID, unitID, _ := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	logger := slog.New(slog.DiscardHandler)
	mute := action.New(server.db, server.machines, logger)
	mute.SetKey(testServerKey(t))
	broken := deploy.New(server.db, server.directory, server.machines, server.db, server.db, mute, logger)

	run, err := broken.Upgrade(context.Background(), unitID, "16.5")

	if err != nil || run.State != action.StateFailed || run.Reason != action.ReasonUndelivered {
		t.Fatalf("upgrade: %+v %v", run, err)
	}
	if got := server.versionOf(t, unitID); got != "16.4" {
		t.Fatalf("declared version %q: the images must come back", got)
	}
	releases, err := server.db.ListServiceReleases(context.Background(), serviceID)
	if err != nil || len(releases) < 2 || releases[0].RunID != run.ID || releases[0].State != deploy.ReleaseFailed {
		t.Fatalf("releases %+v %v", releases, err)
	}
	if state, _ := unitGap(t, server, unitID); state == string(directory.GapDiverged) {
		t.Fatal("the unit reads diverged: the version stayed written")
	}
}

// L'envoi refusé avant l'écriture du run (la machine tombe entre le plan et
// le verrou) : le verrou n'est pas pris, la version n'est pas écrite, aucun
// écart, aucun ordre.
func TestUpgrade_ARefusalBeforeTheRunLeavesTheVersion(t *testing.T) {
	server := newTestServer(t)
	_, unitID, _ := upgradeSetup(t, server, "observe,docker.deploy,docker.update")
	broken := deploy.New(server.db, server.directory, server.machines, server.db, server.db, failingSender{}, slog.New(slog.DiscardHandler))

	if _, err := broken.Upgrade(context.Background(), unitID, "16.5"); !errors.Is(err, action.ErrMachineOffline) {
		t.Fatalf("upgrade: %v", err)
	}
	if got := server.versionOf(t, unitID); got != "16.4" {
		t.Fatalf("declared version %q", got)
	}
	if state, _ := unitGap(t, server, unitID); state == string(directory.GapDiverged) {
		t.Fatal("the unit reads diverged: the version was written")
	}
	if server.updateOrders(t) != 0 {
		t.Fatal("an order left")
	}
}
