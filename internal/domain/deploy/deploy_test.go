package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	serviceID = "svc_00000000000000b1"
	appUnitID = "unt_00000000000000a1"
	dbUnitID  = "unt_00000000000000a2"
)

func nextcloud() directory.Service {
	return directory.Service{
		ID: serviceID, MachineID: "m1", Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud",
		// Pris en main avant R-D1-7 : son dossier à un étage est son projet.
		Mode: directory.ModeManaged, Life: directory.LifeDeclared, Folder: "nextcloud",
		EnvironmentID: "env_cloud", ProjectName: "cloud", EnvironmentName: "production",
		Units: []directory.Unit{
			{
				ID: appUnitID, ServiceID: serviceID, Name: "app", Kind: directory.UnitContainer, Image: "ghcr.io/example/nextcloud", Version: "29.0.4",
				Digest: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				Ports:  []string{"8080:80", "443/tcp"}, DataMounts: []directory.DataMount{{Name: "data", Path: "/var/www/html", Dir: "app"}},
			},
			{ID: dbUnitID, ServiceID: serviceID, Name: "db", Kind: directory.UnitContainer, Image: "postgres", Version: "16.4"},
		},
	}
}

// Les noms qui se liraient autrement en YAML (un nombre, un booléen) restent
// des chaînes, et l'ordre des unités n'est pas celui de l'alphabet.
func TestRender_KeepsTheUnitOrderAndQuotesWhatWouldChangeType(t *testing.T) {
	service := nextcloud()
	service.Units = []directory.Unit{
		{Name: "web", Kind: directory.UnitContainer, Image: "nginx", Version: "1.27"},
		{Name: "123", Kind: directory.UnitContainer, Image: "redis", Version: "7.4"},
		{Name: "on", Kind: directory.UnitContainer, Image: "alpine", Version: "3.20"},
	}
	compose, dataDirs, err := deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	text := string(compose)
	web, number, on := strings.Index(text, "\n  web:"), strings.Index(text, "\n  \"123\":"), strings.Index(text, "\n  \"on\":")
	if web < 0 || number < web || on < number {
		t.Fatalf("units out of order or unquoted:\n%s", text)
	}
	if len(dataDirs) != 0 || strings.Contains(text, "volumes") || strings.Contains(text, "ports") {
		t.Fatalf("a unit without ports or data path writes neither:\n%s", text)
	}
}

func TestRender_IsDeterministic(t *testing.T) {
	first, _, err := deploy.Render(nextcloud(), "")
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		again, _, err := deploy.Render(nextcloud(), "")
		if err != nil || string(again) != string(first) {
			t.Fatalf("a second render differs: %v\n%s", err, again)
		}
	}
}

