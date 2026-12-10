package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// T06-26 (PREP-T06-26.md) : le serveur dit à l'agent ce qui se tire. Chaque
// variable birth = generated de la déclaration part dans
// env_change.generate (nom, alias, tireur, longueur), sans valeur et sans
// secret ; une saisie n'y va jamais.

// sentGenerate est env_change.generate tel que les paramètres le portent (la
// forme de D3 §5), lu à part pour que le test dise le JSON, pas le type.
type sentGenerate struct {
	Name      string   `json:"name"`
	Aliases   []string `json:"aliases"`
	Generator string   `json:"generator"`
	Length    int      `json:"length"`
}

func generateOf(t *testing.T, params json.RawMessage) []sentGenerate {
	t.Helper()
	var decoded struct {
		EnvChange *struct {
			Generate []sentGenerate `json:"generate"`
		} `json:"env_change"`
	}
	if err := json.Unmarshal(params, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.EnvChange == nil {
		return nil
	}
	return decoded.EnvChange.Generate
}

// serviceWithSecrets : nextcloud(), avec un secret tiré à alias, un second
// tiré, et un secret saisi déjà posé sur la machine.
func serviceWithSecrets() directory.Service {
	service := nextcloud()
	for _, variable := range []directory.Variable{
		{Name: "SMTP_PASSWORD", Birth: directory.BirthTyped},
		{Name: "DB_PASSWORD", Required: true, Birth: directory.BirthGenerated, Generator: directory.GeneratorPassword, Length: 32, Aliases: []string{"POSTGRES_PASSWORD"}},
		{Name: "APP_KEY", Birth: directory.BirthGenerated, Generator: directory.GeneratorBase64URL, Length: 43},
	} {
		variable.Source = directory.SourceOperator
		service.Variables = append(service.Variables, directory.ServiceVariable{Variable: variable, Declared: true})
	}
	return service
}

// deployWithoutValues déploie (ou redéploie) sans aucune saisie.
func deployWithoutValues(ctx context.Context, s *deploy.Service, serviceID string, redeploy bool) (action.Run, error) {
	if redeploy {
		return s.Redeploy(ctx, serviceID, nil, "", false)
	}
	return s.Deploy(ctx, serviceID, nil, "", false)
}

// R-D3-3 : un déploiement sans aucune saisie demande à l'agent de tirer
// chaque variable générée, triée par nom ; aucun secret ne part ; une
// variable saisie n'est pas dans generate ; une obligatoire qui se tire
// n'est pas refusée (R-D3-8 : « qui manque et ne se tire pas »).
func TestR_D3_3_TheServerAsksTheAgentToDrawWhatIsGenerated(t *testing.T) {
	for name, redeploy := range map[string]bool{"Déployer": false, "Redéployer": true} {
		t.Run(name, func(t *testing.T) {
			runs := fakeRuns{}
			if redeploy {
				runs.folder = succeededRun()
			}
			b := newBenchFor(serviceWithSecrets(), "observe,docker.deploy,docker.update", runs)
			if _, err := deployWithoutValues(context.Background(), b.service, serviceID, redeploy); err != nil {
				t.Fatal(err)
			}
			if len(b.sender.sent) != 1 {
				t.Fatalf("%d orders sent", len(b.sender.sent))
			}
			order := b.sender.sent[0]
			want := []sentGenerate{
				{Name: "APP_KEY", Generator: "base64url", Length: 43},
				{Name: "DB_PASSWORD", Aliases: []string{"POSTGRES_PASSWORD"}, Generator: "password", Length: 32},
			}
			if got := generateOf(t, order.Params); !reflect.DeepEqual(got, want) {
				t.Fatalf("env_change.generate = %+v, want %+v\n%s", got, want, order.Params)
			}
			if order.Secret != nil || order.SecretLabel != "" {
				t.Fatalf("a secret left without any value typed: %+v", order)
			}
			if bytes.Contains(order.Params, []byte("SMTP_PASSWORD")) {
				t.Fatalf("a typed secret is asked to be drawn: %s", order.Params)
			}
		})
	}
}

// Sans variable générée, generate n'est pas dans l'ordre : les octets des
// paramètres d'un service sans secret ne changent pas (StrictDecode).
func TestR_D3_3_WithoutGeneratedVariableTheOrderAsksNothingToDraw(t *testing.T) {
	b := newBench("observe,docker.deploy", fakeRuns{})
	if _, err := deployWithoutValues(context.Background(), b.service, serviceID, false); err != nil {
		t.Fatal(err)
	}
	if got := generateOf(t, b.sender.sent[0].Params); got != nil {
		t.Fatalf("env_change.generate = %+v", got)
	}
	if bytes.Contains(b.sender.sent[0].Params, []byte(`"generate"`)) {
		t.Fatalf("an empty generate travels: %s", b.sender.sent[0].Params)
	}
}
