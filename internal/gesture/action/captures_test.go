package action

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le texte venu d'ailleurs est nettoyé à la réception (untrusted.Strip), non
// refusé : la capture est gardée sans caractère de contrôle.
func TestReadCaptures_StripsControlCharacters(t *testing.T) {
	captures, err := readCaptures([]agentwire.LogCapture{{
		Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: capturesNow.Unix(), Lines: []string{"a\x1b[31mb", "\xff"}, Masking: agentwire.CaptureMaskingEnv,
	}}, capturesNow)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range captures[0].Lines {
		if untrusted.HasControl(line) {
			t.Fatalf("a control character survived: %q", line)
		}
	}
}

func TestExcerptOf_KeepsTheLastLinesWithinTheAlertLimits(t *testing.T) {
	var lines []string
	for range 40 {
		lines = append(lines, strings.Repeat("x", 200))
	}
	excerpt := excerptOf([]agentwire.LogCapture{{Unit: "app", Lines: lines}})
	if len(excerpt) > agentwire.MaxAlertExcerptLines || len(strings.Join(excerpt, "\n")) > agentwire.MaxAlertExcerptBytes {
		t.Fatalf("%d lines, %d bytes", len(excerpt), len(strings.Join(excerpt, "\n")))
	}
	if !strings.HasPrefix(excerpt[0], "app | ") {
		t.Fatalf("excerpt %q", excerpt[0])
	}
}

// Une heure que l'agent choisit ne rend pas une capture impurgeable : plus de
// cinq minutes d'avance sur le serveur, ou d'avant la rétention, est refusé.
func TestReadCaptures_RefusesAClockAhead(t *testing.T) {
	capture := func(at time.Time) []agentwire.LogCapture {
		return []agentwire.LogCapture{{Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: at.Unix(), Lines: []string{"x"}, Masking: agentwire.CaptureMaskingEnv}}
	}
	cases := map[string]struct {
		at     time.Time
		accept bool
	}{
		"now":                  {capturesNow, true},
		"within the allowance": {capturesNow.Add(agentwire.MaxCaptureClockAhead), true},
		"a clock ahead":        {capturesNow.Add(agentwire.MaxCaptureClockAhead + time.Second), false},
		"far in the future":    {capturesNow.Add(10 * 365 * 24 * time.Hour), false},
		"oldest kept":          {capturesNow.Add(-agentwire.LogCaptureRetention), true},
		"before the retention": {capturesNow.Add(-agentwire.LogCaptureRetention - time.Second), false},
		"epoch":                {time.Unix(0, 0), false},
	}
	for name, each := range cases {
		_, err := readCaptures(capture(each.at), capturesNow)
		if each.accept && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !each.accept && !errors.Is(err, ErrReportInvalid) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

var capturesNow = time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