func TestRender_RefusesWhatCannotBeDeployed(t *testing.T) {
	cases := []struct {
		name   string
		change func(*directory.Service)
		want   *refusal.Error
	}{
		{"origine container", func(s *directory.Service) { s.Origin = directory.OriginContainer }, deploy.ErrOriginNotCompose},
		{"origine binary", func(s *directory.Service) { s.Origin = directory.OriginBinary }, deploy.ErrOriginNotCompose},
		{"sans projet", func(s *directory.Service) { s.ComposeProject = "" }, deploy.ErrProjectMissing},
		{"sans unité", func(s *directory.Service) { s.Units = nil }, deploy.ErrNoUnits},
		{"unité binaire", func(s *directory.Service) { s.Units[1].Kind = directory.UnitBinary }, deploy.ErrUnitNotContainer},
		{"sans version", func(s *directory.Service) { s.Units[1].Version = "" }, deploy.ErrVersionUnpinned},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := nextcloud()
			c.change(&service)
			if _, _, err := deploy.Render(service, ""); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}

func TestRender_RefusesAFileLargerThanAnOrderCarries(t *testing.T) {
	var units []directory.Unit
	for index := range directory.MaxUnits {
		unit := directory.Unit{Name: fmt.Sprintf("unit%02d", index), Kind: directory.UnitContainer, Image: strings.Repeat("a", directory.MaxImageLength-8), Version: "3.20"}
		for range directory.MaxPorts {
			unit.Ports = append(unit.Ports, "65535:65535/udp")
		}
		units = append(units, unit)
	}
	service := nextcloud()
	service.Units = units
	if _, _, err := deploy.Render(service, ""); !errors.Is(err, deploy.ErrComposeTooLarge) {
		t.Fatalf("got %v", err)
	}
}

// Une valeur que l'annuaire n'aurait pas dû garder (une base d'avant une
// règle, une écriture directe) ne s'écrit pas dans le fichier : le rendu la
// refuse avec la clé du champ, que la fiche traduit.
func TestRender_RefusesAHostileValueWithTheKeyOfItsField(t *testing.T) {
	const injected = "\n    privileged: true\n    volumes: [\"/:/host\"]"
	cases := []struct {
		name   string
		change func(*directory.Service)
		want   *refusal.Error
	}{
		{"projet", func(s *directory.Service) { s.ComposeProject = "nextcloud" + injected }, directory.ErrComposeProjectInvalid},
		{"nom d'unité", func(s *directory.Service) { s.Units[0].Name = "app" + injected }, directory.ErrUnitNameInvalid},
		{"nom d'unité en option", func(s *directory.Service) { s.Units[0].Name = "-app" }, directory.ErrUnitNameInvalid},
		{"image", func(s *directory.Service) { s.Units[0].Image = "nginx" + injected }, directory.ErrImageInvalid},
		{"image qui interpole l'.env", func(s *directory.Service) { s.Units[0].Image = "${DB_PASSWORD}.evil.example/app" }, directory.ErrImageInvalid},
		{"image à commentaire", func(s *directory.Service) { s.Units[0].Image = "nginx #" }, directory.ErrImageInvalid},
		{"version", func(s *directory.Service) { s.Units[0].Version = "1.0" + injected }, directory.ErrImageInvalid},
		{"version qui interpole", func(s *directory.Service) { s.Units[0].Version = "${TAG}" }, directory.ErrImageInvalid},
		{"empreinte", func(s *directory.Service) { s.Units[0].Digest = "sha256:{x}" }, directory.ErrImageInvalid},
		{"port", func(s *directory.Service) { s.Units[0].Ports = []string{"8080:80" + injected} }, directory.ErrPortsInvalid},
		{"port de l'hôte entier", func(s *directory.Service) { s.Units[0].Ports = []string{"0.0.0.0:22:22"} }, directory.ErrPortsInvalid},
		{"dossier de données", func(s *directory.Service) { s.Units[0].DataMounts[0].Path = "/var/www" + injected }, directory.ErrDataPathInvalid},
		{"dossier de données vers l'hôte", func(s *directory.Service) { s.Units[0].DataMounts[0].Path = "/x:/host" }, directory.ErrDataPathInvalid},
		{"dossier de données qui remonte", func(s *directory.Service) { s.Units[0].DataMounts[0].Path = "/var/../.." }, directory.ErrDataPathInvalid},
		{"trop d'unités", func(s *directory.Service) {
			for index := range directory.MaxUnits {
				s.Units = append(s.Units, directory.Unit{Name: fmt.Sprintf("u%02d", index), Kind: directory.UnitContainer, Image: "redis", Version: "7.4"})
			}
		}, directory.ErrUnitsInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := nextcloud()
			c.change(&service)
			compose, _, err := deploy.Render(service, "")
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v\n%s", err, c.want, compose)
			}
		})
	}
}

type fakeServices struct {
	service directory.Service
	// Les autres services de la machine.
	neighbours []directory.Service
	// Les adresses du service, la première la plus haute.
	addresses []directory.Address
	// La mémoire du dernier relevé de la machine ; 0 : aucun relevé.
	memTotal int64
	// La plage réservée de la machine (vide : celle du banc) et les /28 que
	// ses services y tiennent.
	servicesRange string
	takenSubnets  []string
}

