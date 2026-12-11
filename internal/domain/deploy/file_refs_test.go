package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-33 (PREP-T06-33.md) : avant envoi, le serveur refuse une référence
// d'un fichier déclaré à un nom qui n'est pas une variable secrète déclarée
// du service (D3 §5 « Serveur ») : la variable a pu être retirée après
// l'enregistrement du fichier. L'ordre porte le contenu déclaré, jamais une
// valeur.

// Le refus est la sentinelle de l'annuaire (un fait d'un autre domaine se
// refuse avec sa sentinelle), P4.
const refUnknownKey = "directory.file_ref_unknown"

// Un mot de passe de test, pas un secret.
const refServerWitness = "TEMOIN-7f3a9c2e51-serveur" // gitleaks:allow

const citingContent = "account default\npassword {{kagu:SMTP_PASSWORD}}\n# Host $host;\n"

// orderFiles : ce que l'ordre porte de chaque fichier (D4 §5).
type orderFiles struct {
	Files []struct {
		Unit    string   `json:"unit"`
		Name    string   `json:"name"`
		SHA256  string   `json:"sha256"`
		Content []byte   `json:"content"`
		Refs    []string `json:"refs"`
	} `json:"files"`
}

// citingService : nextcloud, avec SMTP_PASSWORD déclaré et un fichier de app
// qui cite content.
func withSecretNames(service *directory.Service, names ...string) {
	for _, name := range names {
		service.Variables = append(service.Variables, directory.ServiceVariable{
			Variable: directory.Variable{Name: name, Birth: directory.BirthTyped, Aliases: []string{}, Source: directory.SourceOperator},
			Declared: true,
		})
	}
}

// withFileOn ajoute à l'unité un fichier déclaré, avec ses refs et son
// empreinte comme l'annuaire les garde.
func withFileOn(service *directory.Service, unitIndex int, name, path, content string) {
	unit := &service.Units[unitIndex]
	unit.Files = append(unit.Files, directory.File{
		Name: name, Path: path, Content: content, SHA256: testkit.SHA256Hex([]byte(content)),
		Size: len(content), Refs: agentwire.FileRefs(content), Position: len(unit.Files),
	})
}

// deployWithSecret déploie en posant une valeur.
func deployWithSecret(service *deploy.Service, serviceID, name, value string) (action.Run, error) {
	return service.Deploy(context.Background(), serviceID, map[string]string{name: value}, "", false)
}

func citingService(t *testing.T, content string) directory.Service {
	t.Helper()
	service := nextcloud()
	withSecretNames(&service, "SMTP_PASSWORD")
	withFileOn(&service, 0, "msmtprc", "/etc/msmtprc", content)
	return service
}

func benchFor(service directory.Service, runs *fakeRuns) (*deploy.Service, *fakeSender) {
	sender := &fakeSender{}
	machines := &fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	return deploy.New(fakeServices{service: service}, nil, machines, runs, nil, sender, slog.New(slog.DiscardHandler)), sender
}

// R-D4-5, D3 §5 : une référence à un nom inconnu est refusée avant tout
// ordre : Déployer, Redéployer, et la montée de version avant qu'elle
// n'écrive la nouvelle version dans l'annuaire.
func TestR_D4_5_TheServerRefusesAnUnknownReferenceBeforeSending(t *testing.T) {
	ctx := context.Background()
	t.Run("deploy", func(t *testing.T) {
		service, sender := benchFor(citingService(t, "{{kagu:ABSENT}}"), &fakeRuns{})
		_, err := service.Deploy(ctx, serviceID, nil, "", false)
		if key, _ := refusal.KeyOf(err); key != refUnknownKey {
			t.Fatalf("err %v, want %s", err, refUnknownKey)
		}
		if len(sender.sent) != 0 {
			t.Fatalf("an order left: %+v", sender.sent)
		}
	})
	t.Run("redeploy", func(t *testing.T) {
		declared := citingService(t, "ok {{kagu:SMTP_PASSWORD}}, then {{kagu:ABSENT}}")
		declared.Life = directory.LifeRunning
		service, sender := benchFor(declared, &fakeRuns{folder: succeededRun(), last: succeededRun()})
		_, err := service.Redeploy(ctx, serviceID, nil, "", false)
		if key, _ := refusal.KeyOf(err); key != refUnknownKey {
			t.Fatalf("err %v, want %s", err, refUnknownKey)
		}
		if len(sender.sent) != 0 {
			t.Fatalf("an order left: %+v", sender.sent)
		}
	})
	t.Run("upgrade writes no version", func(t *testing.T) {
		service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) {
			withSecretNames(&w.service, "SMTP_PASSWORD")
			withFileOn(&w.service, 0, "msmtprc", "/etc/msmtprc", "{{kagu:ABSENT}}")
		})
		_, err := service.Upgrade(ctx, dbUnitID, "16.5")
		if key, _ := refusal.KeyOf(err); key != refUnknownKey {
			t.Fatalf("err %v, want %s", err, refUnknownKey)
		}
		if len(w.calls) != 0 {
			t.Fatalf("calls %v: the version was written or an order left before the refusal", w.calls)
		}
	})
	t.Run("a known reference leaves", func(t *testing.T) {
		service, sender := benchFor(citingService(t, citingContent), &fakeRuns{})
		if _, err := service.Deploy(ctx, serviceID, nil, "", false); err != nil {
			t.Fatal(err)
		}
		if len(sender.sent) != 1 {
			t.Fatalf("orders %+v", sender.sent)
		}
	})
}

// R-D4-5 : l'ordre porte le fichier déclaré, {{kagu:NOM}} compris, ses refs
// et l'empreinte du contenu déclaré. La valeur ne part que dans le secret de
// l'ordre, jamais dans ses paramètres (gardés avec le run, 90 jours).
func TestR_D4_5_TheOrderCarriesTheDeclaredFileNeverAValue(t *testing.T) {
	service, sender := benchFor(citingService(t, citingContent), &fakeRuns{})
	if _, err := deployWithSecret(service, serviceID, "SMTP_PASSWORD", refServerWitness); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 {
		t.Fatalf("orders %+v", sender.sent)
	}
	order := sender.sent[0]
	if bytes.Contains(order.Params, []byte(refServerWitness)) {
		t.Fatalf("the value is in the params: %s", order.Params)
	}
	if !bytes.Contains(order.Secret, []byte(refServerWitness)) {
		t.Fatalf("the value is not in the secret of the order")
	}
	var params orderFiles
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.Files) != 1 {
		t.Fatalf("files %+v", params.Files)
	}
	file := params.Files[0]
	if file.Unit != "app" || file.Name != "msmtprc" || string(file.Content) != citingContent {
		t.Fatalf("file %+v", file)
	}
	if file.SHA256 != testkit.SHA256Hex([]byte(citingContent)) {
		t.Fatalf("digest %q is not the one of the declared content", file.SHA256)
	}
	if !slices.Equal(file.Refs, []string{"SMTP_PASSWORD"}) {
		t.Fatalf("refs %q", file.Refs)
	}
}
