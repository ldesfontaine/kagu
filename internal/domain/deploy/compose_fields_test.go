package deploy_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// unitFields : les quatre champs de T06-08, posés sur une unité par
// withUnitFields.
type unitFields struct {
	Env       map[string]string
	Expose    []string
	DependsOn []string
	Health    *agentwire.ComposeHealth
}

func withUnitFields(unit directory.Unit, fields unitFields) directory.Unit {
	unit.Env, unit.Expose, unit.DependsOn, unit.Health = fields.Env, fields.Expose, fields.DependsOn, fields.Health
	return unit
}

// Le doré d'agentwire que le serveur doit rendre de nextcloud() : les mêmes
// valeurs que testdata/compose/nextcloud.json.
var nextcloudGolden = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "nextcloud.yml")

// readNextcloudGolden : le fichier entier, ce que l'opérateur lit à l'écran
// et ce que l'agent écrit sur la machine.
func readNextcloudGolden(t *testing.T) string {
	t.Helper()
	golden, err := os.ReadFile(nextcloudGolden)
	if err != nil {
		t.Fatal(err)
	}
	return string(golden)
}

// R-D1-5, côté serveur : une unité sans champ nouveau rend les octets
// d'aujourd'hui, ceux que l'agent relit dans le même fichier.
func TestR_D1_5_AUnitWithoutNewFieldRendersTodaysBytes(t *testing.T) {
	golden := readNextcloudGolden(t)
	compose, dataDirs, err := deploy.Render(nextcloud(), "")
	if err != nil {
		t.Fatal(err)
	}
	if string(compose) != golden {
		t.Fatalf("the server renders other bytes than %s:\n%s", nextcloudGolden, compose)
	}
	if len(dataDirs) != 1 || dataDirs[0] != "app" {
		t.Fatalf("data dirs %v", dataDirs)
	}
}

// R-B2-13 : le serveur n'envoie un déploiement qu'à un agent qui annonce
// docker.deploy et docker.update au numéro courant (ARB-104). Sinon :
// deploy.agent_too_old avant l'envoi, aucun run.
func TestR_B2_13_NoDeployToAnAgentBelowTheCurrentRevision(t *testing.T) {
	ctx := context.Background()
	old := map[string]machine.OrderKinds{
		"rien d'annoncé (protocole 2)":    nil,
		"docker.deploy@1":                 {string(agentwire.KindDockerDeploy): 1, string(agentwire.KindDockerUpdate): 1},
		"docker.update seul":              {string(agentwire.KindDockerUpdate): agentwire.DockerDeployRevision},
		"@2 des deux genres":              {string(agentwire.KindDockerDeploy): 2, string(agentwire.KindDockerUpdate): 2},
		"docker.deploy@3,docker.update@3": {string(agentwire.KindDockerDeploy): 3, string(agentwire.KindDockerUpdate): 3},
		"docker.deploy@4,docker.update@3": {string(agentwire.KindDockerDeploy): 4, string(agentwire.KindDockerUpdate): 3},
		"docker.deploy@6,docker.update@6": {string(agentwire.KindDockerDeploy): 6, string(agentwire.KindDockerUpdate): 6},
		"docker.deploy@7,docker.update@7": {string(agentwire.KindDockerDeploy): 7, string(agentwire.KindDockerUpdate): 7},
		"docker.deploy@8,docker.update@8": {string(agentwire.KindDockerDeploy): 8, string(agentwire.KindDockerUpdate): 8},
	}
	for name, kinds := range old {
		t.Run(name, func(t *testing.T) {
			first := newBench("observe,docker.deploy,docker.update", fakeRuns{})
			first.machines.status.Agent.OrderKinds = kinds
			_, err := first.service.Deploy(ctx, serviceID, nil, "", false)
			if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrAgentTooOld) || key != "deploy.agent_too_old" {
				t.Errorf("deploy: %v (key %q)", err, key)
			}
			if want := fmt.Sprintf("docker.deploy@%d", agentwire.DockerDeployRevision); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("the refusal does not name %s: %v", want, err)
			}
			redeploy := newBench("observe,docker.deploy,docker.update", fakeRuns{folder: succeededRun(), last: succeededRun()})
			redeploy.machines.status.Agent.OrderKinds = kinds
			if _, err := redeploy.service.Redeploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrAgentTooOld) {
				t.Errorf("redeploy: %v", err)
			}
			if sent := len(first.sender.sent) + len(redeploy.sender.sent); sent != 0 {
				t.Errorf("%d orders sent to an agent too old", sent)
			}
		})
	}
	t.Run("au numéro courant", func(t *testing.T) {
		b := newBench("observe,docker.deploy,docker.update", fakeRuns{})
		b.machines.status.Agent.OrderKinds = machine.OrderKinds{string(agentwire.KindDockerDeploy): agentwire.DockerDeployRevision, string(agentwire.KindDockerUpdate): agentwire.DockerDeployRevision}
		if _, err := b.service.Deploy(ctx, serviceID, nil, "", false); err != nil || len(b.sender.sent) != 1 {
			t.Fatalf("deploy to an agent at the current revision: %v, sent %d", err, len(b.sender.sent))
		}
	})
	// L'agent de ce binaire reçoit les déploiements de son serveur.
	if !agentwire.AnnouncedKinds().Announces(string(agentwire.KindDockerDeploy), agentwire.DockerDeployRevision) {
		t.Errorf("this agent announces %s", agentwire.AnnouncedKinds().Format())
	}
}

