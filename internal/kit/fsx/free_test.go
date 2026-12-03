package fsx

import (
	"path/filepath"
	"testing"
)

func TestFreeBytesUnderClimbsToTheExistingFolder(t *testing.T) {
	dir := t.TempDir()
	existing, err := FreeBytesUnder(dir)
	if err != nil || existing == 0 {
		t.Fatalf("existing folder: %d, %v", existing, err)
	}
	missing, err := FreeBytesUnder(filepath.Join(dir, "not", "yet", "there"))
	if err != nil || missing == 0 {
		t.Fatalf("missing folder must be measured under the closest existing one: %d, %v", missing, err)
	}
}
