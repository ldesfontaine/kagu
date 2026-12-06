package agent

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var (
	confFileListName = path.Base(confFileList)
	confDirName      = agentwire.ConfDirName
	// Le dossier des routes (D5) ne se garde ni ne se retire.
	confRoutesMarkerName = "." + brand.ID + "-routes"
	confPreviousDirName  = previousConfDir
)

// writeConfList écrit conf/.kagu-files comme l'agent de T06-31 le tiendra :
// un tableau JSON de chemins relatifs à conf/, en 0600.
func writeConfList(t *testing.T, serviceDir string, entries ...string) {
	t.Helper()
	// Triée comme l'écrit writeConfFiles.
	content, err := json.Marshal(slices.Sorted(slices.Values(entries)))
	if err != nil {
		t.Fatal(err)
	}
	writeConfFile(t, filepath.Join(serviceDir, confDirName, confFileListName), content, 0o600)
}

func writeConfFile(t *testing.T, name string, content []byte, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, content, perm); err != nil {
		t.Fatal(err)
	}
}