func (f fakeServices) MachineProxySubnets(context.Context, string) (string, []string, error) {
	if f.servicesRange == "" {
		return testServicesRange, f.takenSubnets, nil
	}
	return f.servicesRange, f.takenSubnets, nil
}

// testServicesRange : la plage réservée d'une machine du banc.
const testServicesRange = deploy.DefaultServicesRange

func (f fakeServices) ListAddresses(context.Context, string) ([]directory.Address, error) {
	return f.addresses, nil
}

func (f fakeServices) ListDeclaredServices(context.Context, directory.Filter) ([]directory.Service, error) {
	return append([]directory.Service{f.service}, f.neighbours...), nil
}

func (f fakeServices) GetDeclaredService(_ context.Context, id string) (directory.Service, error) {
	if id != f.service.ID {
		return directory.Service{}, directory.ErrNotFound
	}
	return f.service, nil
}

// LatestSample : une machine qui n'a encore rien relevé, sauf si le banc
// pose sa mémoire.
// ListContainers : aucun conteneur relevé, aucun ancien projet qui tourne.
func (f fakeServices) ListContainers(context.Context, string) ([]container.Container, error) {
	return nil, nil
}

func (f fakeServices) LatestSample(context.Context, string) (resource.Sample, error) {
	if f.memTotal == 0 {
		return resource.Sample{}, resource.ErrNoSample
	}
	return resource.Sample{Reading: sampler.Reading{MemTotal: f.memTotal}}, nil
}

func (f fakeServices) GetUnit(_ context.Context, id string) (directory.Unit, error) {
	for _, unit := range f.service.Units {
		if unit.ID == id {
			return unit, nil
		}
	}
	return directory.Unit{}, directory.ErrUnitNotFound
}

type fakeMachines struct{ status machine.Status }

func (f fakeMachines) Get(context.Context, string) (machine.Status, error) { return f.status, nil }

// fakeRuns tient les ordres déjà envoyés pour le service. folder est le
// dernier qui a dit quelque chose du dossier : le banc en pose la vie du
// service, comme son résultat l'a posée (deploy.LifeAfter).
type fakeRuns struct{ folder, last *action.Run }

func (f fakeRuns) LastServiceRun(context.Context, string, []agentwire.Kind) (action.Run, bool, error) {
	if f.last == nil {
		return action.Run{}, false, nil
	}
	return *f.last, true, nil
}

func (fakeRuns) ChainStepsOfRun(context.Context, string) ([]action.LinkStep, error) { return nil, nil }

type fakeSender struct {
	sent []action.ServiceOrder
	err  error
}

func (f *fakeSender) SendForService(_ context.Context, order action.ServiceOrder) (action.Run, error) {
	if f.err != nil {
		return action.Run{}, f.err
	}
	f.sent = append(f.sent, order)
	return action.Run{ID: "run1", Kind: order.Kind, ServiceID: order.ServiceID, MachineID: order.MachineID}, nil
}

// SendAndAwait : une lecture que personne ne rend, comme un agent muet.
func (f *fakeSender) SendAndAwait(_ context.Context, order action.ServiceOrder, _ time.Duration) (action.Result, error) {
	f.sent = append(f.sent, order)
	return action.Result{}, action.ErrAwaitTimeout
}

func activeMachine(rights string) machine.Status {
	capabilities, err := agentpolicy.ParseCapabilities(rights)
	if err != nil {
		panic(err)
	}
	status := machine.Status{Online: true}
	status.ID, status.Name = "m1", "vps-paris-1"
	status.Agent = machine.Agent{
		ID: "agt_1", RootDir: "/srv/apps", EnrolledAt: time.Unix(1, 0),
		Capabilities: capabilities, ReportedAt: time.Unix(2, 0), OrderKinds: agentwire.AnnouncedKinds(),
	}
	return status
}

