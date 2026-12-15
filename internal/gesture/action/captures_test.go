package action

import (
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/clocksync"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var captureNow = time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)

// capturing : une capture valide, datée de l'instant du banc.
func capturing(at time.Time, lines ...string) []agentwire.LogCapture {
	return []agentwire.LogCapture{{Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: at.Unix(), Lines: lines, Masking: agentwire.CaptureMaskingEnv}}
}

// Le texte venu d'ailleurs est nettoyé à la réception (untrusted.Strip), non
// refusé : la capture est gardée sans caractère de contrôle.
func TestReadCaptures_StripsControlCharacters(t *testing.T) {
	captures, err := readCaptures([]agentwire.LogCapture{{
		Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: captureNow.Unix(), Lines: []string{"a\x1b[31mb", "\xff"}, Masking: agentwire.CaptureMaskingEnv,
	}}, captureNow)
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

// R-G1-4 (part « marqué ») : une capture dont le filtre a remplacé un
// caractère le dit ; le marqueur est posé par le serveur seul.
func TestR_G1_4_CaptureStrippedMarkerComesFromTheFilterOnly(t *testing.T) {
	capture := func(stripped bool, lines ...string) agentwire.LogCapture {
		return agentwire.LogCapture{
			Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: captureNow.Unix(), Lines: lines,
			Masking: agentwire.CaptureMaskingEnv, Stripped: stripped,
		}
	}
	captures, err := readCaptures([]agentwire.LogCapture{
		capture(false, "ok", "a\x1b[31mb"),
		capture(false, "ok", "clean"),
		capture(true, "clean"),
	}, captureNow)
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []bool{true, false, false} {
		if captures[index].Stripped != want {
			t.Fatalf("capture %d: stripped = %v, want %v", index, captures[index].Stripped, want)
		}
	}
}

// Chaque octet de contrôle devient U+FFFD (trois octets) : la capture écrite
// ne pèse pas plus que la capture reçue, que MaxCaptureBytes borne.
func TestReadCaptures_KeepsTheStrippedLinesWithinTheReceivedSize(t *testing.T) {
	lines := make([]string, agentwire.MaxCaptureLines)
	for index := range lines {
		lines[index] = strings.Repeat("\x1b", 160)
	}
	captures, err := readCaptures(capturing(captureNow, lines...), captureNow)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, line := range captures[0].Lines {
		total += len(line) + 1
	}
	if total > agentwire.MaxCaptureBytes {
		t.Fatalf("%d bytes written, %d at most", total, agentwire.MaxCaptureBytes)
	}
}

// L'heure d'une capture est celle de l'agent : une horloge en avance ou une
// date d'avant la rétention est refusée, la tolérance reste acceptée.
func TestReadCaptures_RefusesAClockAhead(t *testing.T) {
	for name, test := range map[string]struct {
		at      time.Time
		refused bool
	}{
		"now":              {captureNow, false},
		"within tolerance": {captureNow.Add(clocksync.AgentClockTolerance), false},
		"clock ahead":      {captureNow.Add(clocksync.AgentClockTolerance + time.Second), true},
		"before retention": {captureNow.Add(-agentwire.LogCaptureRetention - time.Second), true},
		"oldest kept":      {captureNow.Add(-agentwire.LogCaptureRetention), false},
	} {
		_, err := readCaptures(capturing(test.at, "x"), captureNow)
		if (err != nil) != test.refused {
			t.Errorf("%s: err %v, refused %v", name, err, test.refused)
		}
	}
}
