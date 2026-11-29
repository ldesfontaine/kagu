package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

// R-B1-12 : la bibliothèque sert, sans session ni jeton, les trois fichiers
// d'une version importée tels qu'importés, et rien d'autre ; un binaire
// changé depuis l'import n'est pas servi.
func TestReleaseFiles_ServeTheVerifiedFilesWithoutASession(t *testing.T) {
	server := newTestServer(t)
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	server.releases = release.NewLibrary(server.state, release.Keys{Current: public})
	dir := releasetest.Write(t, private, "v1.0.0", releasetest.Binaries("v1.0.0", "amd64"))
	if _, _, err := server.releases.Import(dir); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}
	for _, name := range []string{brand.ReleaseSumsFile, brand.ReleaseSignatureFile, release.BinaryName("amd64")} {
		want, _ := os.ReadFile(filepath.Join(dir, name))
		if got := get("/releases/v1.0.0/" + name); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), want) {
			t.Errorf("%s: %d", name, got.Code)
		}
	}
	for _, path := range []string{"/releases/v1.0.0/" + release.BinaryName("arm64"), "/releases/v9.9.9/" + brand.ReleaseSumsFile, "/releases/latest/" + brand.ReleaseSumsFile, "/releases/v1.0.0/server.key"} {
		if got := get(path); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, got.Code)
		}
	}
	if err := server.state.WriteFile("releases/v1.0.0/"+release.BinaryName("amd64"), []byte("changed"), 0o640); err != nil {
		t.Fatal(err)
	}
	if got := get("/releases/v1.0.0/" + release.BinaryName("amd64")); got.Code == http.StatusOK {
		t.Fatal("a changed binary was served")
	}
}

// R-B2-10 : une version que la note des clés retirées refuse n'est plus
// servie (404, raison en WARN) ; un fichier illisible reste une panne (500).
func TestR_B2_10_ARetiredReleaseIsNotServedAndAnUnreadableFileIsAnError(t *testing.T) {
	server := newTestServer(t)
	var journal bytes.Buffer
	server.logger = slog.New(slog.NewTextHandler(&journal, &slog.HandlerOptions{Level: slog.LevelDebug}))
	former, formerPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	backup, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	server.releases = release.NewLibrary(server.state, release.Keys{Current: former, Backup: backup})
	// Dans cet ordre : la version de secours retire la courante.
	for _, imported := range []struct {
		version string
		private release.PrivateKey
	}{{"v1.0.2", formerPrivate}, {"v1.0.3", backupPrivate}} {
		dir := releasetest.Write(t, imported.private, imported.version, releasetest.Binaries(imported.version, "amd64"))
		if _, _, err := server.releases.Import(dir); err != nil {
			t.Fatal(err)
		}
	}
	get := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}
	for _, name := range []string{brand.ReleaseSumsFile, brand.ReleaseSignatureFile, release.BinaryName("amd64")} {
		journal.Reset()
		if got := get("/releases/v1.0.2/" + name); got.Code != http.StatusNotFound {
			t.Errorf("retired %s: %d", name, got.Code)
		}
		if line := journal.String(); !strings.Contains(line, "level=WARN") || strings.Contains(line, "level=ERROR") {
			t.Errorf("retired %s journal: %q", name, line)
		}
	}
	if got := get("/releases/v1.0.3/" + brand.ReleaseSumsFile); got.Code != http.StatusOK {
		t.Errorf("a release of the backup key: %d", got.Code)
	}

	// Négatif : un fichier illisible n'est pas un refus attendu.
	journal.Reset()
	if err := server.state.Remove("releases/v1.0.3/" + brand.ReleaseSumsFile); err != nil {
		t.Fatal(err)
	}
	if err := server.state.Mkdir("releases/v1.0.3/"+brand.ReleaseSumsFile, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := get("/releases/v1.0.3/" + brand.ReleaseSumsFile); got.Code != http.StatusInternalServerError {
		t.Errorf("an unreadable file: %d", got.Code)
	}
	if !strings.Contains(journal.String(), "level=ERROR") {
		t.Errorf("an unreadable file journal: %q", journal.String())
	}
}