type bench struct {
	service  *deploy.Service
	sender   *fakeSender
	machines *fakeMachines
	runs     *fakeRuns
}

func newBench(rights string, runs fakeRuns) *bench {
	b := &bench{sender: &fakeSender{}, machines: &fakeMachines{status: activeMachine(rights)}, runs: &runs}
	service := nextcloud()
	if runs.folder != nil {
		if life, settles := deploy.LifeAfter(*runs.folder); settles {
			service.Life = life
		}
	}
	b.service = deploy.New(fakeServices{service: service}, nil, b.machines, b.runs, nil, nil, b.sender, slog.New(slog.DiscardHandler))
	return b
}

func succeededRun() *action.Run {
	return &action.Run{ID: "old", Kind: agentwire.KindDockerDeploy, State: action.StateSucceeded}
}

func TestPlan_SaysWhereTheServiceGoesAndWhatItWillBe(t *testing.T) {
	b := newBench("observe,docker.deploy,docker.update", fakeRuns{})
	plan, err := b.service.Plan(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.MachineName != "vps-paris-1" || plan.RootDir != "/srv/apps" || plan.Path != "/srv/apps/nextcloud" {
		t.Fatalf("plan %+v", plan)
	}
	if plan.Deployed || plan.Right != agentpolicy.FitOK || plan.Compose != readNextcloudGolden(t) || plan.LastRun != nil {
		t.Fatalf("plan %+v", plan)
	}

	// Une fois déployé, le droit qui compte est celui du redéploiement.
	b = newBench("observe,docker.deploy", fakeRuns{folder: succeededRun(), last: succeededRun()})
	plan, err = b.service.Plan(context.Background(), serviceID)
	if err != nil || !plan.Deployed || plan.Right != agentpolicy.FitMissing || plan.LastRun == nil {
		t.Fatalf("plan %+v %v", plan, err)
	}

	// Avant que l'agent n'ait rapporté ses droits, c'est lui qui jugera.
	b = newBench("observe", fakeRuns{})
	b.machines.status.Agent.ReportedAt = time.Time{}
	if plan, err = b.service.Plan(context.Background(), serviceID); err != nil || plan.Right != agentpolicy.FitUnknown {
		t.Fatalf("plan %+v %v", plan, err)
	}
}

// Un déploiement coupé (l'agent a accepté puis n'a plus donné de nouvelles)
// a pu écrire le dossier : le service ne se coince pas, il se redéploie.
func TestPlan_ATimedOutDeploymentOffersRedeploy(t *testing.T) {
	timedOut := &action.Run{ID: "cut", Kind: agentwire.KindDockerDeploy, State: action.StateFailed, Reason: action.ReasonTimeout}
	b := newBench("observe,docker.update", fakeRuns{folder: timedOut, last: timedOut})
	plan, err := b.service.Plan(context.Background(), serviceID)
	if err != nil || !plan.Deployed || plan.Right != agentpolicy.FitOK {
		t.Fatalf("plan %+v %v", plan, err)
	}
	b = newBench("observe,docker.deploy", fakeRuns{folder: timedOut, last: timedOut})
	if plan, err = b.service.Plan(context.Background(), serviceID); err != nil || plan.Right != agentpolicy.FitMissing {
		t.Fatalf("the right is the redeploy's: %+v %v", plan, err)
	}
}

// Un redéploiement que l'agent a refusé faute de dossier remet « Déployer » :
// un geste de plus, jamais de blocage.
func TestPlan_ARedeployThatFoundNoFolderOffersDeployAgain(t *testing.T) {
	missing := &action.Run{ID: "none", Kind: agentwire.KindDockerUpdate, State: action.StateRefused, Reason: agentwire.ReasonServiceDirMissing}
	b := newBench("observe,docker.deploy", fakeRuns{folder: missing, last: missing})
	plan, err := b.service.Plan(context.Background(), serviceID)
	if err != nil || plan.Deployed || plan.Right != agentpolicy.FitOK {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := b.service.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatalf("deploy again: %v", err)
	}
}

func TestPlan_RootDefaultsWhenTheAgentSaidNothing(t *testing.T) {
	b := newBench("observe,docker.deploy", fakeRuns{})
	b.machines.status.Agent.RootDir = ""
	plan, err := b.service.Plan(context.Background(), serviceID)
	if err != nil || plan.RootDir != "/srv/workspace" || plan.Path != "/srv/workspace/nextcloud" {
		t.Fatalf("plan %+v %v", plan, err)
	}
}

func TestPlan_RefusesWhatCannotBeDeployed(t *testing.T) {
	ctx := context.Background()
	b := newBench("observe,docker.deploy", fakeRuns{})
	if _, err := b.service.Plan(ctx, "svc_unknown"); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("unknown service: %v", err)
	}
	for name, change := range map[string]func(*directory.Service){
		"container": func(s *directory.Service) { s.Origin = directory.OriginContainer },
		"sans projet": func(s *directory.Service) {
			s.ComposeProject, s.Mode, s.Folder, s.EnvironmentID = "", directory.ModeObserved, "", ""
		},
		"binaire":      func(s *directory.Service) { s.Units[0].Kind = directory.UnitBinary },
		"sans version": func(s *directory.Service) { s.Units[0].Version = "" },
	} {
		service := nextcloud()
		change(&service)
		b := deploy.New(fakeServices{service: service}, nil, fakeMachines{status: activeMachine("observe,docker.deploy")}, fakeRuns{}, nil, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
		_, err := b.Plan(ctx, serviceID)
		if key, ok := refusal.KeyOf(err); !ok || !strings.HasPrefix(key, "deploy.") {
			t.Errorf("%s: %v", name, err)
		}
	}
	revoked := newBench("observe,docker.deploy", fakeRuns{})
	revoked.machines.status.Agent.RevokedAt = time.Unix(3, 0)
	if _, err := revoked.service.Plan(ctx, serviceID); !errors.Is(err, machine.ErrNoAgent) {
		t.Fatalf("revoked agent: %v", err)
	}
}

// Le .env part dans le secret de l'ordre et nulle part ailleurs : les
// paramètres, que le run garde, disent seulement qu'il est parti.
// Un autre service déclaré sur le même projet Compose : le plan le dit (il se
// lit), mais le dossier écrit ne décrirait que ce service et retirerait les
// unités de l'autre : ni déployer, ni redéployer, ni passer de version.
func TestPlan_SaysAProjectAnotherServiceSharesAndTheGesturesRefuseIt(t *testing.T) {
	neighbour := directory.Service{ID: "svc_other", Name: "authelia", MachineID: nextcloud().MachineID, Origin: directory.OriginCompose, ComposeProject: nextcloud().ComposeProject}
	b := deploy.New(fakeServices{service: nextcloud(), neighbours: []directory.Service{neighbour}}, nil, fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}, fakeRuns{}, nil, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
	plan, err := b.Plan(context.Background(), serviceID)
	if err != nil || len(plan.SharedWith) != 1 || plan.SharedWith[0] != "authelia" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := b.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, directory.ErrProjectShared) {
		t.Fatalf("deploy: got %v, want %v", err, directory.ErrProjectShared)
	}
	if _, err := b.Redeploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, directory.ErrProjectShared) {
		t.Fatalf("redeploy: got %v, want %v", err, directory.ErrProjectShared)
	}
}

