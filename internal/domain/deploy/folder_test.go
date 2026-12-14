package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// fakeDeclarations prend en main comme l'annuaire : le dossier se fige.
type fakeDeclarations struct {
	managed []string
	lives   []string
	purged  []string
	err     error
	// protected : les protections d'adresse écrites en base.
	protected []directory.AddressProtection
	// heldSubnets : les /28 gardées, « service plage ».
	heldSubnets []string
}

func (f *fakeDeclarations) OfferedVersion(context.Context, string) (string, string, bool, error) {
	return "", "", false, nil
}

func (f *fakeDeclarations) SetUnitImage(context.Context, string, string, string) error { return nil }

func (f *fakeDeclarations) AnnounceImages(context.Context, string, directory.Service, directory.ImageVia) error {
	return nil
}

func (f *fakeDeclarations) PurgeService(_ context.Context, serviceID string) error {
	f.purged = append(f.purged, serviceID)
	return f.err
}

func (f *fakeDeclarations) AnnounceRestored(context.Context, string, directory.ServiceDefinition) error {
	return nil
}

func (f *fakeDeclarations) AnnounceRestoreRefused(context.Context, string, string, string) error {
	return nil
}

func (f *fakeDeclarations) JudgeAddressProtection(context.Context, string, string, directory.AddressProtection, string) (directory.Service, directory.Address, error) {
	return directory.Service{}, directory.Address{}, nil
}

func (f *fakeDeclarations) ProtectAddress(_ context.Context, _, _ string, protection directory.AddressProtection, _ string) (directory.Address, error) {
	f.protected = append(f.protected, protection)
	return directory.Address{}, nil
}

func (f *fakeDeclarations) HoldProxySubnet(_ context.Context, serviceID, subnet string) error {
	f.heldSubnets = append(f.heldSubnets, serviceID+" "+subnet)
	return nil
}

func (f *fakeDeclarations) SetServiceLife(_ context.Context, serviceID string, life directory.Life) error {
	f.lives = append(f.lives, serviceID+" "+string(life))
	return nil
}

func (f *fakeDeclarations) Adoption(context.Context, string, string) (directory.Adoption, error) {
	return directory.Adoption{}, nil
}

func (f *fakeDeclarations) AdoptService(context.Context, string, directory.Destination, string) (directory.Service, error) {
	return directory.Service{}, nil
}

func (f *fakeDeclarations) ManageService(_ context.Context, serviceID string, _ directory.ManageTrigger) (directory.Service, error) {
	if f.err != nil {
		return directory.Service{}, f.err
	}
	f.managed = append(f.managed, serviceID)
	return directory.Service{}, nil
}

// wordpress : un service observé, rangé dans acme/production, jamais déployé.
func wordpress() directory.Service {
	service := nextcloud()
	service.Name, service.ComposeProject = "wordpress", "wordpress"
	service.Mode, service.Life, service.Folder = directory.ModeObserved, directory.LifeDeclared, ""
	service.EnvironmentID, service.ProjectName, service.EnvironmentName = "env_acme", "acme", "production"
	return service
}

func folderBench(service directory.Service, kinds machine.OrderKinds) (*deploy.Service, *fakeDeclarations, *fakeSender) {
	status := activeMachine("observe,docker.deploy,docker.update")
	status.Agent.OrderKinds = kinds
	declarations, sender := &fakeDeclarations{}, &fakeSender{}
	return deploy.New(fakeServices{service: service}, declarations, fakeMachines{status: status}, fakeRuns{}, nil, sender, slog.New(slog.DiscardHandler)), declarations, sender
}

