package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le retour automatique remet aussi conf/ (R-D4-6). Ces tests posent conf/ à
// la main, avec le format de liste de T06-31 (service_update_conf_helpers_test.go).

// confScene est un service déjà déployé avec des fichiers déclarés, un
// fichier que l'agent n'a pas écrit et le dossier des routes de D5.
type confScene struct {
	b       *safetyBench
	service string
}

var (
	// Des octets qui ne sont pas du texte, sans saut de ligne final : la copie
	// doit les rendre tels quels.
	oldNginx = []byte("server { listen 80; }\x00\xff\r\n# sans fin de ligne")
	oldExtra = []byte("extra d'avant\n")
	notes    = []byte("à l'opérateur, pas à l'agent\n")
	route    = []byte("http: {}\n")
)

func newConfScene(t *testing.T) *confScene {
	t.Helper()
	b := newSafetyBench(t)
	s := &confScene{b: b, service: b.path("nextcloud")}
	// Par défaut aucun conteneur : les tests d'armement ne jugent pas la santé.
	b.engine.states = func(int, time.Duration) []dockerapi.Container { return nil }
	writeConfFile(t, s.conf("app", "nginx.conf"), oldNginx, 0o644)
	writeConfFile(t, s.conf("app", "extra.conf"), oldExtra, 0o644)
	writeConfList(t, s.service, "app/nginx.conf", "app/extra.conf")
	writeConfFile(t, s.conf("notes.txt"), notes, 0o644)
	writeConfFile(t, s.conf("routes", confRoutesMarkerName), nil, 0o644)
	writeConfFile(t, s.conf("routes", "r.yml"), route, 0o644)
	return s
}

func (s *confScene) conf(parts ...string) string {
	return filepath.Join(append([]string{s.service, confDirName}, parts...)...)
}

func (s *confScene) previous(parts ...string) string {
	return filepath.Join(append([]string{s.service, confPreviousDirName}, parts...)...)
}

// newVersionWrites remplace l'écriture du service : celle d'avant, puis ce
// que fait la version nouvelle de conf/.
func (s *confScene) newVersionWrites(change func()) {
	s.b.tools.writeFiles = func(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
		lines, err := writeServiceFiles(dir, job)
		change()
		return lines, err
	}
}

// failsHealth : la montée devient malsaine, la version d'avant est saine.
func (s *confScene) failsHealth() {
	s.b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		if ups == 1 {
			return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, s.b.now)}
		}
		return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, s.b.now)}
	}
}

func (s *confScene) upgrade(t *testing.T) error {
	t.Helper()
	_, err := s.b.tools.deployAndJudge(context.Background(), s.b.upgradeJob())
	return err
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return content
}

func mustBeAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s should be gone: %v", name, err)
	}
}

func mustHold(t *testing.T, name string, want []byte) {
	t.Helper()
	if got := mustRead(t, name); !bytes.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", name, got, want)
	}
}

func TestR_D4_6_AnUnhealthyFileChangePutsThePreviousConfBack(t *testing.T) {
	for _, outcome := range []string{"unhealthy", "compose failed"} {
		t.Run(outcome, func(t *testing.T) {
			s := newConfScene(t)
			s.failsHealth()
			if outcome == "compose failed" {
				s.b.compose.onUp = func(rank int) error {
					s.b.upAt = s.b.now
					if rank == 1 {
						return errors.New("pull access denied")
					}
					return nil
				}
			}
			oldList := mustRead(t, s.conf(confFileListName))
			oldCompose := s.b.read(t, "compose.yml")
			s.newVersionWrites(func() {
				writeConfFile(t, s.conf("app", "nginx.conf"), []byte("server { listen 8080; }\n"), 0o644)
				_ = os.Remove(s.conf("app", "extra.conf"))
				writeConfFile(t, s.conf("app", "added.conf"), []byte("ajouté par la version ratée\n"), 0o644)
				writeConfList(t, s.service, "app/nginx.conf", "app/added.conf")
				// D5 écrit une route pendant la fenêtre : ce n'est pas à l'agent des fichiers.
				writeConfFile(t, s.conf("routes", "late.yml"), []byte("late\n"), 0o644)
			})

			err := s.upgrade(t)
			if got := updateReasonOf(t, err); got != agentwire.ReasonRolledBackVersion {
				t.Fatalf("reason %q (%v)", got, err)
			}

			mustHold(t, s.conf("app", "nginx.conf"), oldNginx)
			mustHold(t, s.conf("app", "extra.conf"), oldExtra)
			mustBeAbsent(t, s.conf("app", "added.conf"))
			mustHold(t, s.conf(confFileListName), oldList)
			if got := mode(t, s.conf("app", "nginx.conf")); got != 0o644 {
				t.Fatalf("mode %o", got)
			}
			// Ce que l'agent n'a pas écrit n'a pas bougé.
			mustHold(t, s.conf("notes.txt"), notes)
			mustHold(t, s.conf("routes", "r.yml"), route)
			mustHold(t, s.conf("routes", "late.yml"), []byte("late\n"))
			if _, err := os.Lstat(s.conf("routes", confRoutesMarkerName)); err != nil {
				t.Fatalf("the routes marker went away: %v", err)
			}
			if s.b.read(t, "compose.yml") != oldCompose || s.b.markerExists() {
				t.Fatal("compose not back or marker left")
			}
		})
	}
}

