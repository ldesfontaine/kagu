package deploy_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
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
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc du filet sur tout redéploiement. Il branche la base, l'annuaire,
// la machine, l'action, le déploiement et les sondes comme
// cmd/kagu/components.go : ce que la version, la déclaration et la vie
// deviennent se lit dans la base, jamais dans un faux. Ses noms (net…) ne
// croisent pas ceux du banc des versions (release…).

const netMachineID = "22222222-3333-4444-8555-666666666666"

// netPusher tient lieu du flux de l'agent : il prend tout ce qui part.
type netPusher struct {
	sent []agentwire.Command
}

func (p *netPusher) Command(_ string, command agentwire.Command) error {
	p.sent = append(p.sent, command)
	return nil
}

type netBench struct {
	state     *os.Root
	db        *store.DB
	machines  *machine.Service
	session   *machine.Session
	directory *directory.Directory
	actions   *action.Service
	deployer  *deploy.Service
	probes    *probe.Service
	now       time.Time
	service   directory.Service
}

func newNetBench(t *testing.T) *netBench {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	b := &netBench{now: time.Now().UTC().Truncate(time.Second)}
	b.state, b.db = storetest.OpenWithStateDir(t)
	clock := func() time.Time { return b.now }

	b.machines = machine.New(b.db, machine.NewSessions(), logger)
	b.machines.SetClock(clock)
	enrolled := storetest.EnrollMachine(t, b.machines, netMachineID, "vps-lyon-1")
	session, err := b.machines.Connect(ctx, enrolled, "192.0.2.2", "v0.0.1", "observe,docker.deploy,docker.update", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.session = session
	t.Cleanup(func() { b.machines.Disconnect(b.session) })
	storetest.AnnounceKinds(t, b.machines, enrolled.Agent.ID)
	if err := b.machines.NoteRootDir(ctx, session.AgentID, "/srv/apps"); err != nil {
		t.Fatal(err)
	}
	// L'agent sait revenir seul à la version d'avant d'un service : sans cela,
	// aucun filet ne part (CanRollBackService).
	if err := b.machines.NoteServiceRollbackVersion(ctx, session.AgentID, "1"); err != nil {
		t.Fatal(err)
	}

	journal := audit.New(b.db, logger)
	b.directory = directory.New(b.db, logger)
	b.directory.SetAuditor(journal)
	b.actions = action.New(b.db, b.machines, logger)
	b.actions.SetClock(clock)
	b.actions.SetAuditor(journal)
	b.actions.SetKey(action.GenerateKey())
	b.actions.SetCommander(&netPusher{})
	b.deployer = deploy.New(b.db, b.directory, b.machines, b.db, b.db, b.db, b.actions, logger)
	b.actions.SetServiceUpdates(b.deployer)
	b.actions.SetServiceLives(b.deployer)
	b.probes = probe.New(b.db, logger)
	b.probes.SetClock(clock)
	b.probes.SetAuditor(journal)

	project, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	b.service, err = b.directory.CreateService(asLucas(), directory.ServiceDefinition{
		MachineID: netMachineID, Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud", EnvironmentID: project.Environments[0].ID,
		Units: []directory.UnitDefinition{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func asLucas() context.Context {
	return audit.WithActor(context.Background(), audit.Operator("lucas"))
}

// report fait parler l'agent : le résultat d'un run, comme le signal le porte.
func (b *netBench) report(t *testing.T, runID string, state agentwire.ActionState, reason string) {
	t.Helper()
	reportRun(t, b.actions, netMachineID, runID, state, reason, nil)
}

// deployed : le premier « Déployer », réussi. Le service a sa version active.
func (b *netBench) deployed(t *testing.T) action.Run {
	t.Helper()
	run, err := b.deployer.Deploy(asLucas(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, agentwire.ActionSucceeded, "")
	return run
}

// redeploying : un « Redéployer » que l'agent a accepté ; sa fenêtre de santé
// est ouverte, aucun verdict n'est encore rapporté.
func (b *netBench) redeploying(t *testing.T) action.Run {
	t.Helper()
	run, err := b.deployer.Redeploy(asLucas(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, agentwire.ActionAccepted, "")
	return run
}

// changeDeclaration change la déclaration sans déployer : la version de app,
// un port de plus, une unité de plus. C'est ce que le retour doit défaire.
func (b *netBench) changeDeclaration(t *testing.T) {
	t.Helper()
	definition := b.declaration(t).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Version = "30.0.1"
			definition.Units[index].Ports = append(definition.Units[index].Ports, "8443:443")
		}
	}
	definition.Units = append(definition.Units, directory.UnitDefinition{Name: "cache", Image: "redis", Version: "7.2"})
	if _, err := b.directory.UpdateService(asLucas(), b.service.ID, definition); err != nil {
		t.Fatal(err)
	}
}

// declaration relit le service dans la base.
func (b *netBench) declaration(t *testing.T) directory.Service {
	t.Helper()
	found, err := b.db.GetDeclaredService(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// definitionText : la déclaration éditable, écrite en JSON pour la comparer
// d'un bloc (les unités gardées gardent leur identifiant).
func definitionText(t *testing.T, service directory.Service) string {
	t.Helper()
	encoded, err := json.Marshal(service.Definition())
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// runsOfKind rend les runs de ce genre qui visent le service, le plus récent
// d'abord.
func (b *netBench) runsOfKind(t *testing.T, kind agentwire.Kind) []action.Run {
	t.Helper()
	runs, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var found []action.Run
	for _, run := range runs {
		if run.Kind == kind && run.ServiceID == b.service.ID {
			found = append(found, run)
		}
	}
	return found
}

// safetyOf lit le filet que porte un ordre de déploiement ; nil : aucun.
func safetyOf(t *testing.T, run action.Run) *agentwire.ServiceRollback {
	t.Helper()
	var params agentwire.DockerParams
	if err := json.Unmarshal(run.Params, &params); err != nil {
		t.Fatalf("params of %s: %v", run.ID, err)
	}
	return params.Rollback
}

// linkedProbe crée une sonde HTTP que la machine du service porte ; serviceID
// vide : elle ne tient à aucun service. Un premier essai la met « En ligne ».
func (b *netBench) linkedProbe(t *testing.T, name, serviceID string) probe.Probe {
	t.Helper()
	created, err := b.probes.Create(context.Background(), probe.Definition{
		Name: name, Kind: probe.KindHTTP, Target: "https://cloud.example.org/" + name,
		MachineID: netMachineID, ServiceID: serviceID,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.probeSays(t, created.ID, probe.OutcomeUp, 1)
	return created
}

// probeSays rapporte times essais de ce résultat pour la sonde, comme la
// machine les envoie.
func (b *netBench) probeSays(t *testing.T, probeID string, outcome probe.Outcome, times int) {
	t.Helper()
	for range times {
		b.now = b.now.Add(time.Second)
		result := probe.Result{ProbeID: probeID, CheckedAt: b.now, Outcome: outcome, DurationMs: 12}
		if outcome != probe.OutcomeUp {
			result.Reason = probe.ReasonStatus
		}
		if err := b.probes.Record(context.Background(), netMachineID, probe.Report{Results: []probe.Result{result}}); err != nil {
			t.Fatal(err)
		}
	}
}

// probeFails fait passer la sonde « Hors ligne » : assez d'échecs de suite
// pour franchir son seuil.
func (b *netBench) probeFails(t *testing.T, probeID string) {
	t.Helper()
	b.probeSays(t, probeID, probe.OutcomeDown, probe.DefaultFailureThreshold)
	found, err := b.db.GetProbe(context.Background(), probeID)
	if err != nil {
		t.Fatal(err)
	}
	if found.Status != probe.StatusDown {
		t.Fatalf("the probe should be down, it is %q", found.Status)
	}
}

// netReleases rend les versions du service, du rang le plus haut au plus bas.
func netReleases(t *testing.T, b *netBench) []deploy.Release {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	return releases
}

// netPendingChanges rend les champs de la déclaration qui diffèrent de
// l'instantané actif : ce que le bandeau compte.
func netPendingChanges(t *testing.T, b *netBench) []directory.Field {
	t.Helper()
	ctx := context.Background()
	pending, err := b.deployer.ReleasePendingChanges(ctx, b.service.ID, netReleases(t, b))
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

// netWireVeto branche les sondes sur le déploiement comme
// cmd/kagu/components.go.
func netWireVeto(t *testing.T, b *netBench) {
	t.Helper()
	b.probes.SetVetoer(b.deployer)
	b.deployer.SetProbes(b.probes)
}

// tcpProbe crée une sonde TCP liée au service, sur la machine du service, vers
// ce « hôte:port » ; un premier essai la met « En ligne ».
func (b *netBench) tcpProbe(t *testing.T, name, target string) probe.Probe {
	t.Helper()
	created, err := b.probes.Create(context.Background(), probe.Definition{
		Name: name, Kind: probe.KindTCP, Target: target, MachineID: netMachineID, ServiceID: b.service.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.probeSays(t, created.ID, probe.OutcomeUp, 1)
	return created
}

// republishApp redéclare le port publié de app, sans déployer.
func (b *netBench) republishApp(t *testing.T, ports ...string) {
	t.Helper()
	definition := b.declaration(t).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Ports = ports
		}
	}
	if _, err := b.directory.UpdateService(asLucas(), b.service.ID, definition); err != nil {
		t.Fatal(err)
	}
}
