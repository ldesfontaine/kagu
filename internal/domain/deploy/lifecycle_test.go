package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/view/status"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const purgeMachineID = "11111111-2222-4333-8444-555555555555"

var purgeNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// purgeBench : la vraie base, l'annuaire avec son journal, et le composant
// de déploiement qui envoie par un faux expéditeur. Le service nextcloud est
// rangé dans cloud/production, pris en main, puis retiré ; une sonde et un
// composant de page de statut le visent (RESTRICT, 001_schema.sql:390, :566).
type purgeBench struct {
	db        *store.DB
	directory *directory.Directory
	deploy    *deploy.Service
	sender    *fakeSender
	service   directory.Service
	projectID string
	// L'agent de la machine : un run écrit en base porte son rang.
	agentID string
}

func newPurgeBench(t *testing.T) *purgeBench {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	db := storetest.Open(t)
	machines := machine.New(db, machine.NewSessions(), logger)
	machines.SetClock(func() time.Time { return purgeNow })
	storetest.EnsureLocalMachine(t, machines)
	storetest.EnrollMachine(t, machines, purgeMachineID, "vps-paris-1")
	enrolled, err := machines.Get(ctx, purgeMachineID)
	if err != nil {
		t.Fatal(err)
	}
	declared := directory.New(db, logger)
	declared.SetClock(func() time.Time { return purgeNow })
	declared.SetAuditor(audit.New(db, logger))

	project, err := declared.CreateProject(ctx, directory.ProjectDefinition{Name: "cloud", Title: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	main, found := project.Main()
	if !found {
		t.Fatal("project without its main environment")
	}
	created, err := declared.CreateService(ctx, directory.ServiceDefinition{
		MachineID: purgeMachineID, Name: "nextcloud", Title: "Nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud", EnvironmentID: main.ID,
		Units: []directory.UnitDefinition{{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := declared.ManageService(ctx, created.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if err := declared.SetServiceLife(ctx, created.ID, directory.LifeRemoved); err != nil {
		t.Fatal(err)
	}
	storetest.InsertProbe(t, db, "prb_00000000000000c1", probe.Definition{
		Name: "nextcloud", Kind: probe.KindHTTP, Target: "https://cloud.example.org", MachineID: purgeMachineID, ServiceID: created.ID,
	}, purgeNow)
	if err := db.InsertComponent(ctx, status.Component{
		ID: "cmp_00000000000000c1", ProjectID: project.ID, Name: "Cloud", CreatedAt: purgeNow,
		Members: []status.Member{{Kind: status.KindService, ID: created.ID}},
	}); err != nil {
		t.Fatal(err)
	}
	service, err := db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	machineStatus := activeMachine("observe,docker.deploy,docker.update")
	return &purgeBench{
		db: db, directory: declared, sender: sender, service: service, projectID: project.ID, agentID: enrolled.Agent.ID,
		deploy: deploy.New(db, declared, fakeMachines{status: machineStatus}, db, nil, db, sender, logger),
	}
}

// recordFinished écrit en base le run envoyé par le faux expéditeur, puis
// sa fin telle que l'agent la rapporte : le plan relit le dernier ordre du
// service dans la base, comme en marche.
func (b *purgeBench) recordFinished(t *testing.T, run action.Run, state action.State, reason string) action.Run {
	t.Helper()
	ctx := context.Background()
	run.AgentID, run.State, run.RequestedAt, run.NotAfter = b.agentID, action.StateSent, purgeNow, purgeNow.Add(time.Hour)
	if _, err := b.db.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.db.ApplyRunResult(ctx, purgeMachineID, action.Result{RunID: run.ID, State: state, Reason: reason}, purgeNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return finished(run, state, reason)
}

// finished rend le run envoyé tel que l'agent le rapporte.
func finished(run action.Run, state action.State, reason string) action.Run {
	run.State, run.Reason, run.FinishedAt = state, reason, purgeNow.Add(time.Minute)
	return run
}

// assertServiceOrder vérifie qu'un ordre parti vise le service par son
// dossier et son projet (R-D1-7), et ne porte rien d'autre.
func assertServiceOrder(t *testing.T, order action.ServiceOrder, kind agentwire.Kind, service directory.Service) {
	t.Helper()
	if order.Kind != kind || order.ServiceID != service.ID || order.MachineID != service.MachineID || order.Secret != nil {
		t.Errorf("order %s for %s on %s (secret %v), want %s", order.Kind, order.ServiceID, order.MachineID, order.Secret != nil, kind)
	}
	var params map[string]string
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatalf("params %s: %v", order.Params, err)
	}
	want := map[string]string{"service_id": service.ID, "project": service.ComposeProject, "folder": service.Folder}
	if len(params) != len(want) {
		t.Errorf("params %v, want %v", params, want)
	}
	for field, value := range want {
		if params[field] != value {
			t.Errorf("%s = %q, want %q", field, params[field], value)
		}
	}
}

// R-D1-8, R-VIE-6 : purger un service retiré envoie docker.purge ; la
// déclaration ne part qu'au rapport de l'agent (le dossier effacé), dans une
// transaction qui retire d'abord la sonde et le membre de page de statut.
// Après, une recherche par son identifiant ne le trouve plus, l'audit garde
// sa ligne (nom, machine), et le projet ne retient plus sa suppression
// (R-OBJ-11).
func TestR_D1_8_PurgeErasesTheFolderThenTheDeclaration(t *testing.T) {
	b := newPurgeBench(t)
	ctx := context.Background()
	id := b.service.ID

	run, err := b.deploy.Purge(ctx, id)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(b.sender.sent) != 1 {
		t.Fatalf("orders sent %+v", b.sender.sent)
	}
	assertServiceOrder(t, b.sender.sent[0], agentwire.KindDockerPurge, b.service)
	// L'ordre est parti, l'agent n'a rien dit : la déclaration est là.
	if _, err := b.db.GetDeclaredService(ctx, id); err != nil {
		t.Fatalf("the declaration went before the folder: %v", err)
	}

	if err := b.deploy.SettleServiceLife(ctx, finished(run, action.StateSucceeded, "")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.GetDeclaredService(ctx, id); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("the declaration is still found: %v", err)
	}
	if _, err := b.deploy.Purge(ctx, id); !errors.Is(err, directory.ErrNotFound) {
		t.Errorf("a second purge: %v", err)
	}
	if found, err := b.db.GetProbe(ctx, "prb_00000000000000c1"); err == nil && found.ServiceID == id {
		t.Errorf("the probe still points at the purged service")
	}

	events, err := b.db.ListAuditEvents(ctx, audit.Query{ObjectID: id, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	actions := make([]audit.Action, 0, len(events))
	var purged *audit.Event
	for index, event := range events {
		actions = append(actions, event.Action)
		if event.Action == audit.ServicePurge {
			purged = &events[index]
		}
	}
	if purged == nil {
		t.Fatalf("no %s line, only %v", audit.ServicePurge, actions)
	}
	if purged.ObjectName != "nextcloud" || purged.Details["machine_id"] != purgeMachineID {
		t.Errorf("purge line %+v", purged)
	}
	// Les lignes d'avant restent : l'audit ne suit pas la déclaration.
	if !slices.Contains(actions, audit.ServiceCreate) || !slices.Contains(actions, audit.ServiceManage) {
		t.Errorf("earlier lines lost: %v", actions)
	}

	plan, err := b.directory.DeleteProjectPlan(ctx, b.projectID)
	if err != nil || plan.IsBlocked() {
		t.Errorf("a purged service still holds its project: %+v %v", plan, err)
	}
}

// R-D1-8 : un effacement en échec sur la machine (ou un ordre qui n'arrive
// jamais) laisse la déclaration en « retiré » ; rien n'en est retiré, ni la
// sonde ni le membre de page de statut. La raison reste celle du run.
func TestR_D1_8_AFailedEraseKeepsTheServiceRemoved(t *testing.T) {
	ends := []struct {
		state  action.State
		reason string
	}{
		{action.StateFailed, agentwire.ReasonPathUnwritable},
		{action.StateRefused, agentwire.ReasonPathOutsideRight},
		{action.StateFailed, action.ReasonTimeout},
		{action.StateExpired, ""},
	}
	for _, end := range ends {
		t.Run(string(end.state)+" "+end.reason, func(t *testing.T) {
			b := newPurgeBench(t)
			ctx := context.Background()
			run, err := b.deploy.Purge(ctx, b.service.ID)
			if err != nil {
				t.Fatalf("purge: %v", err)
			}
			if err := b.deploy.SettleServiceLife(ctx, b.recordFinished(t, run, end.state, end.reason)); err != nil {
				t.Fatal(err)
			}
			kept, err := b.db.GetDeclaredService(ctx, b.service.ID)
			if err != nil || kept.Life != directory.LifeRemoved || kept.Mode != directory.ModeManaged {
				t.Fatalf("after a failed erase: %+v %v", kept, err)
			}
			// La raison se lit sous le dernier ordre du plan : celui de la purge.
			deployPlan, err := b.deploy.Plan(ctx, b.service.ID)
			if err != nil {
				t.Fatal(err)
			}
			last := deployPlan.LastRun
			if last == nil || last.Kind != agentwire.KindDockerPurge || last.State != end.state || last.Reason != end.reason {
				t.Errorf("the plan does not show the failed purge: %+v", last)
			}
			if found, err := b.db.GetProbe(ctx, "prb_00000000000000c1"); err != nil || found.ServiceID != b.service.ID {
				t.Errorf("the probe was detached before the folder went: %+v %v", found, err)
			}
			plan, err := b.directory.DeleteServicePlan(ctx, b.service.ID)
			if err != nil || !planNames(plan, deletion.KindMembers) {
				t.Errorf("the status page member was removed before the folder went: %+v %v", plan, err)
			}
		})
	}
}

// planNames dit si le plan nomme ou compte ce genre.
func planNames(plan deletion.Plan, kind deletion.Kind) bool {
	for _, blocker := range plan.Blockers {
		if blocker.Kind == kind && len(blocker.Objects) > 0 {
			return true
		}
	}
	for _, count := range append(slices.Clone(plan.Removes), plan.Detaches...) {
		if count.Kind == kind && count.Count > 0 {
			return true
		}
	}
	return false
}

// R-D5-15 : le dialogue de purge du proxy dit sa contrepartie, la place du
// proxy qui se rend ; celui d'un service ordinaire ne la nomme pas.
func TestR_D5_15_ThePurgePlanOfTheProxyNamesItsSeat(t *testing.T) {
	b := newPurgeBench(t)
	ctx := context.Background()
	plan, err := b.directory.DeleteServicePlan(ctx, b.service.ID)
	if err != nil || planNames(plan, deletion.KindProxySeat) {
		t.Fatalf("an ordinary service names the proxy seat: %+v %v", plan, err)
	}
	base, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: directory.BaseProjectName, Title: "Socle"})
	if err != nil {
		t.Fatal(err)
	}
	main, _ := base.Main()
	proxy, err := b.directory.CreateService(ctx, directory.ServiceDefinition{
		MachineID: purgeMachineID, Name: "proxy", Title: "Proxy", Nature: directory.NatureInfra, Provides: []directory.Capability{directory.CapabilityProxy},
		Origin: directory.OriginCompose, ComposeProject: "socle_proxy", EnvironmentID: main.ID,
		Units: []directory.UnitDefinition{{Name: "proxy", Image: "traefik", Version: "v3.5.3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.ManageService(ctx, proxy.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if err := b.directory.SetServiceLife(ctx, proxy.ID, directory.LifeRemoved); err != nil {
		t.Fatal(err)
	}
	if plan, err := b.directory.DeleteServicePlan(ctx, proxy.ID); err != nil || !planNames(plan, deletion.KindProxySeat) {
		t.Fatalf("the proxy purge plan does not name its seat: %+v %v", plan, err)
	}
}

// Le dialogue « Purger » liste, avant qu'on tape le nom, la sonde qui se
// détache et le membre de page de statut qui part avec le service (D1
// « Purger, dans l'ordre ») ; rien ne retient la purge d'un service retiré.
// Après la purge, la sonde reste, détachée et en pause, avec son historique :
// on n'efface jamais une sonde à la place de la personne (ARB-50 Q1).
func TestR_D1_8_ThePurgePlanListsProbesAndStatusMembers(t *testing.T) {
	b := newPurgeBench(t)
	ctx := context.Background()
	plan, err := b.directory.DeleteServicePlan(ctx, b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.IsBlocked() {
		t.Errorf("the purge plan is blocked: %+v", plan)
	}
	for _, kind := range []deletion.Kind{deletion.KindProbes, deletion.KindMembers} {
		if !planNames(plan, kind) {
			t.Errorf("the plan does not list %s: %+v", kind, plan)
		}
	}

	run, err := b.deploy.Purge(ctx, b.service.ID)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if err := b.deploy.SettleServiceLife(ctx, finished(run, action.StateSucceeded, "")); err != nil {
		t.Fatal(err)
	}
	kept, err := b.db.GetProbe(ctx, "prb_00000000000000c1")
	if err != nil {
		t.Fatalf("the probe was erased with the service: %v", err)
	}
	if kept.ServiceID != "" || kept.Status != probe.StatusPaused {
		t.Errorf("after the purge, the probe is %q on %q, want paused and detached", kept.Status, kept.ServiceID)
	}
}

// R-D1-8 : purger se fait depuis « retiré » seulement. Dans tout autre état,
// et pour un service observé, rien ne part.
func TestR_D1_8_PurgeOnlyFromRemoved(t *testing.T) {
	for _, life := range []directory.Life{
		directory.LifeDeclared, directory.LifeRunning, directory.LifeFailed, directory.LifeStopped,
		directory.LifeRolledBack, directory.LifeAwaitingDecision,
	} {
		t.Run(string(life), func(t *testing.T) {
			service := nextcloud()
			service.Life = life
			gestures, _, sender := folderBench(service, agentwire.AnnouncedKinds())
			if _, err := gestures.Purge(context.Background(), serviceID); !errors.Is(err, deploy.ErrNotRemoved) {
				t.Errorf("purge from %s: %v", life, err)
			}
			if len(sender.sent) != 0 {
				t.Errorf("orders sent %+v", sender.sent)
			}
		})
	}
	t.Run("observed", func(t *testing.T) {
		gestures, _, sender := folderBench(wordpress(), agentwire.AnnouncedKinds())
		_, err := gestures.Purge(context.Background(), serviceID)
		if _, keyed := refusal.KeyOf(err); !keyed || len(sender.sent) != 0 {
			t.Errorf("an observed service was purged, or refused without a key: %v %+v", err, sender.sent)
		}
	})
}

// R-VIE-6 : arrêter, relancer et retirer envoient chacun leur ordre, avec le
// service, son projet et son dossier (R-D1-7). Retirer ne touche pas la
// déclaration : la vie suit le rapport de l'agent.
func TestR_VIE_6_GesturesSendTheirOrderWithTheFolder(t *testing.T) {
	cases := []struct {
		life    directory.Life
		kind    agentwire.Kind
		gesture func(*deploy.Service, context.Context, string) (action.Run, error)
	}{
		{directory.LifeRunning, agentwire.KindDockerStop, (*deploy.Service).Stop},
		{directory.LifeStopped, agentwire.KindDockerStart, (*deploy.Service).Start},
		{directory.LifeRunning, agentwire.KindDockerRemove, (*deploy.Service).Remove},
		{directory.LifeStopped, agentwire.KindDockerRemove, (*deploy.Service).Remove},
		{directory.LifeRemoved, agentwire.KindDockerPurge, (*deploy.Service).Purge},
	}
	for _, c := range cases {
		t.Run(string(c.kind)+" from "+string(c.life), func(t *testing.T) {
			service := nextcloud()
			service.Life = c.life
			gestures, declarations, sender := folderBench(service, agentwire.AnnouncedKinds())
			if _, err := c.gesture(gestures, context.Background(), serviceID); err != nil {
				t.Fatalf("%s: %v", c.kind, err)
			}
			if len(sender.sent) != 1 {
				t.Fatalf("orders sent %+v", sender.sent)
			}
			assertServiceOrder(t, sender.sent[0], c.kind, service)
			if len(declarations.lives) != 0 || len(declarations.managed) != 0 {
				t.Errorf("the declaration changed before the agent said anything: %v %v", declarations.lives, declarations.managed)
			}
		})
	}
}

// R-D1-1, D1 « Vie du service » : le résultat réussi de chaque ordre pose la
// vie (stopped, running, removed) ; deploy.LifeAfter reste le seul juge.
func TestR_VIE_6_LifeFollowsTheGestures(t *testing.T) {
	cases := []struct {
		kind agentwire.Kind
		life directory.Life
	}{
		{agentwire.KindDockerStop, directory.LifeStopped},
		{agentwire.KindDockerStart, directory.LifeRunning},
		{agentwire.KindDockerRemove, directory.LifeRemoved},
	}
	for _, c := range cases {
		run := action.Run{ID: "run", Kind: c.kind, ServiceID: serviceID, State: action.StateSucceeded}
		if life, settles := deploy.LifeAfter(run); !settles || life != c.life {
			t.Errorf("%s succeeded: %q %v, want %q", c.kind, life, settles, c.life)
		}
	}
	// Un ordre jamais arrivé à l'agent ne dit rien de la machine.
	for _, kind := range []agentwire.Kind{agentwire.KindDockerStop, agentwire.KindDockerStart, agentwire.KindDockerRemove} {
		run := action.Run{ID: "run", Kind: kind, ServiceID: serviceID, State: action.StateExpired}
		if life, settles := deploy.LifeAfter(run); settles {
			t.Errorf("%s expired sets %q", kind, life)
		}
	}
}

// Sécurité : un geste sur un service qu'aucun dossier ne porte (observé, ou
// pris en main mais jamais déployé) ne part pas : aucun ordre ne vise un
// dossier hors de ceux que le serveur a écrits (D1 « serveur compromis »).
func TestR_VIE_6_NoGestureOnAServiceWithoutFolder(t *testing.T) {
	gestures := []struct {
		name    string
		gesture func(*deploy.Service, context.Context, string) (action.Run, error)
	}{
		{"stop", (*deploy.Service).Stop}, {"start", (*deploy.Service).Start},
		{"remove", (*deploy.Service).Remove}, {"purge", (*deploy.Service).Purge},
	}
	declaredOnly := nextcloud()
	declaredOnly.Life = directory.LifeDeclared
	for _, service := range []directory.Service{wordpress(), declaredOnly} {
		for _, g := range gestures {
			t.Run(string(service.Mode)+" "+g.name, func(t *testing.T) {
				bench, _, sender := folderBench(service, agentwire.AnnouncedKinds())
				_, err := g.gesture(bench, context.Background(), serviceID)
				if _, keyed := refusal.KeyOf(err); !keyed || len(sender.sent) != 0 {
					t.Errorf("%s left, or was refused without a key: %v %+v", g.name, err, sender.sent)
				}
			})
		}
	}
}

// Sécurité : l'effacement de la déclaration ne vaut que pour un service
// retiré. Un service qui tourne n'est pas effacé, même appelé directement ;
// sa sonde et son membre de page restent.
func TestR_D1_8_OnlyARemovedDeclarationIsPurged(t *testing.T) {
	b := newPurgeBench(t)
	ctx := context.Background()
	if err := b.directory.SetServiceLife(ctx, b.service.ID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	if err := b.directory.PurgeService(ctx, b.service.ID); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("a running service was purged: %v", err)
	}
	kept, err := b.db.GetDeclaredService(ctx, b.service.ID)
	if err != nil || kept.Life != directory.LifeRunning {
		t.Fatalf("after a refused purge: %+v %v", kept, err)
	}
	if found, err := b.db.GetProbe(ctx, "prb_00000000000000c1"); err != nil || found.ServiceID != b.service.ID {
		t.Errorf("the probe was detached: %+v %v", found, err)
	}
	plan, err := b.directory.DeleteServicePlan(ctx, b.service.ID)
	if err != nil || !plan.IsBlocked() {
		t.Errorf("a running service is no longer held by its probe and component: %+v %v", plan, err)
	}
}

// R-D1-8 : la déclaration partie, la ligne d'audit de la purge garde le
// numéro de la dernière version, lu avant que ses versions partent avec elle.
func TestR_D1_8_ThePurgeAuditKeepsTheLastReleaseNumber(t *testing.T) {
	b := newPurgeBench(t)
	ctx := context.Background()
	id := b.service.ID

	for _, runID := range []string{"run_deploy_1", "run_deploy_2", "run_deploy_3"} {
		run := action.Run{
			ID: runID, Kind: agentwire.KindDockerDeploy, MachineID: purgeMachineID, MachineName: "vps-paris-1",
			AgentID: b.agentID, ServiceID: id, State: action.StateSent, RequestedAt: purgeNow, NotAfter: purgeNow.Add(time.Hour),
		}
		draft := action.ReleaseDraft{Snapshot: json.RawMessage(`{}`), Actor: audit.Actor{Kind: audit.ActorOperator, Name: "lucas"}}
		if _, err := b.db.InsertServiceRun(ctx, run, draft); err != nil {
			t.Fatalf("insert %s: %v", runID, err)
		}
		if _, _, err := b.db.ApplyRunResult(ctx, purgeMachineID, action.Result{RunID: runID, State: action.StateSucceeded}, purgeNow.Add(time.Minute)); err != nil {
			t.Fatalf("settle %s: %v", runID, err)
		}
	}

	run, err := b.deploy.Purge(ctx, id)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if err := b.deploy.SettleServiceLife(ctx, finished(run, action.StateSucceeded, "")); err != nil {
		t.Fatal(err)
	}

	events, err := b.db.ListAuditEvents(ctx, audit.Query{ObjectID: id, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Action == audit.ServicePurge {
			if event.Details["last_release"] != "3" {
				t.Errorf("last_release = %q, want 3 (%+v)", event.Details["last_release"], event.Details)
			}
			return
		}
	}
	t.Fatalf("no %s line", audit.ServicePurge)
}