// Un service neuf : son dossier est <projet>/<service>-<environnement>, son
// projet Compose s'en déduit, et le dossier se fige avant que l'ordre parte.
func TestDeploy_ANewServiceTakesItsFolderFromItsProject(t *testing.T) {
	ctx := context.Background()
	service, declarations, sender := folderBench(wordpress(), agentwire.AnnouncedKinds())
	plan, err := service.Plan(ctx, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Folder != "acme/wordpress-production" || plan.Path != "/srv/apps/acme/wordpress-production" ||
		plan.Service.ComposeProject != "acme_wordpress-production" || plan.Deployed {
		t.Fatalf("plan folder %q, path %q, compose project %q, deployed %v", plan.Folder, plan.Path, plan.Service.ComposeProject, plan.Deployed)
	}
	if _, err := service.Deploy(ctx, serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if len(declarations.managed) != 1 || len(sender.sent) != 1 {
		t.Fatalf("managed %v, sent %d", declarations.managed, len(sender.sent))
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(sender.sent[0].Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.Folder != "acme/wordpress-production" || params.Project != "acme_wordpress-production" {
		t.Fatalf("params folder %q, project %q", params.Folder, params.Project)
	}
}

// R-D1-9 : sans projet, pas de dossier ; rien ne se fige, rien ne part.
func TestDeploy_RefusesAnUnplacedService(t *testing.T) {
	unplaced := wordpress()
	unplaced.EnvironmentID, unplaced.ProjectName, unplaced.EnvironmentName = "", "", ""
	service, declarations, sender := folderBench(unplaced, agentwire.AnnouncedKinds())
	if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrUnplaced) {
		t.Fatalf("deploy an unplaced service: %v", err)
	}
	if len(declarations.managed)+len(sender.sent) != 0 {
		t.Fatal("an unplaced service was managed or deployed")
	}
}

// QA-33, ARB-97, ARB-104 : un agent qui n'annonce pas le numéro courant ne reçoit aucun
// déploiement, refusé avant l'envoi et avant que le dossier se fige.
func TestDeploy_AnAgentBelowTheCurrentRevisionIsTooOld(t *testing.T) {
	ctx := context.Background()
	for name, kinds := range map[string]machine.OrderKinds{
		"docker.deploy@1": {string(agentwire.KindDockerDeploy): 1, string(agentwire.KindDockerUpdate): 1},
		"docker.update@1": {string(agentwire.KindDockerDeploy): agentwire.DockerDeployRevision, string(agentwire.KindDockerUpdate): 1},
		"@2 des deux":     {string(agentwire.KindDockerDeploy): 2, string(agentwire.KindDockerUpdate): 2},
		"@7 des deux":     {string(agentwire.KindDockerDeploy): 7, string(agentwire.KindDockerUpdate): 7},
		"nothing":         nil,
	} {
		service, declarations, sender := folderBench(wordpress(), kinds)
		if _, err := service.Deploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrAgentTooOld) {
			t.Errorf("%s: deploy %v", name, err)
		}
		deployed, _, _ := folderBench(nextcloud(), kinds)
		if _, err := deployed.Redeploy(ctx, serviceID, nil, "", false); err == nil {
			t.Errorf("%s: redeploy went", name)
		}
		if len(declarations.managed)+len(sender.sent) != 0 {
			t.Errorf("%s: managed %v, sent %d", name, declarations.managed, len(sender.sent))
		}
	}
	running := nextcloud()
	running.Life = directory.LifeRunning
	old, _, sender := folderBench(running, machine.OrderKinds{string(agentwire.KindDockerDeploy): 1})
	if _, err := old.Redeploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrAgentTooOld) || len(sender.sent) != 0 {
		t.Fatalf("redeploy to an old agent: %v, sent %d", err, len(sender.sent))
	}
}

// R-B2-13, ARB-104 : les agents des trains 122-123 (@3/@3) et 124-126
// (docker.deploy@4, docker.update@3) ne reçoivent aucun déploiement, avec ou
// sans commande d'avant ni premier démarrage : deploy.agent_too_old avant
// l'envoi, sans dossier figé ni version écrite (la version part avec l'ordre).
func TestR_B2_13_AnAgentBeforeTheCommandsReceivesNoDeployment(t *testing.T) {
	ctx := context.Background()
	withCommands := wordpress()
	withCommands.Units[0].PreDeploy = [][]string{{"migrate"}}
	withCommands.FirstStart = &agentwire.UnitCommand{Unit: withCommands.Units[0].Name, Command: []string{"setup"}}
	agents := map[string]machine.OrderKinds{
		"docker.deploy@3,docker.update@3": {string(agentwire.KindDockerDeploy): 3, string(agentwire.KindDockerUpdate): 3},
		"docker.deploy@4,docker.update@3": {string(agentwire.KindDockerDeploy): 4, string(agentwire.KindDockerUpdate): 3},
		// @4 est brûlé (docker.deploy@4 des trains 124 à 126) : il ne se
		// réemploie pas, même annoncé par les deux genres.
		"docker.deploy@4,docker.update@4": {string(agentwire.KindDockerDeploy): 4, string(agentwire.KindDockerUpdate): 4},
	}
	services := map[string]directory.Service{"without commands": wordpress(), "with commands": withCommands}
	for agent, kinds := range agents {
		for name, declared := range services {
			service, declarations, sender := folderBench(declared, kinds)
			_, err := service.Deploy(ctx, serviceID, nil, "", false)
			if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrAgentTooOld) || key != "deploy.agent_too_old" {
				t.Errorf("%s, %s: deploy %v (key %q)", agent, name, err, key)
			}
			if len(declarations.managed)+len(sender.sent) != 0 {
				t.Errorf("%s, %s: managed %v, sent %d", agent, name, declarations.managed, len(sender.sent))
			}
		}
	}
	current, _, sender := folderBench(wordpress(), agentwire.AnnouncedKinds())
	if _, err := current.Deploy(ctx, serviceID, nil, "", false); err != nil || len(sender.sent) != 1 {
		t.Fatalf("deploy to a current agent: %v, sent %d", err, len(sender.sent))
	}
}

