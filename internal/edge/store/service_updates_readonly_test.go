package store

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// R-D2-8, un seul historique écrit. service_updates reste lisible une
// version (D2 §5, X-14) : aucun code du store n'y écrit plus, la lecture
// (LatestServiceUpdate) reste. La retirer est un ticket à part.
func TestR_D2_8_NoStoreCodeWritesServiceUpdates(t *testing.T) {
	write := regexp.MustCompile(`(?i)\b(INSERT\s+(OR\s+\w+\s+)?INTO|UPDATE|DELETE\s+FROM|REPLACE\s+INTO)\s+service_updates\b`)
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := write.Find(source); found != nil {
			t.Errorf("%s writes service_updates (%q): only service_releases is written", name, found)
		}
	}
}

// La lecture reste : une ligne écrite par une version d'avant se relit.
func TestR_D2_8_TheStoreStillReadsServiceUpdates(t *testing.T) {
	source, err := os.ReadFile("service_updates.go")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?s)func \(db \*DB\) LatestServiceUpdate\(.*FROM service_updates`).Match(source) {
		t.Fatal("LatestServiceUpdate no longer reads service_updates: the table stays readable one version")
	}
}
