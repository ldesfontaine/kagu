package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// captureEngine : un Docker dont un conteneur du projet, l'unité app, a ce
// journal.
type captureEngine struct {
	*imageEngine
	tail []string
}

func (e captureEngine) Tail(context.Context, string, int) ([]string, error) { return e.tail, nil }

// failingDeployBench : un déploiement dont Compose échoue, sur un conteneur
// qui a écrit ces lignes.
func failingDeployBench(t *testing.T, journal []string) *dockerBench {
	t.Helper()
	b := newDockerBench(t)
	b.compose.upErr = errors.New("exit status 1")
	app := dockerapi.Container{ID: "app", Name: "/nextcloud-app-1"}
	app.Config.Labels = map[string]string{
		dockerapi.LabelComposeProject:             "nextcloud",
		brand.LabelPrefix + "unit":                "app",
		brand.LabelPrefix + "service":             "svc_1",
		"com.docker.compose.container-number":     "1",
		"com.docker.compose.oneoff":               "False",
		"com.docker.compose.project.working_dir":  "/x",
		"com.docker.compose.project.config_files": "/x/compose.yml",
	}
	b.tools.engine = captureEngine{
		imageEngine: &imageEngine{containers: func() []dockerapi.Container { return []dockerapi.Container{app} }},
		tail:        journal,
	}
	return b
}

// R-G1-3 : un déploiement qui échoue produit un extrait, masqué par l'agent.
// Une valeur de 6 octets ou plus n'y figure ni en clair, ni encodée pour une
// URL, ni en base64 ; une valeur de 5 octets reste visible et masking le dit.
func TestR_G1_3(t *testing.T) {
	const (
		long  = "?>?>?>" // 6 octets : base64 « Pz4/Pj8+ », URL « Pz4_Pj8- »
		short = "ab123"  // 5 octets
		hash  = "ab#cdefgh"
		multi = "premiere-ligne\nseconde-ligne"
	)
	forms := []string{
		long, url.QueryEscape(long), url.PathEscape(long),
		base64.StdEncoding.EncodeToString([]byte(long)), base64.URLEncoding.EncodeToString([]byte(long)),
		hash, "premiere-ligne", "seconde-ligne",
	}
	journal := []string{"boot failed"}
	for _, form := range forms {
		journal = append(journal, "got "+form+" here")
	}
	journal = append(journal, "short "+short)
	b := failingDeployBench(t, journal)
	job := b.job(false)
	setEnv(&job, map[string]string{"A": long, "B": short, "C": hash, "D": multi})

	output, err := b.tools.deployAndJudge(context.Background(), job)
	result := dockerResultOf("run_1", output, deployTrail{}, err)
	if result.State != agentwire.ActionFailed || result.Reason != agentwire.ReasonComposeFailed {
		t.Fatalf("result %+v", result)
	}
	if len(result.LogCaptures) != 1 {
		t.Fatalf("captures %+v, want one for the app unit", result.LogCaptures)
	}
	capture := result.LogCaptures[0]
	if capture.Unit != "app" || capture.Reason != agentwire.CaptureDeployFailed || capture.CapturedAt == 0 {
		t.Fatalf("capture %+v", capture)
	}
	text := captureText(result.LogCaptures)
	for _, form := range forms {
		if strings.Contains(text, form) {
			t.Errorf("%q reached the capture:\n%s", form, text)
		}
	}
	if !strings.Contains(text, "short "+short) {
		t.Errorf("a 5-byte value is below the floor and stays visible:\n%s", text)
	}
	if capture.Masking != agentwire.CaptureMaskingPartial {
		t.Errorf("masking %q, want %q: a value stayed visible", capture.Masking, agentwire.CaptureMaskingPartial)
	}
}

// Négatifs : tout masqué, le dit ; rien à capturer, rien ne part ; les
// bornes tiennent.
func TestR_G1_3_NegativeCases(t *testing.T) {
	t.Run("every value masked", func(t *testing.T) {
		b := failingDeployBench(t, []string{"pw=secret-value-1"})
		job := b.job(false)
		setEnv(&job, map[string]string{"A": "secret-value-1"})
		_, err := b.tools.deployAndJudge(context.Background(), job)
		var failed *orderError
		if !errors.As(err, &failed) || len(failed.captures) != 1 || failed.captures[0].Masking != agentwire.CaptureMaskingEnv {
			t.Fatalf("err %v", err)
		}
		if strings.Contains(captureText(failed.captures), "secret-value-1") {
			t.Fatal("the value reached the capture")
		}
	})
	t.Run("an unreadable env is partial", func(t *testing.T) {
		if got := envMasking("A=\"unclosed\nB=2"); got != agentwire.CaptureMaskingPartial {
			t.Fatalf("masking %q", got)
		}
	})
	t.Run("no journal, no capture", func(t *testing.T) {
		b := failingDeployBench(t, nil)
		_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
		var failed *orderError
		if !errors.As(err, &failed) || len(failed.captures) != 0 {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("a long journal is bounded", func(t *testing.T) {
		var journal []string
		for range 200 {
			journal = append(journal, strings.Repeat("y", 400))
		}
		b := failingDeployBench(t, journal)
		_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
		var failed *orderError
		if !errors.As(err, &failed) || len(failed.captures) != 1 {
			t.Fatalf("err %v", err)
		}
		capture := failed.captures[0]
		if len(capture.Lines) > agentwire.MaxCaptureLines || len(captureText(failed.captures)) > agentwire.MaxCaptureBytes || !capture.Truncated {
			t.Fatalf("%d lines, %d bytes, truncated %v", len(capture.Lines), len(captureText(failed.captures)), capture.Truncated)
		}
	})
}