// Un service géré qui a tourné est déployé, sans run ; un service observé ne
// l'est jamais, quelle que soit sa vie.
func TestPlan_DeployedIsReadInTheModeAndTheLife(t *testing.T) {
	ctx := context.Background()
	running := nextcloud()
	running.Life = directory.LifeRunning
	service, _, _ := folderBench(running, agentwire.AnnouncedKinds())
	if plan, err := service.Plan(ctx, serviceID); err != nil || !plan.Deployed {
		t.Fatalf("a running managed service without runs: %+v %v", plan.Deployed, err)
	}
	stray := wordpress()
	stray.Life = directory.LifeRunning
	observed := deploy.New(fakeServices{service: stray}, &fakeDeclarations{}, fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")},
		fakeRuns{last: succeededRun()}, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
	if plan, err := observed.Plan(ctx, serviceID); err != nil || plan.Deployed {
		t.Fatalf("an observed service with a run: %+v %v", plan.Deployed, err)
	}
}

// Une montée de version vers un agent trop ancien n'écrit pas la version.
func TestUpgrade_AnAgentWithoutDockerDeploy2WritesNothing(t *testing.T) {
	service, w := upgradeBench(t, func(_ *world, machines *fakeMachines, _ *fakeRuns) {
		machines.status.Agent.OrderKinds = machine.OrderKinds{string(agentwire.KindDockerDeploy): 1}
	})
	if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); !errors.Is(err, deploy.ErrAgentTooOld) {
		t.Fatalf("upgrade: %v", err)
	}
	if len(w.calls) != 0 {
		t.Fatalf("calls %v", w.calls)
	}
}

// R-D1-1, ARB-18 : ce que le résultat d'un ordre qui écrit le dossier fait de
// la vie du service ; le reste ne la touche pas.
func TestLifeAfter_ReadsWhatTheRunSaidOfTheFolder(t *testing.T) {
	cases := []struct {
		kind   agentwire.Kind
		state  action.State
		reason string
		life   directory.Life
		ok     bool
	}{
		{agentwire.KindDockerDeploy, action.StateSucceeded, "", directory.LifeRunning, true},
		{agentwire.KindDockerUpdate, action.StateSucceeded, "", directory.LifeRunning, true},
		{agentwire.KindDockerDeploy, action.StateFailed, agentwire.ReasonComposeFailed, directory.LifeFailed, true},
		{agentwire.KindDockerUpdate, action.StateFailed, action.ReasonTimeout, directory.LifeFailed, true},
		{agentwire.KindDockerUpdate, action.StateRefused, agentwire.ReasonServiceDirMissing, directory.LifeDeclared, true},
		// Ni un refus d'avant l'écriture, ni un dossier que Kagu ne sait pas
		// avoir écrit, ni un échec tôt, ni un autre genre.
		{agentwire.KindDockerDeploy, action.StateRefused, agentwire.ReasonServiceDirExists, "", false},
		{agentwire.KindDockerDeploy, action.StateRefused, agentwire.ReasonDockerMissing, "", false},
		{agentwire.KindDockerDeploy, action.StateFailed, agentwire.ReasonDiskFull, "", false},
		{agentwire.KindDockerDeploy, action.StateExpired, "", "", false},
		// Un run fini d'un autre genre qui vise le service : action les passe
		// tous (settleServiceLife), la vie ne bouge pas.
		{agentwire.KindDockerRollback, action.StateSucceeded, "", "", false},
		{agentwire.KindDockerRollback, action.StateRefused, agentwire.ReasonServiceDirMissing, "", false},
	}
	for _, c := range cases {
		run := action.Run{ID: "run", Kind: c.kind, ServiceID: serviceID, State: c.state, Reason: c.reason}
		life, ok := deploy.LifeAfter(run)
		if life != c.life || ok != c.ok {
			t.Errorf("%s %s %s: %q %v, want %q %v", c.kind, c.state, c.reason, life, ok, c.life, c.ok)
		}
		declarations := &fakeDeclarations{}
		service := deploy.New(fakeServices{service: nextcloud()}, declarations, fakeMachines{}, fakeRuns{}, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
		if err := service.SettleServiceLife(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		if settled := len(declarations.lives) == 1; settled != c.ok || (c.ok && declarations.lives[0] != serviceID+" "+string(c.life)) {
			t.Errorf("%s %s %s: lives %v", c.kind, c.state, c.reason, declarations.lives)
		}
	}
}
