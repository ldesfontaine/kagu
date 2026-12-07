package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// T08-01 : `apply --model <dossier> --machine <nom> --name <nom>` lit le
// modèle chez l'opérateur, en fait un fichier d'apply v2 et l'envoie au
// serveur comme n'importe quel fichier : le plan est celui du serveur
// (PREP-T08-01.md §3, étape 5). Le modèle refusé ne part jamais.

const modelDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

const commandModel = `model: 1
name: demo
version: 2
title: Demo
summary: Un modèle d'essai.
category: security
nature: application
service:
  units:
    - name: app
      image: docker.io/example/demo
      version: "1.32.7"
      digest: ` + modelDigest + `
      updates: watch
`

const planOfTheModel = `{"language": "fr", "file_hash": "sha256:1a2b3c4d5e6f7a8b9c0d", "prune": false, "plan_hash": "sha256:plan9", "applicable": true,
  "summary": {"create": 2, "update": 0, "delete": 0, "unchanged": 0, "unmanaged": 0},
  "changes": [
    {"action": "create", "kind": "project", "id": "", "name": "demo", "fields": [], "notes": [], "carries": []},
    {"action": "create", "kind": "service", "id": "", "name": "app-1/wiki", "fields": [], "notes": [], "carries": []}
  ], "unmanaged": [], "problems": []}`

// planRecorder répond au plan et garde les fichiers qu'on lui envoie.
type planRecorder struct {
	mu    sync.Mutex
	files []string
}

func (p *planRecorder) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/manifest/plan", func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		p.mu.Lock()
		p.files = append(p.files, request["file"].(string))
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, planOfTheModel)
	})
	return mux
}

func (p *planRecorder) received() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.files...)
}

func writeModelFolder(t *testing.T, content string) string {
	t.Helper()
	dir := shortDir(t)
	if err := os.WriteFile(filepath.Join(dir, "model.yml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runModelApply lance la commande sans fichier : seul le modèle est nommé.
func runModelApply(t *testing.T, recorder *planRecorder, args ...string) (string, error) {
	t.Helper()
	configPath, stateDir := writeShortConfig(t)
	serveOnControlSocket(t, stateDir, recorder.handler())
	var out bytes.Buffer
	err := applyCommand(append([]string{"-config", configPath}, args...), strings.NewReader(""), &out, false, false)
	return out.String(), err
}

func TestApplyCommand_ModelDeclaresTheServiceWithTheFullPlan(t *testing.T) {
	recorder := &planRecorder{}
	dir := writeModelFolder(t, commandModel)
	out, err := runModelApply(t, recorder, "-dry-run", "--model", dir, "--machine", "app-1", "--name", "wiki")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := recorder.received()
	if len(files) != 1 {
		t.Fatalf("le serveur devait recevoir un fichier, il en a reçu %d", len(files))
	}
	file, problems := manifest.Parse([]byte(files[0]))
	if len(problems) > 0 {
		t.Fatalf("le fichier envoyé ne se relit pas : %+v\n%s", problems, files[0])
	}
	var found bool
	for _, project := range file.Projects {
		for _, environment := range project.Environments {
			for _, service := range environment.Services {
				if service.Name == "wiki" && service.Machine == "app-1" && len(service.Units) == 1 && service.Units[0].Digest == modelDigest {
					found = true
				}
			}
		}
	}
	if !found {
		t.Errorf("le service « wiki » de la machine « app-1 » manque au fichier envoyé :\n%s", files[0])
	}
	for _, want := range []string{"projet demo", "service app-1/wiki", "Simulation : rien n'est écrit."} {
		if !strings.Contains(out, want) {
			t.Errorf("la sortie ne montre pas %q :\n%s", want, out)
		}
	}
}

// Un modèle refusé ne part pas : la commande cite la ligne et sort en 2.
func TestApplyCommand_AnInvalidModelNeverReachesTheServer(t *testing.T) {
	cases := map[string]string{
		"latest":      strings.Replace(commandModel, `"1.32.7"`, "latest", 1),
		"no digest":   strings.Replace(commandModel, "      digest: "+modelDigest+"\n", "", 1),
		"unknown key": strings.Replace(commandModel, "nature: application\n", "nature: application\nlicence: AGPL\n", 1),
		"games":       strings.Replace(commandModel, "category: security", "category: games", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := &planRecorder{}
			out, err := runModelApply(t, recorder, "--model", writeModelFolder(t, content), "--machine", "app-1", "--name", "wiki")
			if exitCode(err) != 2 {
				t.Fatalf("code de sortie %d, attendu 2 : %v\n%s", exitCode(err), err, out)
			}
			if got := recorder.received(); len(got) != 0 {
				t.Errorf("un modèle refusé est parti au serveur : %v", got)
			}
			message := out
			if err != nil {
				message += err.Error()
			}
			if !strings.Contains(strings.ToLower(message), "ligne") {
				t.Errorf("le refus doit citer la ligne : %q", message)
			}
		})
	}
}

func TestApplyCommand_ModelNeedsAMachineAndAName(t *testing.T) {
	dir := writeModelFolder(t, commandModel)
	for name, args := range map[string][]string{
		"no machine": {"--model", dir, "--name", "wiki"},
		"no name":    {"--model", dir, "--machine", "app-1"},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := &planRecorder{}
			_, err := runModelApply(t, recorder, args...)
			if exitCode(err) != 2 || err == nil {
				t.Fatalf("code de sortie %d, attendu 2 : %v", exitCode(err), err)
			}
			if !strings.Contains(err.Error(), "--machine") && !strings.Contains(err.Error(), "--name") {
				t.Errorf("le refus doit nommer l'option manquante : %v", err)
			}
			if got := recorder.received(); len(got) != 0 {
				t.Errorf("rien ne part sans machine ni nom : %v", got)
			}
		})
	}
}

// Un fichier ou un modèle, pas les deux ; --machine et --name ne servent
// qu'avec --model.
func TestApplyCommand_AFileAndAModelAreNotMixed(t *testing.T) {
	dir := writeModelFolder(t, commandModel)
	file := writeManifestFile(t, "version: 1\nmachines:\n  - name: kagu\n")
	for name, args := range map[string][]string{
		"file and model":    {"--model", dir, "--machine", "app-1", "--name", "wiki", file},
		"machine, no model": {"--machine", "app-1", file},
		"name, no model":    {"--name", "wiki", file},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := &planRecorder{}
			_, err := runModelApply(t, recorder, args...)
			if exitCode(err) != 2 || err == nil {
				t.Fatalf("code de sortie %d, attendu 2 : %v", exitCode(err), err)
			}
			if !strings.Contains(err.Error(), "--model") {
				t.Errorf("le refus doit dire que fichier et modèle s'excluent, et que --machine et --name vont avec --model : %v", err)
			}
			if got := recorder.received(); len(got) != 0 {
				t.Errorf("rien ne part : %v", got)
			}
		})
	}
}

// L'aide dit les trois options, avec le nom de la commande de la marque.
func TestApplyCommand_UsageTellsTheModelOptions(t *testing.T) {
	for _, want := range []string{"--model", "--machine", "--name"} {
		if !strings.Contains(applyUsage, want) {
			t.Errorf("applyUsage ne dit pas %s", want)
		}
	}
}
