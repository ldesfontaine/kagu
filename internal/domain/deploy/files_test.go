package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le doré du rendu par fichier (agentwire, cas per-file) : le serveur rend
// les mêmes octets que ceux que l'agent rejuge.
const perFileGolden = "../../wire/agentwire/testdata/compose/files/per-file.yml"

// site : le service du cas per-file, tel que l'annuaire le lit.
func site(t *testing.T) directory.Service {
	t.Helper()
	service := directory.Service{
		ID: "svc_1", MachineID: "m1", Name: "site", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "site",
		Mode: directory.ModeManaged, Life: directory.LifeDeclared, Folder: "site",
		Units: []directory.Unit{
			{ID: "unt_web", ServiceID: "svc_1", Name: "web", Kind: directory.UnitContainer, Image: "nginx", Version: "1.27.2", Ports: []string{"8080:80"}},
			{ID: "unt_db", ServiceID: "svc_1", Name: "db", Kind: directory.UnitContainer, Image: "postgres", Version: "16.4"},
		},
	}
	withUnitFiles(&service.Units[0],
		directory.FileDefinition{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "events {}\nhttp {\n  server { listen 80; location / { return 200 'version 1'; } }\n}\n"},
		directory.FileDefinition{Name: "mime.types", Path: "/etc/nginx/mime.types", Content: "types { text/html html; }\n"})
	return service
}

// R-D4-2 : le serveur rend le compose.yml que l'agent rejuge, octet pour
// octet : le doré est partagé.
func TestR_D4_2_TheServerRendersTheSharedGolden(t *testing.T) {
	compose, _, err := deploy.Render(site(t), "")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(perFileGolden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(compose, want) {
		t.Fatalf("the server renders another file:\n%s\n---\n%s", compose, want)
	}
}

// R-D2-1 (D4 §5) : une version cite ses fichiers par empreinte, jamais par
// contenu ; le contenu est dans file_contents, une fois.
func TestR_D2_1_AReleaseCitesItsFilesByDigest(t *testing.T) {
	service := site(t)
	snapshot, err := deploy.SnapshotOf(service.Definition(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"listen 80", "text/html"} {
		if bytes.Contains(snapshot, []byte(content)) {
			t.Fatalf("the snapshot carries a content: %s", snapshot)
		}
	}
	for _, digest := range []string{
		testkit.SHA256Hex([]byte("events {}\nhttp {\n  server { listen 80; location / { return 200 'version 1'; } }\n}\n")),
		testkit.SHA256Hex([]byte("types { text/html html; }\n")),
	} {
		if !bytes.Contains(snapshot, []byte(digest)) {
			t.Fatalf("the snapshot does not cite %s: %s", digest, snapshot)
		}
	}
	if !strings.Contains(string(snapshot), "/etc/nginx/nginx.conf") {
		t.Fatalf("the snapshot lacks the file's path: %s", snapshot)
	}
}

// withUnitFiles pose les fichiers déclarés d'une unité lue de l'annuaire,
// empreinte et taille comprises, comme l'annuaire les lit.
func withUnitFiles(unit *directory.Unit, files ...directory.FileDefinition) {
	for position, file := range files {
		unit.Files = append(unit.Files, directory.File{
			Name: file.Name, Path: file.Path, Content: file.Content, SHA256: testkit.SHA256Hex([]byte(file.Content)),
			Size: len(file.Content), Refs: []string{}, Position: position,
		})
	}
}

// R-D4-2 : l'ordre porte chaque fichier déclaré, son unité, son empreinte et
// son contenu ; le compose.yml les monte et l'agent rejuge les deux ensemble
// (agentwire.CheckFiles, CheckCompose). Le journal du run ne nomme aucun
// contenu.
func TestR_D4_2_TheOrderCarriesTheFilesTheComposeMounts(t *testing.T) {
	service := nextcloud()
	withUnitFiles(&service.Units[0], directory.FileDefinition{Name: "php.ini", Path: "/usr/local/etc/php/php.ini", Content: "memory_limit = 512M\n"})
	sender := &fakeSender{}
	machines := &fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	b := deploy.New(fakeServices{service: service}, nil, machines, &fakeRuns{}, nil, nil, sender, slog.New(slog.DiscardHandler))
	if _, err := b.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	var params agentwire.DockerParams
	if err := agentwire.StrictDecode(sender.sent[0].Params, &params); err != nil {
		t.Fatal(err)
	}
	want := agentwire.OrderFile{Unit: "app", Name: "php.ini", SHA256: testkit.SHA256Hex([]byte("memory_limit = 512M\n")), Content: []byte("memory_limit = 512M\n"), Refs: []string{}}
	if len(params.Files) != 1 || !reflect.DeepEqual(params.Files[0], want) {
		t.Fatalf("files %+v", params.Files)
	}
	if err := agentwire.CheckFiles(params.Files); err != nil {
		t.Fatal(err)
	}
	if err := agentwire.CheckCompose(params.Compose, params.Project, params.ServiceID, params.DataDirs, params.Files); err != nil {
		t.Fatalf("the agent refuses the order: %v\n%s", err, params.Compose)
	}
}

// FIX-ARB89-OLDAGENT, ARB-97 : un agent qui annonce @2 ne reçoit aucun
// déploiement (il lit files sans l'annoncer) : deploy.agent_too_old avant
// l'envoi et avant que le dossier se fige, avec ou sans fichier.
func TestDeploy_FilesNeverReachAnAgentBeforeFiles(t *testing.T) {
	ctx := context.Background()
	beforeFiles := machine.OrderKinds{
		string(agentwire.KindDockerDeploy): 2,
		string(agentwire.KindDockerUpdate): 2,
	}
	t.Run("with files to an agent before files", func(t *testing.T) {
		service, declarations, sender := folderBench(site(t), beforeFiles)
		_, err := service.Deploy(ctx, "svc_1", nil, "", false)
		if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrAgentTooOld) || key != "deploy.agent_too_old" {
			t.Fatalf("deploy with files to an agent before files: %v (key %q)", err, key)
		}
		if len(sender.sent)+len(declarations.managed) != 0 {
			t.Fatalf("sent %d, managed %v", len(sender.sent), declarations.managed)
		}
	})
	t.Run("without file to the same agent", func(t *testing.T) {
		service, declarations, sender := folderBench(wordpress(), beforeFiles)
		_, err := service.Deploy(ctx, serviceID, nil, "", false)
		if key, _ := refusal.KeyOf(err); !errors.Is(err, deploy.ErrAgentTooOld) || key != "deploy.agent_too_old" {
			t.Fatalf("deploy without file to an agent before files: %v (key %q)", err, key)
		}
		if len(sender.sent)+len(declarations.managed) != 0 {
			t.Fatalf("sent %d, managed %v", len(sender.sent), declarations.managed)
		}
	})
	t.Run("with files to the current agent", func(t *testing.T) {
		current, _, sender := folderBench(site(t), agentwire.AnnouncedKinds())
		if _, err := current.Deploy(ctx, "svc_1", nil, "", false); err != nil || len(sender.sent) != 1 {
			t.Fatalf("deploy with files to a current agent: %v, sent %d", err, len(sender.sent))
		}
		var params agentwire.DockerParams
		if err := json.Unmarshal(sender.sent[0].Params, &params); err != nil || len(params.Files) != 2 {
			t.Fatalf("the order carries %d files: %v", len(params.Files), err)
		}
	})
}