func TestDeploy_SendsTheEnvAsASecretOnly(t *testing.T) {
	b := newBench("observe,docker.deploy,docker.update", fakeRuns{})
	const env = "DB_PASSWORD=une valeur de test qui ne sort pas\nAUTRE=1\n" // gitleaks:allow
	run, err := b.service.Deploy(context.Background(), serviceID, new(env), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if run.Kind != agentwire.KindDockerDeploy || len(b.sender.sent) != 1 {
		t.Fatalf("run %+v, sent %+v", run, b.sender.sent)
	}
	order := b.sender.sent[0]
	if order.ServiceID != serviceID || order.MachineID != "m1" || order.SecretLabel != "env" {
		t.Fatalf("order %+v", order)
	}
	var secret agentwire.DockerSecret
	if err := json.Unmarshal(order.Secret, &secret); err != nil || secret.Env != env {
		t.Fatalf("secret %s %v", order.Secret, err)
	}
	if strings.Contains(string(order.Params), "DB_PASSWORD") || strings.Contains(string(order.Params), "valeur") {
		t.Fatalf("the .env reached the params: %s", order.Params)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatal(err)
	}
	if !params.EnvSent || params.Project != "nextcloud" || params.ServiceID != serviceID || params.Compose != readNextcloudGolden(t) ||
		len(params.DataDirs) != 1 || params.DataDirs[0] != "app" {
		t.Fatalf("params %+v", params)
	}
}

func TestDeploy_WithoutEnvSendsNoSecret(t *testing.T) {
	for name, env := range map[string]*string{"absent": nil, "vide": new("")} {
		b := newBench("observe,docker.deploy", fakeRuns{})
		if _, err := b.service.Deploy(context.Background(), serviceID, env, "", false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		order := b.sender.sent[0]
		var params agentwire.DockerParams
		if err := json.Unmarshal(order.Params, &params); err != nil {
			t.Fatal(err)
		}
		if order.Secret != nil || order.SecretLabel != "" || params.EnvSent {
			t.Fatalf("%s: a secret left without a .env: %+v %+v", name, order, params)
		}
	}
}

func TestDeploy_RefusesABadEnv(t *testing.T) {
	huge := strings.Repeat("A=1\n", agentwire.MaxSecretBytes/4)
	for _, c := range []struct {
		name string
		env  string
		want *refusal.Error
	}{
		{"trop gros", huge, deploy.ErrEnvTooLarge},
		{"octet nul", "A=1\x00B=2", deploy.ErrEnvInvalid},
		{"pas de l'UTF-8", "A=\xff\xfe", deploy.ErrEnvInvalid},
	} {
		b := newBench("observe,docker.deploy", fakeRuns{})
		if _, err := b.service.Deploy(context.Background(), serviceID, new(c.env), "", false); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(b.sender.sent) != 0 {
			t.Errorf("%s: an order left", c.name)
		}
	}
}

func TestDeploy_RefusesASecondDeploy_AndRedeployBeforeTheFirst(t *testing.T) {
	ctx := context.Background()
	fresh := newBench("observe,docker.deploy,docker.update", fakeRuns{})
	if _, err := fresh.service.Redeploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrNotDeployed) {
		t.Fatalf("redeploy before the first deploy: %v", err)
	}
	done := newBench("observe,docker.deploy,docker.update", fakeRuns{folder: succeededRun()})
	if _, err := done.service.Deploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrAlreadyDeployed) {
		t.Fatalf("second deploy: %v", err)
	}
	if len(fresh.sender.sent)+len(done.sender.sent) != 0 {
		t.Fatal("a refused gesture sent an order")
	}
	run, err := done.service.Redeploy(ctx, serviceID, nil, "", false)
	if err != nil || run.Kind != agentwire.KindDockerUpdate || done.sender.sent[0].Kind != agentwire.KindDockerUpdate {
		t.Fatalf("redeploy: %+v %v", run, err)
	}
}

