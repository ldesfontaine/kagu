package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T11-13 (D8 §3) : le script deploy-kagu.sh de la page « Déployer depuis la
// CI », lancé contre un serveur de test.

// ciScript lit le script dans la page de la documentation et le remplit pour
// ce serveur et cette unité.
func ciScript(t *testing.T, address, serviceID string) string {
	t.Helper()
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deployer-depuis-la-ci.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(page), "```sh\n#!/bin/sh\n")
	if !found {
		t.Fatal("no deploy-kagu.sh in the page")
	}
	body, _, _ := strings.Cut(after, "\n```")
	script := "#!/bin/sh\n" + body + "\n"
	for from, to := range map[string]string{
		`KAGU="https://kagu.exemple.fr"; SVC="svc_7f3k2q"; UNIT='app'`: `KAGU="` + address + `"; SVC="` + serviceID + `"; UNIT='db'`,
	} {
		if !strings.Contains(script, from) {
			t.Fatalf("the script no longer holds %q", from)
		}
		script = strings.ReplaceAll(script, from, to)
	}
	return script
}

// runCIScript lance le script comme la CI, et rend sa fin une fois que
// answer a dit l'ordre fini.
func (b unitsBench) runCIScript(t *testing.T, bearer string, answer agentwire.ActionState) (output string, err error) {
	t.Helper()
	for _, tool := range []string{"sh", "curl", "jq"} {
		if _, lookErr := exec.LookPath(tool); lookErr != nil {
			t.Skipf("%s is not installed: the script cannot run", tool)
		}
	}
	live := httptest.NewServer(b.Server)
	t.Cleanup(live.Close)
	file := filepath.Join(t.TempDir(), "deploy-kagu.sh")
	if err := os.WriteFile(file, []byte(ciScript(t, live.URL, b.serviceID)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "sh", file)
	command.Env = append(os.Environ(), "KAGU_TOKEN="+bearer, "TAG="+unitsNewTag, "LABEL=5.2.3", "DIGEST="+unitsDigest)
	var out strings.Builder
	command.Stdout, command.Stderr = &out, &out
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()

	// La CI a déployé : l'ordre existe, l'agent le termine.
	runID := ""
	for runID == "" {
		select {
		case err := <-finished:
			t.Fatalf("the script ended before the order left: %v\n%s", err, out.String())
		case <-time.After(50 * time.Millisecond):
		}
		var releases releasesJSON
		decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID+"/releases", nil), &releases)
		if len(releases.Releases) > 0 && releases.Releases[0].State == "pending" && releases.Releases[0].RunID != nil {
			runID = *releases.Releases[0].RunID
		}
	}
	finishOrderAs(t, b.testServer, b.session, runID, answer)
	err = <-finished
	return out.String(), err
}

// Le script de D8 §3 réussit quand la version devient active, nommée par le
// LABEL de la CI, et ne relance jamais l'appel de déploiement.
func TestR_D8_10_TheScriptSucceedsWhenTheVersionBecomesActive(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)

	output, err := bench.runCIScript(t, bearer, agentwire.ActionSucceeded)
	if err != nil {
		t.Fatalf("the script failed: %v\n%s", err, output)
	}
	if !strings.Contains(output, "5.2.3 en marche") {
		t.Errorf("output %q, want the version named 5.2.3", output)
	}
	if labels := bench.releaseLabels(t); labels[0] != "5.2.3" || len(labels) != 2 {
		t.Errorf("release names %v, want one new release named 5.2.3", labels)
	}
}

// Il sort en erreur quand l'agent revient seul : l'ordre échoue.
func TestR_D8_10_TheScriptFailsWhenTheAgentComesBackAlone(t *testing.T) {
	bench := newUnitsBench(t)
	bearer, _ := bench.issueWriteToken(t, "ci-nextcloud", verb.DeployService)

	output, err := bench.runCIScript(t, bearer, agentwire.ActionFailed)
	if err == nil {
		t.Fatalf("the script succeeded on a failed deployment:\n%s", output)
	}
	if !strings.Contains(output, "déploiement failed") {
		t.Errorf("output %q, want the failed state", output)
	}
	if labels := bench.releaseLabels(t); len(labels) != 2 {
		t.Errorf("release names %v: the script deployed twice", labels)
	}
}