func TestR_D4_6_TheEnvAndTheConfComeBackTogether(t *testing.T) {
	s := newConfScene(t)
	s.failsHealth()
	writeConfFile(t, filepath.Join(s.service, ".env"), []byte("OLD=old-value-1\n"), 0o600)
	s.newVersionWrites(func() {
		writeConfFile(t, s.conf("app", "nginx.conf"), []byte("new\n"), 0o644)
		writeConfFile(t, filepath.Join(s.service, ".env"), []byte("NEW=new-value-2\n"), 0o600)
	})
	job := s.b.upgradeJob()
	job.params.EnvSent, job.hasEnv, job.env = true, true, "NEW=new-value-2\n"
	_, _ = s.b.tools.deployAndJudge(context.Background(), job)
	mustHold(t, s.conf("app", "nginx.conf"), oldNginx)
	mustHold(t, filepath.Join(s.service, ".env"), []byte("OLD=old-value-1\n"))
}

func TestR_D4_6_AFirstFilesDeclarationIsTakenBackWhole(t *testing.T) {
	b := newSafetyBench(t)
	s := &confScene{b: b, service: b.path("nextcloud")}
	s.failsHealth()
	writeConfFile(t, s.conf("notes.txt"), notes, 0o644)
	s.newVersionWrites(func() {
		writeConfFile(t, s.conf("app", "nginx.conf"), []byte("new\n"), 0o644)
		writeConfList(t, s.service, "app/nginx.conf")
	})
	if got := updateReasonOf(t, s.upgrade(t)); got != agentwire.ReasonRolledBackVersion {
		t.Fatalf("reason %q", got)
	}
	mustBeAbsent(t, s.conf("app", "nginx.conf"))
	// Rien n'était gardé : la liste revient vide, elle ne nomme plus rien.
	mustHold(t, s.conf(confFileListName), []byte("[]"))
	mustHold(t, s.conf("notes.txt"), notes)
}

func TestR_D4_6_AWriteFailurePutsTheConfBackWithoutRunningCompose(t *testing.T) {
	s := newConfScene(t)
	s.b.engine.states = func(int, time.Duration) []dockerapi.Container { return nil }
	s.b.tools.writeFiles = func(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
		_, _ = writeServiceFiles(dir, job)
		writeConfFile(t, s.conf("app", "nginx.conf"), []byte("moitié écrit"), 0o644)
		return nil, failWith(agentwire.ReasonPathUnwritable, errors.New("disk error"))
	}
	if _, err := s.b.tools.deployAndJudge(context.Background(), s.b.upgradeJob()); err == nil {
		t.Fatal("expected the write failure")
	}
	mustHold(t, s.conf("app", "nginx.conf"), oldNginx)
	if len(s.b.compose.upDirs) != 0 || s.b.markerExists() {
		t.Fatal("Compose ran or the marker stayed")
	}
}