func TestDeploy_RefusesWhenTheAgentLacksTheRight(t *testing.T) {
	b := newBench("observe", fakeRuns{})
	if _, err := b.service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrRightMissing) {
		t.Fatalf("got %v", err)
	}
	// Redéployer exige docker.update, pas docker.deploy.
	b = newBench("observe,docker.deploy", fakeRuns{folder: succeededRun()})
	if _, err := b.service.Redeploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrRightMissing) {
		t.Fatalf("got %v", err)
	}
}

// Le droit est coché mais le compte de l'agent ne peut pas l'exercer : le plan
// le dit, avec la raison, et le droit qui compte est celui du prochain geste.
// Le serveur ne refuse rien d'avance (le rapport date de l'ouverture du flux) :
// l'ordre part, l'agent le refusera avec sa raison.
func TestPlan_SaysARightCannotBeExercisedAndTheOrderStillGoes(t *testing.T) {
	ctx := context.Background()
	b := newBench("observe,docker.deploy,docker.update", fakeRuns{})
	b.machines.status.Agent.Unavailable = map[string]string{agentpolicy.CapabilityDockerDeploy: agentwire.ReasonDockerDenied}
	plan, err := b.service.Plan(ctx, serviceID)
	if err != nil || plan.Right != agentpolicy.FitUnavailable || plan.RightReason != agentwire.ReasonDockerDenied {
		t.Fatalf("plan %+v %v", plan, err)
	}
	run, err := b.service.Deploy(ctx, serviceID, nil, "", false)
	if err != nil || len(b.sender.sent) != 1 || run.ID == "" {
		t.Fatalf("an unavailable right must not stop the order: %v %+v", err, b.sender.sent)
	}

	// Redéployer juge docker.update : une raison sur docker.deploy n'y change rien.
	redeploy := newBench("observe,docker.deploy,docker.update", fakeRuns{folder: succeededRun(), last: succeededRun()})
	redeploy.machines.status.Agent.Unavailable = map[string]string{agentpolicy.CapabilityDockerDeploy: agentwire.ReasonDockerDenied}
	if plan, err = redeploy.service.Plan(ctx, serviceID); err != nil || plan.Right != agentpolicy.FitOK || plan.RightReason != "" {
		t.Fatalf("the redeploy's right is docker.update: %+v %v", plan, err)
	}
	redeploy.machines.status.Agent.Unavailable = map[string]string{agentpolicy.CapabilityDockerUpdate: agentwire.ReasonPathDenied}
	if plan, err = redeploy.service.Plan(ctx, serviceID); err != nil || plan.Right != agentpolicy.FitUnavailable || plan.RightReason != agentwire.ReasonPathDenied {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := redeploy.service.Redeploy(ctx, serviceID, nil, "", false); err != nil || len(redeploy.sender.sent) != 1 {
		t.Fatalf("redeploy with an unavailable right: %v", err)
	}

	// Un droit absent reste « missing », avec ou sans raison rapportée.
	missing := newBench("observe", fakeRuns{})
	missing.machines.status.Agent.Unavailable = map[string]string{agentpolicy.CapabilityDockerDeploy: agentwire.ReasonDockerDenied}
	if plan, err = missing.service.Plan(ctx, serviceID); err != nil || plan.Right != agentpolicy.FitMissing || plan.RightReason != "" {
		t.Fatalf("plan %+v %v", plan, err)
	}
}

func TestDeploy_PassesTheSenderRefusalsOn(t *testing.T) {
	b := newBench("observe,docker.deploy", fakeRuns{})
	b.sender.err = action.ErrMachineOffline
	if _, err := b.service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, action.ErrMachineOffline) {
		t.Fatalf("got %v", err)
	}
}

// Les noms viennent de shape des deux côtés ; reste la borne, écrite des deux.
func TestAgentLimits_AgreeWithTheDirectory(t *testing.T) {
	if agentwire.MaxDataDirs != directory.MaxUnits*agentwire.MaxDataMounts {
		t.Errorf("MaxDataDirs %d, MaxUnits %d, MaxDataMounts %d", agentwire.MaxDataDirs, directory.MaxUnits, agentwire.MaxDataMounts)
	}
}
