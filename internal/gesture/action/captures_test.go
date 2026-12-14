package action

import (
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le texte venu d'ailleurs est nettoyé à la réception (untrusted.Strip), non
// refusé : la capture est gardée sans caractère de contrôle.
func TestReadCaptures_StripsControlCharacters(t *testing.T) {
	captures, err := readCaptures([]agentwire.LogCapture{{
		Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: 1, Lines: []string{"a\x1b[31mb", "\xff"}, Masking: agentwire.CaptureMaskingEnv,
	}})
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
			Unit: "app", Reason: agentwire.CaptureExited, CapturedAt: 1, Lines: lines,
			Masking: agentwire.CaptureMaskingEnv, Stripped: stripped,
		}
	}
	captures, err := readCaptures([]agentwire.LogCapture{
		capture(false, "ok", "a\x1b[31mb"),
		capture(false, "ok", "clean"),
		capture(true, "clean"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []bool{true, false, false} {
		if captures[index].Stripped != want {
			t.Fatalf("capture %d: stripped = %v, want %v", index, captures[index].Stripped, want)
		}
	}
}
