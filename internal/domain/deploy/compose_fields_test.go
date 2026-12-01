package deploy_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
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
	compose, dataDirs, err := deploy.Render(nextcloud())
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
// docker.deploy@2. Sinon : deploy.agent_too_old avant l'envoi, aucun run.
func TestR_B2_13_NoDeployToAnAgentWithoutDockerDeploy2(t *testing.T) {
	ctx := context.Background()
	old := map[string]machine.OrderKinds{
		"rien d'annoncé (protocole 2)": nil,
		"docker.deploy@1":              {string(agentwire.KindDockerDeploy): 1, string(agentwire.KindDockerUpdate): 1},
		"docker.update seul":           {string(agentwire.KindDockerUpdate): 2},
	}
	for name, kinds := range old {
		t.Run(name, func(t *testing.T) {
			first := newBench("observe,docker.deploy,docker.update", fakeRuns{})
			first.machines.status.Agent.OrderKinds = kinds
			_, err := first.service.Deploy(ctx, serviceID, nil)
			if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrAgentTooOld) || key != "deploy.agent_too_old" {
				t.Errorf("deploy: %v (key %q)", err, key)
			}
			redeploy := newBench("observe,docker.deploy,docker.update", fakeRuns{folder: succeededRun(), last: succeededRun()})
			redeploy.machines.status.Agent.OrderKinds = kinds
			if _, err := redeploy.service.Redeploy(ctx, serviceID, nil); !errors.Is(err, deploy.ErrAgentTooOld) {
				t.Errorf("redeploy: %v", err)
			}
			if sent := len(first.sender.sent) + len(redeploy.sender.sent); sent != 0 {
				t.Errorf("%d orders sent to an agent too old", sent)
			}
		})
	}
	t.Run("docker.deploy@2", func(t *testing.T) {
		b := newBench("observe,docker.deploy,docker.update", fakeRuns{})
		b.machines.status.Agent.OrderKinds = machine.OrderKinds{string(agentwire.KindDockerDeploy): 2, string(agentwire.KindDockerUpdate): 2}
		if _, err := b.service.Deploy(ctx, serviceID, nil); err != nil || len(b.sender.sent) != 1 {
			t.Fatalf("deploy to an agent that announces docker.deploy@2: %v, sent %d", err, len(b.sender.sent))
		}
	})
	// L'agent de ce binaire reçoit les déploiements de son serveur.
	if !agentwire.AnnouncedKinds().Announces(string(agentwire.KindDockerDeploy), 2) {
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
	compose, _, err := deploy.Render(service)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"environment:", `DB_HOST: "db"`, "expose:", "depends_on:", "condition: service_healthy", "healthcheck:", "- CMD\n", "- pg_isready"} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("%q missing:\n%s", want, compose)
		}
	}
}

// Seuls ${address} et ${proxy_subnet} s'écrivent dans la déclaration ; le
// serveur les remplace au rendu. Tant que D5 ne donne ni l'adresse ni le
// réseau du proxy, le rendu refuse avec sa clé : le marqueur n'est ni
// laissé ni effacé, et aucun fichier ne part.
func TestRender_RefusesAddressAndProxySubnetUntilD5GivesThem(t *testing.T) {
	for _, value := range []string{"https://${address}/", "${proxy_subnet}"} {
		service := nextcloud()
		service.Units[0] = withUnitFields(service.Units[0], unitFields{Env: map[string]string{"A": value, "PLAIN": "x"}})
		compose, _, err := deploy.Render(service)
		if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrEnvMarkerUnknown) || key != "deploy.env_marker_unknown" || compose != nil {
			t.Errorf("%q: %v (key %q)\n%s", value, err, key, compose)
		}
	}
}

// Un « $ » qui n'est pas l'un des deux est refusé avec la clé de l'annuaire,
// même s'il a échappé à la déclaration (annuaire écrit à la main, apply).
func TestRender_RefusesAnyOtherDollar(t *testing.T) {
	for _, value := range []string{"${DB_PASSWORD}", "$DB_PASSWORD", "$$", "${address", "${ADDRESS}", "${address:-x}", "${proxy_subnet}${HOME}"} {
		service := nextcloud()
		service.Units[0] = withUnitFields(service.Units[0], unitFields{Env: map[string]string{"A": value}})
		compose, _, err := deploy.Render(service)
		if _, keyed := refusal.KeyOf(err); err == nil || !keyed {
			t.Errorf("%q: %v\n%s", value, err, compose)
		}
	}
}
