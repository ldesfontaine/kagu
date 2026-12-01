package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc Docker de R-D1-13. Le dépôt n'a pas de Docker en CI : ces tests
// sautent là où il manque, en le disant, et l'essai E06-04 les refait sur la
// machine d'essai. Ils ne lisent rien de la machine : le fichier est celui
// que RenderCompose écrit.
const (
	benchImage = "nginx:1.27-alpine"
	// capNetRaw : le numéro de CAP_NET_RAW dans le masque CapEff.
	capNetRaw = 13
)

func dockerOrSkip(t *testing.T, needDaemon bool) string {
	t.Helper()
	program, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("docker absent de cette machine ; essai E06-04 sur la machine d'essai")
	}
	if err := exec.Command(program, "compose", "version").Run(); err != nil { // #nosec G204 -- le docker trouvé dans le PATH du test.
		t.Skipf("docker compose absent (%v)", err)
	}
	if needDaemon {
		if err := exec.Command(program, "info").Run(); err != nil { // #nosec G204 -- idem.
			t.Skipf("le démon Docker ne répond pas (%v)", err)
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

// R-D1-13, le banc à deux services : le processus 1 de chaque conteneur n'a
// plus CAP_NET_RAW dans CapEff (donc pas de socket brut, EPERM) alors que celui
// d'un conteneur sans le réglage l'a ; docker
// inspect dit CapDrop, SecurityOpt, PidsLimit 1024 et le pilote local ;
// no-new-privileges vaut dans le processus 1.
func TestR_D1_13_TwoServicesBenchRefusesARawSocket(t *testing.T) {
	program := dockerOrSkip(t, true)
	// Le témoin : sans les réglages, le processus 1 garde CAP_NET_RAW. Sans
	// lui, un masque lu de travers passerait pour une preuve.
	out, err := runDocker(t, program, "", "run", "--rm", benchImage, "cat", "/proc/1/status")
	if err != nil {
		t.Skipf("l'image du banc ne tourne pas ici (%v)\n%s", err, out)
	}
	if held, err := holdsCapability(out, capNetRaw); err != nil || !held {
		t.Fatalf("the witness must hold CAP_NET_RAW: %v %v\n%s", held, err, out)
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
		status, err := runDocker(t, program, "", "exec", id, "cat", "/proc/1/status")
		if err != nil {
			t.Fatalf("%s: %v\n%s", project, err, status)
		}
		if held, err := holdsCapability(status, capNetRaw); err != nil || held {
			t.Errorf("%s: CAP_NET_RAW must be dropped from CapEff: held %v (%v)\n%s", project, held, err, status)
		}
		if out, err := runDocker(t, program, "", "exec", id, "grep", "NoNewPrivs", "/proc/1/status"); err != nil || !strings.Contains(out, "1") {
			t.Errorf("%s: NoNewPrivs %q (%v)", project, out, err)
		}
	}
}

// holdsCapability dit si le bit de la capacité est levé dans la ligne CapEff
// d'un /proc/<pid>/status. Le masque ne dépend d'aucun outil du conteneur : un
// ping peut ouvrir un socket ICMP sans NET_RAW (ping_group_range).
func holdsCapability(status string, bit uint) (bool, error) {
	for _, line := range strings.Split(status, "\n") {
		value, found := strings.CutPrefix(line, "CapEff:")
		if !found {
			continue
		}
		mask, err := strconv.ParseUint(strings.TrimSpace(value), 16, 64)
		if err != nil {
			return false, err
		}
		return mask&(1<<bit) != 0, nil
	}
	return false, errors.New("no CapEff line")
}

// Le décodage du masque se prouve sans Docker : le masque par défaut d'un
// conteneur porte le bit 13, le même sans lui ne le porte plus.
func TestR_D1_13_CapEffDecodingSeesTheNetRawBit(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   bool
	}{
		{"default container mask", "Name:\tnginx\nCapEff:\t00000000a80425fb\nNoNewPrivs:\t0\n", true},
		{"mask without CAP_NET_RAW", "Name:\tnginx\nCapEff:\t00000000a80405fb\nNoNewPrivs:\t1\n", false},
	}
	for _, c := range cases {
		held, err := holdsCapability(c.status, capNetRaw)
		if err != nil || held != c.want {
			t.Errorf("%s: held %v (%v), want %v", c.name, held, err, c.want)
		}
	}
	if _, err := holdsCapability("Name:\tnginx\n", capNetRaw); err == nil {
		t.Error("a status without CapEff must be refused")
	}
	if _, err := holdsCapability("CapEff:\tzz\n", capNetRaw); err == nil {
		t.Error("an unreadable mask must be refused")
	}
}
