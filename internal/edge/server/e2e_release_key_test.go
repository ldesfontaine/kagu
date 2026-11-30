package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

// e2eReleaseKeyScenePath est la route du seul serveur de parcours qui joue
// une version de secours (web/e2e/cle-retiree.spec.ts) : sans elle, les
// données fictives n'ont aucune clé retirée et l'alerte n'existe pas.
const e2eReleaseKeyScenePath = "/__e2e/release-key-scene"

// e2eReleaseKeyScene importe, par la vraie bibliothèque, une version signée
// par la clé de secours : la note de son état retire la courante, comme sur
// une machine. La veille lit cette note, comme `serve` le fait chaque minute.
type e2eReleaseKeyScene struct {
	ts      *testServer
	state   *os.Root
	mu      sync.Mutex
	library *release.Library
	remedy  string
	retired release.PublicKey
}

// e2eWithReleaseKeyScene signe la version de remède (clés tirées ici) et rend
// le serveur du parcours, la route de la scène en tête.
func e2eWithReleaseKeyScene(t *testing.T, ts *testServer, next http.Handler) http.Handler {
	t.Helper()
	current, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	backup, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	// Son propre état : la bibliothèque des scènes de la colonne Agent ne doit
	// pas lire une version signée d'autres clés.
	state, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	scene := &e2eReleaseKeyScene{
		ts:      ts,
		state:   state,
		library: release.NewLibrary(state, release.Keys{Current: current, Backup: backup}),
		remedy:  releasetest.Write(t, backupPrivate, "v0.0.9", releasetest.Binaries("v0.0.9", "amd64")),
		retired: current,
	}
	return e2eSceneRoute(e2eReleaseKeyScenePath, scene.play, next)
}

// Les scènes : « remedy » importe la version de secours puis laisse la veille
// lire la note ; « reset » rend les données fictives (plus de note, plus
// d'alerte), pour que les autres parcours ne la voient pas.
func (scene *e2eReleaseKeyScene) play(ctx context.Context, name string) error {
	scene.mu.Lock()
	defer scene.mu.Unlock()
	watch := alert.NewReleaseKeyWatch(scene.ts.alerts, func() ([]release.PublicKey, error) { return release.RetiredKeys(scene.state) })
	switch name {
	case "remedy":
		// Rejouée, la scène ne retire rien de plus : la clé est déjà dans la note.
		if _, _, err := scene.library.Import(scene.remedy); err != nil {
			return fmt.Errorf("import the backup-signed release: %w", err)
		}
		watch.Check(ctx)
	case "reset":
		if err := scene.state.Remove(brand.RetiredKeysFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		scene.ts.alerts.Resolve(ctx, alert.KindReleaseKeyRetired, alert.Object{Kind: alert.ObjectServer, ID: "release-key:" + scene.retired.ID()})
	default:
		return fmt.Errorf("unknown scene %q", name)
	}
	return nil
}
