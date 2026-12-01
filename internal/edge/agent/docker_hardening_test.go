package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// PREP T06-09 : le banc Docker de R-D1-13. Le dépôt n'a pas de Docker en CI :
// ces tests sautent là où il manque, en le disant, et l'essai E06-04 les
// refait sur la machine d'essai. Ils ne lisent rien de la machine : le
// fichier est celui que RenderCompose écrit.
const benchImage = "nginx:1.27-alpine"

func dockerOrSkip(t *testing.T, needDaemon bool) string {
	t.Helper()
	program, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("PREP T06-09 : docker absent de cette machine ; essai E06-04 sur la machine d'essai")
	}
	if err := exec.Command(program, "compose", "version").Run(); err != nil { // #nosec G204 -- le docker trouvé dans le PATH du test.
		t.Skipf("PREP T06-09 : docker compose absent (%v)", err)
	}
	if needDaemon {
		if err := exec.Command(program, "info").Run(); err != nil { // #nosec G204 -- idem.
			t.Skipf("PREP T06-09 : le démon Docker ne répond pas (%v)", err)
		}
	}
	return program
}

func runDocker(t *testing.T, program, dir string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, program, args...) // #nosec G204 -- le docker du PATH, des arguments de test.
	command.Dir = dir
	out, err := command.CombinedOutput()
	return string(out), err
}

// writeBenchProject écrit le compose.yml qu'un service géré aurait : une
// unité de l'image du banc, rendue par RenderCompose (jamais à la main).
func writeBenchProject(t *testing.T, project string) string {
	t.Helper()
	compose, _, err := agentwire.RenderCompose(project, "svc_"+project, []agentwire.ComposeUnit{{Name: "web", Image: benchImage}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compose.yml"), compose, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// R-D1-13 : « docker compose config » accepte le fichier, et lit les quatre
// réglages tels qu'ils sont écrits (max-file reste un texte, pids_limit un
// nombre). Pas de démon : la commande ne lance rien.
func TestR_D1_13_DockerComposeConfigAcceptsTheFile(t *testing.T) {
	program := dockerOrSkip(t, false)
	dir := writeBenchProject(t, "bench")
	out, err := runDocker(t, program, dir, "compose", "-f", "compose.yml", "config", "--format", "json")
	if err != nil {
		t.Fatalf("docker compose config refuses the file: %v\n%s", err, out)
	}
	var read struct {
		Services map[string]struct {
			CapDrop     []string `json:"cap_drop"`
			SecurityOpt []string `json:"security_opt"`
			PidsLimit   int      `json:"pids_limit"`
			Logging     struct {
				Driver  string            `json:"driver"`
				Options map[string]string `json:"options"`
			} `json:"logging"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(out), &read); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	web := read.Services["web"]
	if len(web.CapDrop) != 1 || web.CapDrop[0] != "NET_RAW" || len(web.SecurityOpt) != 1 || web.SecurityOpt[0] != "no-new-privileges:true" ||
		web.PidsLimit != 1024 || web.Logging.Driver != "local" || web.Logging.Options["max-size"] != "10m" || web.Logging.Options["max-file"] != "3" {
		t.Fatalf("compose reads %+v", web)
	}
}

// R-D1-13, le banc à deux services : le conteneur de A n'ouvre plus de
// socket brut (EPERM) alors qu'un conteneur sans le réglage le peut ; docker
// inspect dit CapDrop, SecurityOpt, PidsLimit 1024 et le pilote local ;
// no-new-privileges vaut dans le processus 1.
func TestR_D1_13_TwoServicesBenchRefusesARawSocket(t *testing.T) {
	program := dockerOrSkip(t, true)
	// Le témoin : sans les réglages, le même ping réussit. Sans lui, un
	// ping qui échoue pour une autre raison passerait pour une preuve.
	if out, err := runDocker(t, program, "", "run", "--rm", benchImage, "ping", "-c1", "127.0.0.1"); err != nil {
		t.Skipf("PREP T06-09 : l'image du banc ou son ping ne tourne pas ici (%v)\n%s", err, out)
	}
	containers := map[string]string{}
	for _, project := range []string{"benchone", "benchtwo"} {
		dir := writeBenchProject(t, project)
		if out, err := runDocker(t, program, dir, "compose", "-f", "compose.yml", "up", "-d"); err != nil {
			t.Fatalf("%s: %v\n%s", project, err, out)
		}
		t.Cleanup(func() {
			_, _ = runDocker(t, program, dir, "compose", "-f", "compose.yml", "down", "-v", "--timeout", "1")
		})
		id, err := runDocker(t, program, dir, "compose", "-f", "compose.yml", "ps", "-q", "web")
		if err != nil || strings.TrimSpace(id) == "" {
			t.Fatalf("%s: no container (%v) %q", project, err, id)
		}
		containers[project] = strings.TrimSpace(id)
	}
	for project, id := range containers {
		out, err := runDocker(t, program, "", "inspect", "-f",
			"{{.HostConfig.CapDrop}} {{.HostConfig.SecurityOpt}} {{.HostConfig.PidsLimit}} {{.HostConfig.LogConfig.Type}}", id)
		if want := "[NET_RAW] [no-new-privileges:true] 1024 local"; err != nil || strings.TrimSpace(out) != want {
			t.Errorf("%s: inspect %q (%v), want %q", project, out, err, want)
		}
		if out, err := runDocker(t, program, "", "exec", id, "ping", "-c1", "127.0.0.1"); err == nil ||
			!isRawSocketRefusal(out) {
			t.Errorf("%s: a raw socket must be refused (EPERM), got %v\n%s", project, err, out)
		}
		if out, err := runDocker(t, program, "", "exec", id, "grep", "NoNewPrivs", "/proc/1/status"); err != nil || !strings.Contains(out, "1") {
			t.Errorf("%s: NoNewPrivs %q (%v)", project, out, err)
		}
	}
}

// isRawSocketRefusal : EPERM vu par ping, selon la version de busybox ou
// d'iputils.
func isRawSocketRefusal(output string) bool {
	text := strings.ToLower(output)
	return strings.Contains(text, "operation not permitted") || strings.Contains(text, "permission denied")
}