func TestR_D4_6_AnInterruptedWindowPutsTheConfBackAfterARestart(t *testing.T) {
	s := newConfScene(t)
	s.b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		if ups == 0 {
			return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, s.b.now)}
		}
		return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, s.b.now)}
	}
	// L'agent arme, écrit la version nouvelle, puis tombe.
	if _, err := s.b.tools.armRollback(mustOpen(t, s.service), s.b.upgradeJob()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.service, composeFileName), []byte(newerCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	writeConfFile(t, s.conf("app", "nginx.conf"), []byte("new\n"), 0o644)
	writeConfFile(t, s.conf("app", "added.conf"), []byte("new\n"), 0o644)
	writeConfList(t, s.service, "app/nginx.conf", "app/added.conf")

	// Au redémarrage, tout vient du marqueur lu sur disque.
	marker, found, err := s.b.tools.loadMarker("nextcloud")
	if err != nil || !found {
		t.Fatalf("marker found %v: %v", found, err)
	}
	window := s.b.tools.openWindow(s.b.root, marker, nil, &deployTrail{})
	if _, err := s.b.tools.judgeWindow(context.Background(), window); updateReasonOf(t, err) != agentwire.ReasonRolledBackVersion {
		t.Fatalf("err %v", err)
	}
	mustHold(t, s.conf("app", "nginx.conf"), oldNginx)
	mustHold(t, s.conf("app", "extra.conf"), oldExtra)
	mustBeAbsent(t, s.conf("app", "added.conf"))
	mustHold(t, s.conf("notes.txt"), notes)
}

// Le marqueur d'un agent d'avant T06-32 n'a rien à dire de conf/ : le retour
// ne la touche pas. Garde : verte avant comme après.
func TestR_D4_6_AMarkerWrittenBeforeTheConfRollbackLeavesConfAlone(t *testing.T) {
	s := newConfScene(t)
	s.b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		if ups == 0 {
			return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, s.b.now)}
		}
		return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, s.b.now)}
	}
	if err := copyRegular(mustOpen(t, s.service), composeFileName, previousComposeName, composeFileMode, agentwire.MaxComposeBytes); err != nil {
		t.Fatal(err)
	}
	writeConfFile(t, s.conf("app", "nginx.conf"), []byte("new\n"), 0o644)
	marker := updateMarker{RunID: "run_up", Project: "nextcloud", Folder: "nextcloud", Phase: phaseWatching, Safety: agentwire.DefaultServiceRollback(), Deadline: s.b.now.Add(time.Minute)}
	if err := s.b.tools.saveMarker(marker); err != nil {
		t.Fatal(err)
	}
	window := s.b.tools.openWindow(s.b.root, marker, nil, &deployTrail{})
	if _, err := s.b.tools.judgeWindow(context.Background(), window); updateReasonOf(t, err) != agentwire.ReasonRolledBackVersion {
		t.Fatalf("err %v", err)
	}
	mustHold(t, s.conf("app", "nginx.conf"), []byte("new\n"))
	mustHold(t, s.conf("notes.txt"), notes)
}

func TestR_D4_6_ArmingKeepsTheListedFilesAndTheListOnly(t *testing.T) {
	s := newConfScene(t)
	writeConfFile(t, s.conf("big.bin"), bytes.Repeat([]byte{1}, 1<<20), 0o644)
	// Une garde d'une montée plus ancienne : elle ne survit pas.
	writeConfFile(t, s.previous("stale", "gone.conf"), []byte("vieux\n"), 0o644)

	if _, err := s.b.tools.armRollback(mustOpen(t, s.service), s.b.upgradeJob()); err != nil {
		t.Fatal(err)
	}
	mustHold(t, s.previous("app", "nginx.conf"), oldNginx)
	mustHold(t, s.previous("app", "extra.conf"), oldExtra)
	// La liste d'avant est celle que le marqueur garde (ConfKeys), remise au retour.
	if marker, found, err := s.b.tools.loadMarker("nextcloud"); err != nil || !found || !marker.Conf || !slices.Equal(marker.ConfKeys, []string{"app/extra.conf", "app/nginx.conf"}) {
		t.Fatalf("marker %+v found %v: %v", marker, found, err)
	}
	for _, notKept := range [][]string{{"notes.txt"}, {"big.bin"}, {"routes"}, {"stale"}} {
		mustBeAbsent(t, s.previous(notKept...))
	}
}

