package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const adoptMachineID = "11111111-2222-4333-8444-666666666666"

var adoptNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// adoptBench : la vraie base, l'annuaire qui lit les conteneurs de la machine
// (le même câblage que serve), et le composant de déploiement qui envoie par
// un faux expéditeur. Le service wiki, lancé à la main dans /opt/wiki sous le
// projet Compose « wiki », est déclaré et rangé dans cloud/production.
type adoptBench struct {
	db         *store.DB
	directory  *directory.Directory
	containers *container.Tracker
	deploy     *deploy.Service
	sender     *fakeSender
	service    directory.Service
}

func newAdoptBench(t *testing.T) *adoptBench {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	db := storetest.Open(t)
	machines := machine.New(db, machine.NewSessions(), logger)
	machines.SetClock(func() time.Time { return adoptNow })
	storetest.EnsureLocalMachine(t, machines)
	storetest.EnrollMachine(t, machines, adoptMachineID, "vps-paris-1")
	declared := directory.New(db, logger)
	declared.SetClock(func() time.Time { return adoptNow })
	tracker := container.New(db, logger)
	tracker.SetClock(func() time.Time { return adoptNow })
	tracker.SetUnits(declared)
	declared.SetObserved(tracker, update.New(db, logger))
	declared.SetRematcher(tracker)

	project, err := declared.CreateProject(ctx, directory.ProjectDefinition{Name: "cloud", Title: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	main, _ := project.Main()
	created, err := declared.CreateService(ctx, directory.ServiceDefinition{
		MachineID: adoptMachineID, Name: "wiki", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "wiki", EnvironmentID: main.ID,
		Units: []directory.UnitDefinition{{Name: "app", Image: "ghcr.io/requarks/wiki", Version: "2.5", Ports: []string{"3000:3000"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	b := &adoptBench{
		db: db, directory: declared, containers: tracker, sender: sender, service: created,
		deploy: deploy.New(db, declared, fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}, db, nil, nil, sender, logger),
	}
	b.formerRuns(t, container.StateRunning)
	return b
}

// formerRuns écrit le conteneur de l'ancien service, lancé à la main sous le
// projet Compose « wiki », dans cet état.
func (b *adoptBench) formerRuns(t *testing.T, state container.State) {
	t.Helper()
	observed := container.Observed{
		ContainerID: strings.Repeat("c", 64), Name: "wiki-app-1", Group: "wiki", ComposeService: "app",
		ComposeDir: "/opt/wiki", ComposeFile: "/opt/wiki/compose.yml", Image: "ghcr.io/requarks/wiki:2.5",
		State: state, CreatedAt: adoptNow.Add(-time.Hour),
		Ports: []container.Port{{IP: "0.0.0.0", HostPort: 3000, ContainerPort: 3000, Protocol: "tcp"}},
	}
	report := container.Report{Engine: &container.EngineReport{Present: true}, Complete: true, Inventory: []container.Observed{observed}}
	if err := b.containers.Record(context.Background(), adoptMachineID, report); err != nil {
		t.Fatal(err)
	}
}

// recordSentRun écrit en base, ouvert, le run du dernier ordre que le faux
// expéditeur a reçu : il ne l'écrit pas lui-même.
func (b *adoptBench) recordSentRun(t *testing.T) action.Run {
	t.Helper()
	ctx := context.Background()
	order := b.sender.sent[len(b.sender.sent)-1]
	found, err := b.db.GetMachine(ctx, adoptMachineID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := b.db.InsertRun(ctx, action.Run{
		ID: "run-" + strings.Repeat("a", len(b.sender.sent)), Kind: order.Kind, Params: order.Params, ServiceID: order.ServiceID,
		MachineID: found.ID, MachineName: found.Name, AgentID: found.Agent.ID, State: action.StateSent,
		NotAfter: adoptNow.Add(action.OrderLifetime), RequestedBy: "operator:lucas", RequestedAt: adoptNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func adoptKeyOf(err error) string {
	key, _ := refusal.KeyOf(err)
	return key
}

const foreignProjectRunning = "deploy.foreign_project_running"

// R-D1-1 (ARB-18) : le premier « Déployer » d'un service dont un conteneur
// rapproché tourne sous un autre projet Compose est refusé avant tout : rien
// ne se fige, rien ne part. L'ancien arrêté, le geste passe.
func TestR_D1_1_AFirstDeployIsRefusedWhileAForeignProjectRuns(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()

	_, err := b.deploy.Deploy(ctx, b.service.ID, nil, "", false)
	if got := adoptKeyOf(err); got != foreignProjectRunning {
		t.Fatalf("deploy: %v (key %q), want %s", err, got, foreignProjectRunning)
	}
	if len(b.sender.sent) != 0 {
		t.Errorf("an order left: %+v", b.sender.sent)
	}
	read, err := b.db.GetDeclaredService(ctx, b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeObserved || read.Folder != "" {
		t.Errorf("a refused deploy managed the service: mode %q folder %q", read.Mode, read.Folder)
	}

	b.formerRuns(t, container.StateExited)
	if _, err := b.deploy.Deploy(ctx, b.service.ID, nil, "", false); err != nil {
		t.Fatalf("deploy once the former is stopped: %v", err)
	}
	if len(b.sender.sent) != 1 || b.sender.sent[0].Kind != agentwire.KindDockerDeploy {
		t.Errorf("orders %+v", b.sender.sent)
	}
}

// R-MODE-5, piège du ticket : après « Confirmer », « Démarrer » est refusé
// tant que l'ancien tourne (il tient les ports, ses données changeraient
// après la copie). La prise en main a changé le projet Compose du service
// (wiki → cloud_wiki-production) : l'ancien conteneur s'y rattache par
// l'ancien projet, gardé jusqu'au premier démarrage (ARB-77, P10).
// ManageService tient lieu ici de « Confirmer », qui l'appelle (ARB-18).
func TestR_MODE_5_StartIsRefusedWhileTheFormerProjectRuns(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}

	_, err := b.deploy.Deploy(ctx, b.service.ID, nil, "", false)
	if got := adoptKeyOf(err); got != foreignProjectRunning {
		t.Fatalf("start: %v (key %q), want %s", err, got, foreignProjectRunning)
	}
	if len(b.sender.sent) != 0 {
		t.Errorf("an order left: %+v", b.sender.sent)
	}

	b.formerRuns(t, container.StateExited)
	if _, err := b.deploy.Deploy(ctx, b.service.ID, nil, "", false); err != nil {
		t.Fatalf("start once the former is stopped: %v", err)
	}
	if len(b.sender.sent) != 1 {
		t.Fatalf("orders %+v", b.sender.sent)
	}
	var params map[string]any
	if err := json.Unmarshal(b.sender.sent[0].Params, &params); err != nil {
		t.Fatal(err)
	}
	if params["folder"] != "cloud/wiki-production" || params["project"] != "cloud_wiki-production" || b.sender.sent[0].Secret != nil {
		t.Errorf("start order %s (secret %v)", b.sender.sent[0].Params, b.sender.sent[0].Secret != nil)
	}
	if _, found := params["prepare"]; found {
		t.Errorf("start sends prepare: %s", b.sender.sent[0].Params)
	}
}

// R-MODE-5, D1 §3 étape 2 : « Confirmer » prépare le dossier par docker.deploy
// avec prepare (ARB-77, P4), sans aucun secret ni version (le .env se pose à la main) ; le run
// réussi laisse le service « déclaré ». L'ancien tourne pendant ce temps :
// préparer n'est pas refusé par lui.
func TestR_MODE_5_PrepareSendsDeployWithPrepareAndLeavesTheLifeDeclared(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}

	run, err := b.deploy.Prepare(ctx, b.service.ID)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if len(b.sender.sent) != 1 {
		t.Fatalf("orders %+v", b.sender.sent)
	}
	order := b.sender.sent[0]
	var params map[string]any
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatal(err)
	}
	if order.Kind != agentwire.KindDockerDeploy || params["prepare"] != true || params["folder"] != "cloud/wiki-production" || order.Secret != nil || order.Release != nil {
		t.Errorf("prepare order %s %s (secret %v)", order.Kind, order.Params, order.Secret != nil)
	}
	run.State, run.FinishedAt, run.Params = action.StateSucceeded, adoptNow.Add(time.Minute), order.Params
	if err := b.deploy.SettleServiceLife(ctx, run); err != nil {
		t.Fatal(err)
	}
	if read, _ := b.db.GetDeclaredService(ctx, b.service.ID); read.Life != directory.LifeDeclared {
		t.Errorf("a prepared folder set the life to %q", read.Life)
	}
}

// ARB-104 : prepare n'a plus de numéro à lui ; un agent des trains 124 à 126
// (docker.deploy@4, docker.update@3) n'est pas au numéro courant. « Confirmer »
// est refusé par judgePrepareAgent avant que l'annuaire prenne en main, et
// « Préparer » avant l'envoi.
func TestR_B2_13_PrepareToAnAgentAtFourIsRefused(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	status := activeMachine("observe,docker.deploy,docker.update")
	status.Agent.OrderKinds = machine.OrderKinds{string(agentwire.KindDockerDeploy): 4, string(agentwire.KindDockerUpdate): 3}
	b.deploy = deploy.New(b.db, b.directory, fakeMachines{status: status}, b.db, nil, nil, b.sender, slog.New(slog.DiscardHandler))

	_, _, err := b.deploy.Adopt(ctx, b.service.ID, directory.Destination{EnvironmentID: b.service.EnvironmentID})
	if !errors.Is(err, deploy.ErrAgentTooOld) || adoptKeyOf(err) != "deploy.agent_too_old" {
		t.Fatalf("adopt with an agent at @4: %v", err)
	}
	if read, _ := b.db.GetDeclaredService(ctx, b.service.ID); read.Mode != directory.ModeObserved {
		t.Errorf("a refused adoption took the service in hand: mode %q", read.Mode)
	}
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if _, err := b.deploy.Prepare(ctx, b.service.ID); !errors.Is(err, deploy.ErrAgentTooOld) {
		t.Errorf("prepare to an agent at @4: %v", err)
	}
	if len(b.sender.sent) != 0 {
		t.Errorf("an order left: %+v", b.sender.sent)
	}
}

// Sécurité : on ne prépare que le dossier d'un service pris en main et pas
// encore démarré. Un service non géré, ou déjà démarré, est refusé avec une
// clé, et rien ne part.
func TestR_MODE_5_PrepareOnlyAnAdoptedServiceNotYetStarted(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	if _, err := b.deploy.Prepare(ctx, b.service.ID); adoptKeyOf(err) == "" {
		t.Errorf("prepare an observed service: %v", err)
	}
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if err := b.directory.SetServiceLife(ctx, b.service.ID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := b.deploy.Prepare(ctx, b.service.ID); adoptKeyOf(err) == "" {
		t.Errorf("prepare a running service: %v", err)
	}
	if len(b.sender.sent) != 0 {
		t.Errorf("an order left: %+v", b.sender.sent)
	}
}

// LifeAfter, seul juge de la vie (ARB-18) : un docker.deploy réussi avec
// prepare a écrit le dossier sans rien lancer ; le service reste
// « déclaré », sans quoi « Rendre la main » se fermerait avant « Démarrer ».
func TestLifeAfter_APreparedFolderStaysDeclared(t *testing.T) {
	params := json.RawMessage(`{"service_id":"svc_1","project":"cloud_wiki-production","folder":"cloud/wiki-production","compose":"x","env_sent":false,"prepare":true}`)
	run := action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateSucceeded, Params: params}
	if life, settles := deploy.LifeAfter(run); settles && life != directory.LifeDeclared {
		t.Errorf("a prepared folder gives life %q", life)
	}
	// Garde : un déploiement ordinaire réussi reste « en marche ».
	run.Params = json.RawMessage(`{"service_id":"svc_1","project":"cloud_wiki-production","folder":"cloud/wiki-production","compose":"x","env_sent":false}`)
	if life, settles := deploy.LifeAfter(run); !settles || life != directory.LifeRunning {
		t.Errorf("a deploy gives life %q (%v)", life, settles)
	}
}

// R-D1-1 : « Rendre la main » est refusé tant qu'un « Démarrer » est en vol.
// La vie reste « déclaré » jusqu'au résultat de l'ordre : sans cette garde, la
// base oublierait le dossier où Compose démarre. Fini (ici refusé par l'agent),
// l'ordre ne retient plus rien.
func TestR_D1_1_UnadoptIsRefusedWhileAStartIsInFlight(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	b.formerRuns(t, container.StateExited)
	if _, err := b.deploy.Deploy(ctx, b.service.ID, nil, "", false); err != nil {
		t.Fatalf("start: %v", err)
	}
	run := b.recordSentRun(t)

	_, err := b.directory.UnadoptService(ctx, b.service.ID)
	if got := adoptKeyOf(err); got != "directory.unadopt_starting" {
		t.Fatalf("unadopt while the start is in flight: %v (key %q), want directory.unadopt_starting", err, got)
	}
	read, err := b.db.GetDeclaredService(ctx, b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeManaged || read.Folder != "cloud/wiki-production" {
		t.Errorf("a refused unadopt wrote: mode %q folder %q", read.Mode, read.Folder)
	}

	if err := b.db.SetRunState(ctx, run.ID, action.StateRefused, agentwire.ReasonServiceDirExists, adoptNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.UnadoptService(ctx, b.service.ID); err != nil {
		t.Fatalf("unadopt once the start is over: %v", err)
	}
}

// R-D1-1 : un « Préparer » en vol ne démarre rien, il ne ferme pas « Rendre la
// main ».
func TestR_D1_1_UnadoptIsAllowedWhileAPrepareIsInFlight(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	if _, err := b.directory.ManageService(ctx, b.service.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if _, err := b.deploy.Prepare(ctx, b.service.ID); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	b.recordSentRun(t)
	if _, err := b.directory.UnadoptService(ctx, b.service.ID); err != nil {
		t.Fatalf("unadopt while a prepare is in flight: %v", err)
	}
}

// ARB-77 P10 : seul un projet Compose relevé sur la machine avant la prise en
// main est gardé. Un service que l'opérateur a déclaré (son projet Compose est
// un nom qu'il a choisi, rien n'a été relevé) et dont le premier
// « Déployer » est refusé par l'agent n'a rien à rendre : pas d'« avant »,
// pas « pris en main », pas de « Rendre la main ».
func TestR_D1_1_AFirstDeployRefusedByTheAgentKeepsNoFormerProject(t *testing.T) {
	b := newAdoptBench(t)
	ctx := context.Background()
	project, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "notes", Title: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	main, _ := project.Main()
	created, err := b.directory.CreateService(ctx, directory.ServiceDefinition{
		MachineID: adoptMachineID, Name: "notes", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "notes", EnvironmentID: main.ID,
		Units: []directory.UnitDefinition{{Name: "app", Image: "ghcr.io/example/notes", Version: "1.0", Ports: []string{"3100:3100"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.deploy.Deploy(ctx, created.ID, nil, "", false); err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	run := b.recordSentRun(t)
	if err := b.db.SetRunState(ctx, run.ID, action.StateRefused, agentwire.ReasonServiceDirExists, adoptNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	read, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Mode != directory.ModeManaged || read.Life != directory.LifeDeclared {
		t.Fatalf("after a refused first deploy: mode %q life %q", read.Mode, read.Life)
	}
	if read.FormerComposeProject != "" || directory.IsAdopted(read) {
		t.Errorf("former compose project %q, adopted %v", read.FormerComposeProject, directory.IsAdopted(read))
	}
	if _, err := b.directory.UnadoptService(ctx, created.ID); !errors.Is(err, directory.ErrUnadoptNotAdopted) {
		t.Errorf("unadopt: %v, want ErrUnadoptNotAdopted", err)
	}
}
