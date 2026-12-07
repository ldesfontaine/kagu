package main

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// Les tests de T08-05 sur la commande `catalog import` : root la lance, par la
// socket de serve ; elle montre chaque modèle, et chaque refus avec sa ligne.

// runCatalogAgainst lance « catalog import <archive> » sous l'uid euid contre
// un faux serveur, et rend la sortie, l'erreur et ce que le serveur a reçu.
func runCatalogAgainst(t *testing.T, euid int, status int, answer string, archive []byte) (string, *fakeAdmin, error) {
	t.Helper()
	configPath, stateDir := writeShortConfig(t)
	fake := &fakeAdmin{}
	serveOnControlSocket(t, stateDir, fake.handler(catalogImportPath, status, answer))
	file := filepath.Join(shortDir(t), "catalog.tar.gz")
	if err := os.WriteFile(file, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := catalogCommand([]string{"import", "-config", configPath, file}, &out, euid)
	return out.String(), fake, err
}

func TestR_D6_4_CatalogImportSendsTheArchiveAndSaysWhatEachModelBecame(t *testing.T) {
	answer := `{"hash":"sha256:aa","imported":true,
		"models":[{"name":"gamma","version":2,"title":"Gamma","outcome":"added"},{"name":"beta","version":1,"title":"Beta","outcome":"unchanged"}],
		"refusals":[{"model":"alpha","line":0,"key":"catalog.name_official"},{"model":"delta","line":12,"key":"manifest.type_invalid"},{"model":"vector","line":0,"key":"catalog.icon_svg"}]}`
	archive := []byte("\x1f\x8b archive bytes")
	out, fake, err := runCatalogAgainst(t, 0, http.StatusOK, answer, archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.received) != 1 {
		t.Fatalf("the server received %d requests", len(fake.received))
	}
	if sent, err := base64.StdEncoding.DecodeString(fake.received[0]["archive"]); err != nil || !bytes.Equal(sent, archive) {
		t.Fatalf("archive sent: %q %v", sent, err)
	}
	for _, want := range []string{
		"Importé : gamma, version 2.",
		"Déjà importé : beta, version 1.",
		"Refusé : alpha : Ce nom est celui d'un modèle officiel",
		"Refusé : delta, ligne 12 : manifest.type_invalid",
		"Refusé : vector : Une icône SVG est refusée",
		"1 importé(s), 1 déjà là, 3 refusé(s).",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
}

// Importer est un geste de root : un autre compte est refusé avant toute
// lecture de l'archive et tout appel au serveur.
func TestR_D6_4_CatalogImportIsRootOnly(t *testing.T) {
	_, fake, err := runCatalogAgainst(t, 1000, http.StatusOK, `{}`, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("a non-root account: %v", err)
	}
	if len(fake.received) != 0 {
		t.Fatalf("the server was called %d times", len(fake.received))
	}
}

func TestR_D6_4_CatalogImportRefusesWhatTheServerRefuses(t *testing.T) {
	_, _, err := runCatalogAgainst(t, 0, http.StatusUnprocessableEntity, `{"error":"catalog.archive_refused"}`, []byte("garbage"))
	if err == nil || !strings.Contains(err.Error(), "pas lisible") {
		t.Fatalf("got %v", err)
	}
	_, _, err = runCatalogAgainst(t, 0, http.StatusForbidden, `{"error":"forbidden"}`, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("a socket that refuses the peer: %v", err)
	}
}

func TestR_D6_4_CatalogImportRefusesAMissingOrOversizedArchive(t *testing.T) {
	configPath, stateDir := writeShortConfig(t)
	fake := &fakeAdmin{}
	serveOnControlSocket(t, stateDir, fake.handler(catalogImportPath, http.StatusOK, `{}`))
	for name, args := range map[string][]string{
		"no archive":      {"import", "-config", configPath},
		"unknown gesture": {"export"},
		"no gesture":      nil,
		"missing file":    {"import", "-config", configPath, filepath.Join(shortDir(t), "absent.tar.gz")},
	} {
		if err := catalogCommand(args, &bytes.Buffer{}, 0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	big := filepath.Join(shortDir(t), "big.tar.gz")
	if err := os.WriteFile(big, make([]byte, catalog.MaxImportBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := catalogCommand([]string{"import", "-config", configPath, big}, &bytes.Buffer{}, 0); err == nil || !strings.Contains(err.Error(), "trop grosse") {
		t.Fatalf("an oversized archive: %v", err)
	}
	if len(fake.received) != 0 {
		t.Fatalf("the server was called %d times", len(fake.received))
	}
}

// serve câble l'importeur de root même sans clé de version : rien n'y est
// signé, la bibliothèque des versions n'y sert pas.
func TestR_D6_4_ServeWiresTheImporterWithoutAReleaseKey(t *testing.T) {
	root, db := storetest.OpenWithStateDir(t)
	cfg := config.Default()
	previous := embeddedReleaseKeys
	t.Cleanup(func() { embeddedReleaseKeys = previous })
	embeddedReleaseKeys = func() (release.Keys, error) { return release.Keys{}, release.ErrNoTrustedKey }
	parts, err := buildComponents(cfg, root, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if parts.serverOptions(cfg).CatalogImport == nil {
		t.Fatal("no CatalogImport wired without a release key")
	}
}
