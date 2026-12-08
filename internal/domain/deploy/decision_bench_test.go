package deploy_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc des commandes d'avant et de premier démarrage. Il
// branche la base, l'annuaire, la machine, l'action et le déploiement comme
// cmd/kagu/components.go : ce que l'ordre porte se lit dans le run, ce que
// le service devient dans la base. Ses noms (decision…) ne croisent ni le
// banc de T06-16 (release…, operator()), ni celui de T06-18 (net…,
// asLucas), ni celui de T06-19 (revert…, asRevertOperator).

const decisionMachineID = "44444444-5555-4666-8777-888888888888"

// decisionPusher tient lieu du flux de l'agent.
type decisionPusher struct {
	sent []agentwire.Command
}

func (p *decisionPusher) Command(_ string, command agentwire.Command) error {
	p.sent = append(p.sent, command)
	return nil
}

type decisionBench struct {
	db        *store.DB
	machines  *machine.Service
	session   *machine.Session
	directory *directory.Directory
	actions   *action.Service
	deployer  *deploy.Service
	pusher    *decisionPusher
	now       time.Time
}

func newDecisionBench(t *testing.T) *decisionBench {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	b := &decisionBench{db: storetest.Open(t), now: time.Now().UTC().Truncate(time.Second), pusher: &decisionPusher{}}
	clock := func() time.Time { return b.now }

	b.machines = machine.New(b.db, machine.NewSessions(), logger)
	b.machines.SetClock(clock)
	enrolled := storetest.EnrollMachine(t, b.machines, decisionMachineID, "vps-lyon-1")
	session, err := b.machines.Connect(ctx, enrolled, "192.0.2.4", "v0.0.1", "observe,docker.deploy,docker.update", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.session = session
	t.Cleanup(func() { b.machines.Disconnect(b.session) })
	storetest.AnnounceKinds(t, b.machines, enrolled.Agent.ID)
	if err := b.machines.NoteRootDir(ctx, session.AgentID, "/srv/apps"); err != nil {
		t.Fatal(err)
	}
	// L'agent sait juger la santé et revenir : le filet part (T06-18).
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
	b.actions.SetCommander(b.pusher)
	b.deployer = deploy.New(b.db, b.directory, b.machines, b.db, b.db, b.db, b.actions, logger)
	b.deployer.SetAuditor(journal)
	b.actions.SetServiceUpdates(b.deployer)
	b.actions.SetServiceLives(b.deployer)
	return b
}

// nextcloudDefinition : un service rangé de la machine du banc, app (un
// port, un dossier de données) et db.
func (b *decisionBench) nextcloudDefinition(t *testing.T) directory.ServiceDefinition {
	t.Helper()
	project, err := b.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	return directory.ServiceDefinition{
		MachineID: decisionMachineID, Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud", EnvironmentID: project.Environments[0].ID,
		Units: []directory.UnitDefinition{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}, DataMounts: []directory.DataMount{{Name: "data", Path: "/var/www/html"}}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	}
}

func (b *decisionBench) create(t *testing.T, definition directory.ServiceDefinition) directory.Service {
	t.Helper()
	created, err := b.directory.CreateService(asDecisionOperator(), definition)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func asDecisionOperator() context.Context {
	return audit.WithActor(context.Background(), audit.Operator("lucas"))
}

// report fait parler l'agent : le résultat d'un run, avec l'empreinte de
// chaque unité (une version se reprend par elles, R-D2-3). Comme l'agent, il
// dit avoir lancé les commandes d'avant que l'ordre porte.
func (b *decisionBench) report(t *testing.T, run action.Run, state agentwire.ActionState, reason string) {
	t.Helper()
	_, carried := orderField(t, run, "pre_deploy")
	b.reportRan(t, run, state, reason, carried)
}

// reportRan fait comme report, en disant si les commandes d'avant ont été
// lancées.
func (b *decisionBench) reportRan(t *testing.T, run action.Run, state agentwire.ActionState, reason string, preDeployRan bool) {
	t.Helper()
	deployed := &agentwire.DeployReport{
		ImageDigests: agentwire.ImageDigests{"app": "sha256:" + strings.Repeat("a", 64), "db": "sha256:" + strings.Repeat("b", 64)},
		PreDeployRan: preDeployRan,
	}
	result := agentwire.ActionResult{RunID: run.ID, State: state, Reason: reason, Deploy: deployed}
	if err := b.actions.Record(context.Background(), decisionMachineID, agentwire.ActionReport{Results: []agentwire.ActionResult{result}}); err != nil {
		t.Fatal(err)
	}
}

func (b *decisionBench) revert(t *testing.T, serviceID string, number int) action.Run {
	t.Helper()
	run, err := b.deployer.Revert(asDecisionOperator(), serviceID, number)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// releasesOf rend les versions du service, la plus récente d'abord.
func (b *decisionBench) releasesOf(t *testing.T, serviceID string) []deploy.Release {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	return releases
}

func (b *decisionBench) deployed(t *testing.T, serviceID string, state agentwire.ActionState, reason string) action.Run {
	t.Helper()
	run, err := b.deployer.Deploy(asDecisionOperator(), serviceID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run, state, reason)
	return run
}

func (b *decisionBench) redeployed(t *testing.T, serviceID string, state agentwire.ActionState, reason string) action.Run {
	t.Helper()
	run, err := b.deployer.Redeploy(asDecisionOperator(), serviceID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run, state, reason)
	return run
}

// service relit le service dans la base.
func (b *decisionBench) service(t *testing.T, serviceID string) directory.Service {
	t.Helper()
	found, err := b.db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// setAppVersion change la version d'app, sans déployer.
func (b *decisionBench) setAppVersion(t *testing.T, serviceID, version string) {
	t.Helper()
	definition := b.service(t, serviceID).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Version = version
		}
	}
	if _, err := b.directory.UpdateService(asDecisionOperator(), serviceID, definition); err != nil {
		t.Fatal(err)
	}
}

func appVersionOf(service directory.Service) string {
	for _, unit := range service.Units {
		if unit.Name == "app" {
			return unit.Version
		}
	}
	return ""
}

// orderField lit un champ des paramètres d'un ordre, tel qu'il part : le
// JSON signé, pas un type.
func orderField(t *testing.T, run action.Run, key string) (any, bool) {
	t.Helper()
	fields := map[string]any{}
	if err := json.Unmarshal(run.Params, &fields); err != nil {
		t.Fatalf("params of %s: %v", run.ID, err)
	}
	value, found := fields[key]
	return value, found
}

// sentSince compte les ordres poussés à l'agent depuis ce rang.
func (b *decisionBench) sentSince(from int) int {
	count := 0
	for _, command := range b.pusher.sent[from:] {
		if command.Order != nil {
			count++
		}
	}
	return count
}
