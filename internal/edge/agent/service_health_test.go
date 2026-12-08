package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// healthDir ouvre le dossier du service du banc, comme le fait l'ordre.
func healthDir(t *testing.T, b *safetyBench) *os.Root {
	t.Helper()
	dir, err := os.OpenRoot(b.path("nextcloud"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	return dir
}

// R-E3-9 : docker.health rend le verdict de la fenêtre d'une montée
// (judgeContainers), service sain : rien d'autre que « healthy ».
func TestR_E3_9_ServiceHealthyAfterTheRestartIsConfirmed(t *testing.T) {
	b := newSafetyBench(t)
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		health := "starting"
		if since >= 20*time.Second {
			health = "healthy"
		}
		return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
	}
	output, err := b.tools.judgeServiceHealth(context.Background(), healthDir(t, b), "nextcloud")
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if !strings.Contains(lineTexts(output), "healthy") {
		t.Fatalf("output %q", lineTexts(output))
	}
}

// R-E3-9 : un conteneur qui redémarre, ou qui n'est jamais sain dans la
// fenêtre, donne service_unhealthy ; rien n'est relancé ni remis, le journal
// des conteneurs en défaut part sans les valeurs de l'.env.
func TestR_E3_9_UnhealthyServiceFailsAndIsLeftAsItIs(t *testing.T) {
	cases := map[string]func(since time.Duration, now time.Time) []dockerapi.Container{
		"restarting": func(since time.Duration, now time.Time) []dockerapi.Container {
			return []dockerapi.Container{dockerState("app", "restarting", "", since, 2, now)}
		},
		"never healthy": func(since time.Duration, now time.Time) []dockerapi.Container {
			return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, now)}
		},
		"no container": func(time.Duration, time.Time) []dockerapi.Container { return nil },
	}
	for name, states := range cases {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.engine.states = func(_ int, since time.Duration) []dockerapi.Container { return states(since, b.now) }
			b.engine.tails["app"] = []string{"boot failed: DB_PASSWORD=s3cr3t-value-123"}
			if err := os.WriteFile(b.path("nextcloud", ".env"), []byte("DB_PASSWORD=s3cr3t-value-123\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			started := b.now

			_, err := b.tools.judgeServiceHealth(context.Background(), healthDir(t, b), "nextcloud")

			var failed *orderError
			if !errors.As(err, &failed) || failed.reason != agentwire.ReasonServiceUnhealthy {
				t.Fatalf("err %v, want %s", err, agentwire.ReasonServiceUnhealthy)
			}
			if name != "restarting" && b.now.Sub(started) < time.Duration(agentwire.DefaultHealthWindowSeconds)*time.Second {
				t.Fatalf("gave up after %s, before the window", b.now.Sub(started))
			}
			if len(b.compose.upDirs) != 0 {
				t.Fatalf("compose up ran %d times: the service must be left as it is", len(b.compose.upDirs))
			}
			if joined := strings.Join(failed.journal, "\n"); strings.Contains(joined, "s3cr3t-value-123") {
				t.Fatalf("the .env value is in the journal:\n%s", joined)
			}
		})
	}
}

// L'arrêt de l'agent pendant le jugement n'est pas un verdict.
func TestR_E3_9_AStoppingAgentGivesNoHealthVerdict(t *testing.T) {
	b := newSafetyBench(t)
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	_, err := b.tools.judgeServiceHealth(ctx, healthDir(t, b), "nextcloud")
	var failed *orderError
	if err == nil || errors.As(err, &failed) {
		t.Fatalf("err %v: a stopped agent gives no verdict", err)
	}
}

// R-D1-6 : la santé d'un service relancé se juge hors de la file des ordres
// longs ; la sauvegarde d'un autre service passe pendant qu'elle est tenue.
func TestR_D1_6_TheHealthOrderDoesNotHoldTheQueue(t *testing.T) {
	w := newWindowBench(t)
	if err := os.Mkdir(filepath.Join(w.safety.root, "forgejo"), 0o700); err != nil {
		t.Fatal(err)
	}
	healthRun := w.send(t, agentwire.KindDockerHealth, agentwire.ServiceParams{
		ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud",
	})
	if !w.gate.waitEntered() {
		t.Fatal("the health was never judged")
	}

	backupRun := w.send(t, agentwire.KindResticBackup, serviceBackup("forgejo"))
	results, done := w.book.await(backupRun, windowWait)
	if !done {
		t.Fatalf("the backup waited behind the health order: %+v", results)
	}
	w.expectFinal(t, backupRun, agentwire.ActionSucceeded, "")
	if final, finished := w.book.final(healthRun); finished {
		t.Fatalf("the health was settled before the verdict: %+v", final)
	}

	w.gate.release()
	w.expectFinal(t, healthRun, agentwire.ActionSucceeded, "")
}