// Le serveur passe les quatre champs de l'annuaire au rendu : rien ne se
// perd entre la déclaration et le fichier.
func TestRender_PassesTheFourFields(t *testing.T) {
	service := nextcloud()
	service.Units[0] = withUnitFields(service.Units[0], unitFields{
		Env: map[string]string{"DB_HOST": "db"}, Expose: []string{"9000"}, DependsOn: []string{"db"},
	})
	service.Units[1] = withUnitFields(service.Units[1], unitFields{
		Health: &agentwire.ComposeHealth{Test: []string{"pg_isready", "-U", "postgres"}, IntervalSeconds: 10, TimeoutSeconds: 5, Retries: 5},
	})
	compose, _, err := deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"environment:", `DB_HOST: "db"`, "expose:", "depends_on:", "condition: service_healthy", "healthcheck:", "- CMD\n", "- pg_isready"} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("%q missing:\n%s", want, compose)
		}
	}
}

// Le doré de ${address} : celui d'agentwire, que l'agent relit (R-D1-2) et que
// le serveur rend ici, octet pour octet.
var addressGolden = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "fields", "address.yml")

func withAddressMarker(value string) directory.Service {
	service := nextcloud()
	service.Units[0] = withUnitFields(service.Units[0], unitFields{Env: map[string]string{"URL": value, "PLAIN": "x"}})
	return service
}

// R-D1-3 : le serveur remplace ${address} par l'hôte de la première adresse ;
// le fichier rendu n'a aucun « $ », ni marqueur ni valeur vide.
func TestR_D1_3_RendersTheAddressAndTheFileHasNoDollar(t *testing.T) {
	compose, _, err := deploy.Render(withAddressMarker("https://${address}/ou/${address}"), "cloud.example.org")
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Compare(t, addressGolden, string(compose))
	if strings.ContainsRune(string(compose), '$') {
		t.Fatalf("a $ in the rendered file:\n%s", compose)
	}
	if !strings.Contains(string(compose), `URL: "https://cloud.example.org/ou/cloud.example.org"`) {
		t.Fatalf("the address is not in the file:\n%s", compose)
	}
}

// Le rendu ne change pas l'annuaire : la déclaration garde son marqueur.
func TestR_D1_3_RenderLeavesTheDeclarationAlone(t *testing.T) {
	service := withAddressMarker("https://${address}")
	if _, _, err := deploy.Render(service, "cloud.example.org"); err != nil {
		t.Fatal(err)
	}
	if got := service.Units[0].Env["URL"]; got != "https://${address}" {
		t.Fatalf("the declaration was rewritten: %q", got)
	}
}

