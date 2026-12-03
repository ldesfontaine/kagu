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

	_, err := b.deploy.Deploy(ctx, b.service.ID, nil)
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
	if _, err := b.deploy.Deploy(ctx, b.service.ID, nil); err != nil {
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

	_, err := b.deploy.Deploy(ctx, b.service.ID, nil)
	if got := adoptKeyOf(err); got != foreignProjectRunning {
		t.Fatalf("start: %v (key %q), want %s", err, got, foreignProjectRunning)
	}
	if len(b.sender.sent) != 0 {
		t.Errorf("an order left: %+v", b.sender.sent)
	}

	b.formerRuns(t, container.StateExited)
	if _, err := b.deploy.Deploy(ctx, b.service.ID, nil); err != nil {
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
