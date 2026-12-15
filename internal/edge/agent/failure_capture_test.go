package agent

import (
	"context"
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// fallenBench : l'unité app du service svc_1, déployée sous la racine dans
// nextcloud/, dont l'.env porte env et dont le journal est journal.
func fallenBench(t *testing.T, env string, journal []string) (dockerTools, string) {
	t.Helper()
	root := cleanTempDir(t)
	folder := filepath.Join(root, "nextcloud")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, envFileName), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	app := dockerapi.Container{ID: "app", Name: "/nextcloud-app-1"}
	app.Config.Labels = map[string]string{
		dockerapi.LabelComposeProject:    "nextcloud",
		dockerapi.LabelComposeWorkingDir: folder,
		brand.LabelPrefix + "unit":       "app",
		brand.LabelPrefix + "service":    "svc_1",
	}
	b := newDockerBench(t)
	b.tools.watches = &updateWatches{}
	b.tools.engine = captureEngine{
		imageEngine: &imageEngine{containers: func() []dockerapi.Container { return []dockerapi.Container{app} }},
		tail:        journal,
	}
	return b.tools, root
}

// R-G1-3 hors d'un ordre : une unité qui sort en erreur donne une capture
// masquée par l'agent, comme celle d'un déploiement (captureOf).
func TestR_G1_3_AnExitedUnitIsCapturedMasked(t *testing.T) {
	const long = "?>?>?>"
	forms := []string{long, url.QueryEscape(long), url.PathEscape(long), base64.StdEncoding.EncodeToString([]byte(long)), base64.URLEncoding.EncodeToString([]byte(long))}
	var journal []string
	for _, form := range forms {
		journal = append(journal, "got "+form)
	}
	tools, root := fallenBench(t, "A="+long+"\n", journal)

	captures := tools.captureFailure(context.Background(), root, failedUnit{containerID: "app", serviceID: "svc_1", reason: agentwire.CaptureExited})
	if len(captures) != 1 || captures[0].Unit != "app" || captures[0].Reason != agentwire.CaptureExited || captures[0].Masking != agentwire.CaptureMaskingEnv {
		t.Fatalf("captures %+v", captures)
	}
	text := captureText(captures)
	for _, form := range forms {
		if strings.Contains(text, form) {
			t.Errorf("%q reached the capture:\n%s", form, text)
		}
	}
}

// Négatifs : pas de capture sans .env à lire (hors de la racine), ni pendant
// la fenêtre d'une montée, que son ordre capture.
func TestCaptureFailure_NothingLeavesUnmasked(t *testing.T) {
	failed := failedUnit{containerID: "app", serviceID: "svc_1", reason: agentwire.CaptureExited}
	t.Run("outside the services root", func(t *testing.T) {
		tools, _ := fallenBench(t, "A=secret-value-1\n", []string{"pw=secret-value-1"})
		if captures := tools.captureFailure(context.Background(), cleanTempDir(t), failed); captures != nil {
			t.Fatalf("captures %+v", captures)
		}
	})
	t.Run("no services root", func(t *testing.T) {
		tools, _ := fallenBench(t, "A=secret-value-1\n", []string{"pw=secret-value-1"})
		if captures := tools.captureFailure(context.Background(), "", failed); captures != nil {
			t.Fatalf("captures %+v", captures)
		}
	})
	t.Run("during an update window", func(t *testing.T) {
		tools, root := fallenBench(t, "", []string{"boom"})
		tools.watches.begin("nextcloud")
		if captures := tools.captureFailure(context.Background(), root, failed); captures != nil {
			t.Fatalf("captures %+v", captures)
		}
	})
}

func TestFailureOf(t *testing.T) {
	code := func(value int) *int { return &value }
	labelled := func(state container.State) *container.Observed {
		return &container.Observed{State: state, Labels: map[string]string{container.LabelService: "svc_1"}}
	}
	cases := []struct {
		name   string
		event  container.Event
		reason string
	}{
		{"non-zero exit", container.Event{Action: "die", ExitCode: code(1), Container: labelled(container.StateExited)}, agentwire.CaptureExited},
		{"restart loop", container.Event{Action: "die", ExitCode: code(1), Container: labelled(container.StateRestarting)}, agentwire.CaptureRestarting},
		{"unhealthy", container.Event{Action: "health_status", Health: container.HealthUnhealthy, Container: labelled(container.StateRunning)}, agentwire.CaptureUnhealthy},
		{"clean exit", container.Event{Action: "die", ExitCode: code(0), Container: labelled(container.StateExited)}, ""},
		{"stop requested", container.Event{Action: "die", ExitCode: code(1), StopRequested: true, Container: labelled(container.StateExited)}, ""},
		{"healthy", container.Event{Action: "health_status", Health: container.HealthHealthy, Container: labelled(container.StateRunning)}, ""},
		{"not deployed by us", container.Event{Action: "die", ExitCode: code(1), Container: &container.Observed{State: container.StateExited}}, ""},
		{"not inspected", container.Event{Action: "die", ExitCode: code(1)}, ""},
	}
	for _, tc := range cases {
		failed, ok := failureOf(tc.event)
		if ok != (tc.reason != "") || failed.reason != tc.reason {
			t.Errorf("%s: %+v, %v", tc.name, failed, ok)
		}
	}
}

// Une boucle de relances donne une capture par captureQuiet, pas une par tour.
func TestFailureCaptures_ALoopIsCapturedOnce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	failures := newFailureCaptures()
	failures.now = func() time.Time { return now }
	exitCode := 1
	died := container.Event{Action: "die", ContainerID: "app", ExitCode: &exitCode, Container: &container.Observed{State: container.StateRestarting, Labels: map[string]string{container.LabelService: "svc_1"}}}
	failures.note([]container.Event{died, died, died})
	if queued := len(failures.queue); queued != 1 {
		t.Fatalf("%d queued, want 1", queued)
	}
	now = now.Add(captureQuiet)
	failures.note([]container.Event{died})
	if queued := len(failures.queue); queued != 2 {
		t.Fatalf("%d queued after the quiet delay, want 2", queued)
	}
}

// La capture prise part par la section log_captures, avec son service.
func TestFailureCaptures_RunKeepsForTheSignal(t *testing.T) {
	failures := newFailureCaptures()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		failures.run(ctx, func(_ context.Context, failed failedUnit) []agentwire.LogCapture {
			defer cancel()
			return []agentwire.LogCapture{{Unit: "app", Reason: failed.reason}}
		})
		close(done)
	}()
	failures.queue <- failedUnit{containerID: "app", serviceID: "svc_1", reason: agentwire.CaptureExited}
	<-done
	sent := signalBatch{captures: failures.take()}.request().LogCaptures
	if len(sent) != 1 || sent[0].ServiceID != "svc_1" || sent[0].Reason != agentwire.CaptureExited {
		t.Fatalf("sent %+v", sent)
	}
}
