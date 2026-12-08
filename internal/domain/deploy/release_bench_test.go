package deploy_test

import (
	"context"
	"log/slog"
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

const releaseMachineID = "11111111-2222-4333-8444-555555555555"

// releasePusher tient lieu du flux de l'agent : il garde ce qui part, ou
// refuse de le porter (un ordre écrit puis jamais livré).
type releasePusher struct {
	refuse error
	sent   []agentwire.Command
}

func (p *releasePusher) Command(_ string, command agentwire.Command) error {
	if p.refuse != nil {
		return p.refuse
	}
	p.sent = append(p.sent, command)
	return nil
}

// releaseBench branche la base, l'annuaire, la machine, l'action et le
// déploiement comme serve le fait (cmd/kagu/components.go) : ce qu'une
// version devient se lit dans la base, jamais dans un faux.
type releaseBench struct {
	db        *store.DB
	machines  *machine.Service
	session   *machine.Session
	directory *directory.Directory
	actions   *action.Service
	deployer  *deploy.Service
	pusher    *releasePusher
	now       time.Time
	service   directory.Service
}

// releaseOptions : ce qui distingue un banc d'un autre.
type releaseOptions struct {
	rights string
	// Vrai : l'agent n'annonce pas docker.deploy@2 (R-D1-5).
	tooOld bool
	// Vrai : le service n'est rangé dans aucun projet.
	unplaced bool
}

func newReleaseBench(t *testing.T, options releaseOptions) *releaseBench {
	t.Helper()
	if options.rights == "" {
		options.rights = "observe,docker.deploy,docker.update"
	}
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	b := &releaseBench{db: storetest.Open(t), now: time.Now().UTC().Truncate(time.Second), pusher: &releasePusher{}}
	clock := func() time.Time { return b.now }

	b.machines = machine.New(b.db, machine.NewSessions(), logger)
	b.machines.SetClock(clock)
	enrolled := storetest.EnrollMachine(t, b.machines, releaseMachineID, "vps-paris-1")
	session, err := b.machines.Connect(ctx, enrolled, "192.0.2.1", "v0.0.1", options.rights, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.session = session
	t.Cleanup(func() { b.machines.Disconnect(b.session) })
	if !options.tooOld {
		storetest.AnnounceKinds(t, b.machines, enrolled.Agent.ID)
	}
	if err := b.machines.NoteRootDir(ctx, session.AgentID, "/srv/apps"); err != nil {
		t.Fatal(err)
	}
	// Un agent d'aujourd'hui sait revenir seul : un redéploiement qui a une
	// version active part avec son filet (R-D2-4).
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
	b.actions.SetServiceUpdates(b.deployer)
	b.actions.SetServiceLives(b.deployer)

	b.service = b.declare(t, "nextcloud", !options.unplaced)
	return b
}

// declare crée un service de la machine du banc : app (un port, un dossier
// de données) et db ; placed le range dans un projet à lui.
func (b *releaseBench) declare(t *testing.T, name string, placed bool) directory.Service {
	t.Helper()
	definition := directory.ServiceDefinition{
		MachineID: releaseMachineID, Name: name, Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: name,
		Units: []directory.UnitDefinition{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}, DataMounts: []directory.DataMount{{Name: "data", Path: "/var/www/html"}}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	}
	if placed {
		project, err := b.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "cloud-" + name})
		if err != nil {
			t.Fatal(err)
		}
		definition.EnvironmentID = project.Environments[0].ID
	}
	created, err := b.directory.CreateService(operator(), definition)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func operator() context.Context {
	return audit.WithActor(context.Background(), audit.Operator("lucas"))
}

// report fait parler l'agent : le résultat d'un run, comme le signal le porte.
func (b *releaseBench) report(t *testing.T, runID string, state agentwire.ActionState, reason string) {
	t.Helper()
	reportRun(t, b.actions, releaseMachineID, runID, state, reason, nil)
}

// deployed : le premier « Déployer », réussi.
func (b *releaseBench) deployed(t *testing.T) action.Run {
	t.Helper()
	run, err := b.deployer.Deploy(operator(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, agentwire.ActionSucceeded, "")
	return run
}

// redeploy : un « Redéployer », dont l'agent rapporte ce résultat.
func (b *releaseBench) redeploy(t *testing.T, state agentwire.ActionState, reason string) action.Run {
	t.Helper()
	run, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, state, reason)
	return run
}

// offline coupe le flux de l'agent : la machine passe hors ligne.
func (b *releaseBench) offline() {
	b.machines.Disconnect(b.session)
}

// setVersion change la version déclarée d'une unité, par l'annuaire.
func (b *releaseBench) setVersion(t *testing.T, unitName, version string) {
	t.Helper()
	current, err := b.db.GetDeclaredService(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	definition := current.Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == unitName {
			definition.Units[index].Version = version
		}
	}
	if _, err := b.directory.UpdateService(operator(), b.service.ID, definition); err != nil {
		t.Fatal(err)
	}
}

func (b *releaseBench) composeNow(t *testing.T) string {
	t.Helper()
	plan, err := b.deployer.Plan(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	return plan.Compose
}

// runs rend les runs de la base, le plus récent d'abord.
func (b *releaseBench) runs(t *testing.T) []action.Run {
	t.Helper()
	runs, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// releaseLine : ce que les tests lisent d'une version, dans les mots de D2 §5.
type releaseLine struct {
	Number        int
	State         string
	Snapshot      string
	ComposeSHA256 string
	JudgedBy      string
	Reason        string
	RunID         string
	ActorKind     string
	ActorName     string
}

// releasesOf rend les versions du service, du rang le plus haut au plus bas,
// par la lecture de GET …/releases.
func releasesOf(t *testing.T, b *releaseBench, serviceID string) []releaseLine {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	lines := make([]releaseLine, 0, len(releases))
	for _, release := range releases {
		lines = append(lines, releaseLine{
			Number: release.Number, State: string(release.State), Snapshot: string(release.Snapshot),
			ComposeSHA256: release.ComposeSHA256, JudgedBy: release.JudgedBy, Reason: release.Reason, RunID: release.RunID,
			ActorKind: release.ActorKind, ActorName: release.ActorName,
		})
	}
	return lines
}

// releaseStateOf : l'état que le run fini donne à sa version, faux pour un
// run qui ne la clôt pas.
func releaseStateOf(t *testing.T, run action.Run) (string, bool) {
	t.Helper()
	state, settles := deploy.ReleaseStateOf(run)
	return string(state), settles
}

func releaseStates(t *testing.T) []string {
	t.Helper()
	var states []string
	for _, state := range deploy.ReleaseStates() {
		states = append(states, string(state))
	}
	return states
}

// dropOnWrite : les rangs que l'écriture d'une version de plus (pending, au
// rang suivant) efface, sur ces versions existantes.
func dropOnWrite(t *testing.T, lines []releaseLine) []int {
	t.Helper()
	releases := []deploy.Release{{Number: len(lines) + 1, State: deploy.ReleasePending}}
	for _, line := range lines {
		releases = append(releases, deploy.Release{Number: line.Number, State: deploy.ReleaseState(line.State)})
	}
	return deploy.ReleasesToDrop(releases)
}

// pendingFields : les champs de la déclaration d'aujourd'hui qui diffèrent de
// l'instantané pris sur deployed.
func pendingFields(t *testing.T, deployed, today directory.Service) []string {
	t.Helper()
	snapshot, err := deploy.SnapshotOf(deployed.Definition(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := deploy.PendingChanges(snapshot, today)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, field := range fields {
		names = append(names, field.Name)
	}
	return names
}