// Sans adresse, ${address} n'a pas de valeur : refus avec sa clé, aucun
// fichier, jamais le marqueur ni une valeur vide. ${proxy_subnet} n'en a pas
// tant qu'aucune unité ne rejoint le réseau du proxy, même quand le service a
// une adresse (sa valeur : TestR_D5_15_TheDrawn28IsRenderedHeldAndCarriedByTheOrder).
func TestR_D1_3_RefusesAMarkerWithoutValue(t *testing.T) {
	cases := []struct{ name, value, address string }{
		{"adresse absente", "https://${address}/", ""},
		{"adresse absente, deux fois", "${address}${address}", ""},
		{"réseau du proxy", "${proxy_subnet}", "cloud.example.org"},
		{"réseau du proxy avec adresse", "${address} ${proxy_subnet}", "cloud.example.org"},
	}
	for _, c := range cases {
		compose, _, err := deploy.Render(withAddressMarker(c.value), c.address)
		if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrEnvMarkerUnknown) || key != "deploy.env_marker_unknown" || compose != nil {
			t.Errorf("%s: %v (key %q)\n%s", c.name, err, key, compose)
		}
	}
}

// Sans marqueur, l'adresse du service ne change rien au fichier.
func TestR_D1_3_AnAddressWithoutMarkerChangesNothing(t *testing.T) {
	with, _, err := deploy.Render(nextcloud(), "cloud.example.org")
	if err != nil || string(with) != readNextcloudGolden(t) {
		t.Fatalf("%v\n%s", err, with)
	}
}

// Le plan prend la première adresse du service ; sans adresse, il refuse et
// aucun ordre ne part.
func TestR_D1_3_ThePlanUsesTheFirstAddressAndWithoutOneNothingLeaves(t *testing.T) {
	ctx := context.Background()
	service := withAddressMarker("https://${address}")
	machines := fakeMachines{status: activeMachine("observe,docker.deploy")}
	addressed := deploy.New(fakeServices{service: service, addresses: []directory.Address{
		{Host: "cloud.example.org", Path: "/"}, {Host: "zzz.example.org", Path: "/"},
	}}, nil, machines, fakeRuns{}, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
	plan, err := addressed.Plan(ctx, serviceID)
	if err != nil || plan.Address != "cloud.example.org" || !strings.Contains(plan.Compose, `URL: "https://cloud.example.org"`) {
		t.Fatalf("plan %+v %v", plan, err)
	}

	sender := &fakeSender{}
	bare := deploy.New(fakeServices{service: service}, nil, machines, fakeRuns{}, nil, sender, slog.New(slog.DiscardHandler))
	if _, err := bare.Plan(ctx, serviceID); !errors.Is(err, deploy.ErrEnvMarkerUnknown) {
		t.Fatalf("plan without address: %v", err)
	}
	if _, err := bare.Deploy(ctx, serviceID, nil, "", false); !errors.Is(err, deploy.ErrEnvMarkerUnknown) || len(sender.sent) != 0 {
		t.Fatalf("deploy without address: %v, sent %d", err, len(sender.sent))
	}
}

// Un « $ » qui n'est pas l'un des deux est refusé avec la clé de l'annuaire,
// même s'il a échappé à la déclaration (annuaire écrit à la main, apply).
func TestRender_RefusesAnyOtherDollar(t *testing.T) {
	for _, value := range []string{"${DB_PASSWORD}", "$DB_PASSWORD", "$$", "${address", "${ADDRESS}", "${address:-x}", "${proxy_subnet}${HOME}"} {
		service := nextcloud()
		service.Units[0] = withUnitFields(service.Units[0], unitFields{Env: map[string]string{"A": value}})
		compose, _, err := deploy.Render(service, "")
		if _, keyed := refusal.KeyOf(err); err == nil || !keyed {
			t.Errorf("%q: %v\n%s", value, err, compose)
		}
	}
}
