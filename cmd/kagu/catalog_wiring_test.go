package main

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

const wiringModel = `model: 1
name: alpha
version: 1
title: Alpha
summary: Un modèle d'essai.
category: security
nature: application
needs: { memory: 128M, disk: 1G }
service:
  units:
    - name: app
      image: docker.io/example/alpha
      version: "1.0.0"
      digest: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
      updates: watch
`

// trustKey pose une clé de version à la place de celle du binaire, le temps du test.
func trustKey(t *testing.T) (release.PublicKey, release.PrivateKey) {
	t.Helper()
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	previous := embeddedReleaseKeys
	embeddedReleaseKeys = func() (release.Keys, error) { return release.Keys{Current: public}, nil }
	t.Cleanup(func() { embeddedReleaseKeys = previous })
	return public, private
}

func countCatalogModels(t *testing.T, stateDir string) int {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(stateDir, brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var count int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM catalog_models WHERE source = 'release'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// Q-T08-02-1 (a) : avec une clé de version, les composants posent le
// remplissage du catalogue sur le serveur ; sans clé, rien ne se relit.
func TestR_D6_4_ServeWiresTheCatalogSyncOnlyWithAReleaseKey(t *testing.T) {
	root, db := storetest.OpenWithStateDir(t)
	cfg := config.Default()
	trustKey(t)
	parts, err := buildComponents(cfg, root, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if parts.serverOptions(cfg).CatalogSync == nil {
		t.Fatal("a release key is embedded and the server has no CatalogSync")
	}

	embeddedReleaseKeys = func() (release.Keys, error) { return release.Keys{}, release.ErrNoTrustedKey }
	bare, err := buildComponents(cfg, root, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if bare.serverOptions(cfg).CatalogSync != nil {
		t.Fatal("no release key, yet a CatalogSync is wired")
	}
}

// Q-T08-02-1 (a) : au démarrage, serve relit la bibliothèque sans qu'aucun
// import ne passe par lui.
func TestR_D6_4_ServeReadsTheLibraryAtStartup(t *testing.T) {
	root, db := storetest.OpenWithStateDir(t)
	public, private := trustKey(t)
	files := releasetest.Binaries("v0.0.2", "amd64")
	files["catalog.tar.gz"] = releasetest.CatalogArchive(t, map[string]string{"alpha": wiringModel})
	library := release.NewLibrary(root, release.Keys{Current: public})
	if _, _, err := library.Import(releasetest.Write(t, private, "v0.0.2", files)); err != nil {
		t.Fatal(err)
	}
	parts, err := buildComponents(config.Default(), root, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if got := countCatalogModels(t, root.Name()); got != 0 {
		t.Fatalf("%d rows before the startup", got)
	}
	syncCatalogAtStartup(context.Background(), slog.New(slog.DiscardHandler), parts)
	if got := countCatalogModels(t, root.Name()); got != 1 {
		t.Fatalf("%d rows after the startup, want 1", got)
	}
}