func TestR_D4_6_ArmingAcceptsAFileOfExactlyTheDeclaredBound(t *testing.T) {
	s := newConfScene(t)
	exact := bytes.Repeat([]byte{'a'}, agentwire.MaxConfFileBytes)
	writeConfFile(t, s.conf("app", "nginx.conf"), exact, 0o644)
	if _, err := s.b.tools.armRollback(mustOpen(t, s.service), s.b.upgradeJob()); err != nil {
		t.Fatalf("a file of the bound must be kept: %v", err)
	}
	mustHold(t, s.previous("app", "nginx.conf"), exact)
}

// Ce que l'armement ne peut pas garder fidèlement n'écrit rien hors de
// conf.previous/ : un fichier trop gros refuse la montée (aucun marqueur), une
// entrée forgée n'est pas gardée, un lien listé (path_outside_right) ou un dossier
// listé (path_unwritable) refuse l'armement, jamais suivi.
func TestR_D4_6_ArmingRefusesWhatItCouldNotKeepFaithfully(t *testing.T) {
	outside := outsideConf
	cases := []struct {
		name  string
		setup func(t *testing.T, s *confScene)
	}{
		{"a listed file that is a link", func(t *testing.T, s *confScene) {
			_ = os.Remove(s.conf("app", "nginx.conf"))
			if err := os.Symlink(outside(s), s.conf("app", "nginx.conf")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a listed file over the bound", func(t *testing.T, s *confScene) {
			writeConfFile(t, s.conf("app", "nginx.conf"), bytes.Repeat([]byte{'a'}, agentwire.MaxConfFileBytes+1), 0o644)
		}},
		{"a listed folder", func(t *testing.T, s *confScene) {
			_ = os.Remove(s.conf("app", "nginx.conf"))
			if err := os.Mkdir(s.conf("app", "nginx.conf"), 0o750); err != nil {
				t.Fatal(err)
			}
		}},
		{"a list that climbs out of conf", func(t *testing.T, s *confScene) {
			writeConfList(t, s.service, "app/nginx.conf", "../.env")
		}},
		{"a list that climbs twice", func(t *testing.T, s *confScene) {
			writeConfList(t, s.service, "app/../../outside.txt")
		}},
		{"a list with an absolute path", func(t *testing.T, s *confScene) {
			writeConfList(t, s.service, "/etc/hostname")
		}},
		{"a list with an empty name", func(t *testing.T, s *confScene) {
			writeConfList(t, s.service, "")
		}},
		{"a list that is not JSON", func(t *testing.T, s *confScene) {
			writeConfFile(t, s.conf(confFileListName), []byte("app/nginx.conf\n"), 0o600)
		}},
		{"a list that cites itself", func(t *testing.T, s *confScene) {
			writeConfList(t, s.service, confFileListName)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newConfScene(t)
			writeConfFile(t, outside(s), []byte("dehors\n"), 0o644)
			writeConfFile(t, filepath.Join(s.service, ".env"), []byte("OLD=old-value-1\n"), 0o600)
			c.setup(t, s)

			_, err := s.b.tools.armRollback(mustOpen(t, s.service), s.b.upgradeJob())
			if c.name == "a listed file over the bound" && err == nil {
				t.Fatal("the arming should refuse")
			}
			if c.name == "a listed file that is a link" {
				if err == nil {
					t.Fatal("a listed link must refuse the arming")
				}
				if got := updateReasonOf(t, err); got != agentwire.ReasonPathOutsideRight {
					t.Fatalf("reason %q, want %q", got, agentwire.ReasonPathOutsideRight)
				}
			}
			if c.name == "a listed folder" {
				if err == nil {
					t.Fatal("a listed folder must refuse the arming")
				}
				if got := updateReasonOf(t, err); got != agentwire.ReasonPathUnwritable {
					t.Fatalf("reason %q, want %q", got, agentwire.ReasonPathUnwritable)
				}
			}
			if err != nil {
				if got := updateReasonOf(t, err); got != agentwire.ReasonNoPrevious && got != agentwire.ReasonPathUnwritable && got != agentwire.ReasonPathOutsideRight {
					t.Fatalf("reason %q (%v)", got, err)
				}
				if s.b.markerExists() {
					t.Fatal("a refused arming left a marker")
				}
			}
			mustHold(t, outside(s), []byte("dehors\n"))
			mustHold(t, filepath.Join(s.service, ".env"), []byte("OLD=old-value-1\n"))
		})
	}
}

// outsideConf est un fichier du dossier du service, hors de conf/.
func outsideConf(s *confScene) string { return filepath.Join(s.service, "outside.txt") }

// Le dossier des routes est à D5 : la liste ne le nomme pas, le retour n'y
// touche pas, même une route écrite pendant la fenêtre.
func TestR_D4_6_TheRoutesFolderIsNeverKeptNorRemoved(t *testing.T) {
	s := newConfScene(t)
	s.failsHealth()
	s.newVersionWrites(func() {
		writeConfList(t, s.service, "app/nginx.conf", "app/added.conf")
		writeConfFile(t, s.conf("app", "added.conf"), []byte("new\n"), 0o644)
		writeConfFile(t, s.conf("routes", "late.yml"), []byte("late\n"), 0o644)
	})
	_ = s.upgrade(t)
	mustBeAbsent(t, s.previous("routes", "r.yml"))
	mustHold(t, s.conf("routes", "r.yml"), route)
	mustHold(t, s.conf("routes", "late.yml"), []byte("late\n"))
}

// Une liste forgée par la version nouvelle ne fait retirer que du conf/ de
// l'agent : ni le dossier du service, ni un fichier d'ailleurs.
func TestR_D4_6_AForgedNewListNeverRemovesOutsideConf(t *testing.T) {
	s := newConfScene(t)
	s.failsHealth()
	writeConfFile(t, filepath.Join(s.service, "data", "precious.txt"), []byte("précieux\n"), 0o644)
	writeConfFile(t, outsideConf(s), []byte("dehors\n"), 0o644)
	s.newVersionWrites(func() {
		writeConfList(t, s.service, "app/nginx.conf", "../data/precious.txt", "../outside.txt", "../compose.yml", "/etc/hostname")
	})
	_ = s.upgrade(t)
	mustHold(t, filepath.Join(s.service, "data", "precious.txt"), []byte("précieux\n"))
	mustHold(t, outsideConf(s), []byte("dehors\n"))
	if _, err := os.Lstat(filepath.Join(s.service, composeFileName)); err != nil {
		t.Fatalf("compose.yml removed: %v", err)
	}
}

// Une version nouvelle qui met un lien là où l'ancien fichier était : le
// retour n'écrit jamais à travers le lien.
func TestR_D4_6_TheReturnNeverWritesThroughALink(t *testing.T) {
	t.Run("a link in place of a listed file", func(t *testing.T) {
		s := newConfScene(t)
		s.failsHealth()
		writeConfFile(t, outsideConf(s), []byte("dehors\n"), 0o644)
		s.newVersionWrites(func() {
			_ = os.Remove(s.conf("app", "nginx.conf"))
			if err := os.Symlink(outsideConf(s), s.conf("app", "nginx.conf")); err != nil {
				t.Fatal(err)
			}
		})
		_ = s.upgrade(t)
		mustHold(t, outsideConf(s), []byte("dehors\n"))
		// La remise de ce fichier est refusée : le lien reste, rien n'est écrit au travers.
		if info, err := os.Lstat(s.conf("app", "nginx.conf")); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the link was replaced or followed: %v %v", info, err)
		}
	})
	t.Run("a link in place of the unit folder", func(t *testing.T) {
		s := newConfScene(t)
		s.failsHealth()
		elsewhere := filepath.Join(s.service, "elsewhere")
		writeConfFile(t, filepath.Join(elsewhere, "keep.txt"), []byte("garde\n"), 0o644)
		s.newVersionWrites(func() {
			if err := os.RemoveAll(s.conf("app")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, s.conf("app")); err != nil {
				t.Fatal(err)
			}
		})
		_ = s.upgrade(t)
		entries, err := os.ReadDir(elsewhere)
		if err != nil || len(entries) != 1 {
			t.Fatalf("the data folder was written through the link: %v %v", entries, err)
		}
		mustHold(t, filepath.Join(elsewhere, "keep.txt"), []byte("garde\n"))
	})
}
