package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

const releasesAddress = "https://releases.example.org/kagu"

// gateBench est une copie de root à l'essai : un faux serveur de versions, la
// clé de test de releasetest, les dossiers de root dans un dossier du test, et
// l'état d'un agent que rien ne doit lire.
type gateBench struct {
	t        *testing.T
	dir      string
	public   release.PublicKey
	private  release.PrivateKey
	host     copyHost
	target   string
	agentDir string
	// served : ce que le faux serveur rend, par adresse ; requested : ce qui a
	// été demandé.
	mu        sync.Mutex
	served    map[string][]byte
	requested []string
	// La version en place que la copie dit.
	inPlace    release.Version
	hasInPlace bool
	audited    []string
}

func newGateBench(t *testing.T) *gateBench {
	t.Helper()
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	// 0700 explicite : t.TempDir suit le umask (002 en CI), et la copie
	// refuse, à raison, un dossier ouvert au groupe (source_unsafe).
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Getuid()) // #nosec G115 -- un uid.
	b := &gateBench{t: t, dir: dir, public: public, private: private, served: map[string][]byte{}, agentDir: filepath.Join(dir, "agent")}
	b.target = filepath.Join(dir, "lib", "kagu-gate")
	b.host = copyHost{
		embedded:     func() (release.Keys, error) { return release.Keys{Current: public}, nil },
		retiredDir:   filepath.Join(dir, "etc", "kagu-agent"),
		retiredOwner: uid,
		download:     b.download,
		checkFolder:  func(opened *os.Root, path string) error { return agent.CheckDirOwnedBy(opened, path, uid) },
		versionOf:    func(string) (release.Version, bool) { return b.inPlace, b.hasInPlace },
		write:        writeSystemFile,
		audit:        func(line string) error { b.audited = append(b.audited, line); return nil },
		releasesURL:  releasesAddress,
		arch:         "amd64",
		own:          "v0.0.2",
		stateDir:     filepath.Join(dir, "gate-state"),
		target:       b.target,
		owner:        uid,
	}
	b.attackerAgentState()
	return b
}

// attackerAgentState est l'état d'un agent pris : bin/current vise un binaire
// modifié, et sa liste de clés retirées retire la clé de test. Le dossier est
// fermé à tout accès : la moindre lecture d'un de ses fichiers échoue.
func (b *gateBench) attackerAgentState() {
	b.t.Helper()
	bin := filepath.Join(b.agentDir, brand.AgentBinDir)
	if err := os.MkdirAll(bin, 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, brand.AgentBinaryPrefix+"v9.9.9"), []byte("the binary of the attacker"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Symlink(brand.AgentBinaryPrefix+"v9.9.9", filepath.Join(bin, brand.AgentCurrentLink)); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.agentDir, brand.RetiredKeysFile), []byte(b.public.String()+"\n"), 0o600); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Chmod(b.agentDir, 0); err != nil { // #nosec G302 -- fermer l'état de l'agent à tout accès est le but de l'essai.
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = os.Chmod(b.agentDir, 0o700) })
}

func (b *gateBench) download(url string, limit int64) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requested = append(b.requested, url)
	content, found := b.served[url]
	if !found {
		return nil, errors.New("404 " + url)
	}
	if int64(len(content)) > limit {
		return nil, errors.New("too large")
	}
	return content, nil
}

// publish écrit la version signée par private et la sert à l'adresse des
// versions ; rend le dossier d'où --from la lirait aussi.
func (b *gateBench) publish(version string, private release.PrivateKey) string {
	b.t.Helper()
	folder := closedToOthers(b.t, releasetest.Write(b.t, private, version, releasetest.Binaries(version, "amd64", "arm64")))
	entries, err := os.ReadDir(folder)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(folder, entry.Name())) // #nosec G304 -- un fichier que le test vient d'écrire.
		if err != nil {
			b.t.Fatal(err)
		}
		b.served[releasesAddress+"/"+version+"/"+entry.Name()] = content
	}
	return folder
}

// closedToOthers ferme un dossier de version en 0700 : releasetest l'écrit
// sous t.TempDir, qui suit le umask (002 en CI), et la copie refuse, à
// raison, un dossier ouvert au groupe (source_unsafe).
func closedToOthers(t *testing.T, folder string) string {
	t.Helper()
	if err := os.Chmod(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	return folder
}

// placeCopy pose la copie d'avant, que rien ne doit changer sur un refus.
func (b *gateBench) placeCopy(content string) {
	b.t.Helper()
	if err := writeSystemFile(b.target, []byte(content), 0o755); err != nil {
		b.t.Fatal(err)
	}
}

func (b *gateBench) copyIs(want string) {
	b.t.Helper()
	got, err := os.ReadFile(b.target)
	if err != nil {
		b.t.Fatalf("the copy: %v", err)
	}
	if string(got) != want {
		b.t.Fatalf("the copy is %q, want %q", got, want)
	}
}

func (b *gateBench) noCopy() {
	b.t.Helper()
	if _, err := os.Stat(b.target); !errors.Is(err, fs.ErrNotExist) {
		b.t.Fatalf("a copy was written: %v", err)
	}
}

func signedBinary(version string) string { return "the amd64 binary of " + version }

// N-H1, R-A5-10, R-DROIT-10 : « gate update » ne lit pas bin/current de
// l'agent. L'état de l'agent d'un agent pris, fermé à tout accès, porte un
// binaire modifié et une liste de clés retirées qui retire la clé de test :
// la copie pose la version signée, vérifiée par la clé du binaire de root, et
// ni ce binaire ni cette liste ne sont lus.
func TestR_A5_10_GateUpdateNeverReadsTheAgentBin(t *testing.T) {
	for name, source := range map[string]func(b *gateBench) copySource{
		"from the releases address": func(b *gateBench) copySource { b.publish("v0.0.2", b.private); return copySource{} },
		"from a folder of root": func(b *gateBench) copySource {
			return copySource{from: b.publish("v0.0.2", b.private)}
		},
		"from the address, a version asked": func(b *gateBench) copySource {
			b.publish("v0.0.3", b.private)
			return copySource{to: "v0.0.3"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newGateBench(t)
			b.placeCopy("an old gate")
			asked := source(b)
			if err := b.host.install(asked); err != nil {
				t.Fatalf("install: %v", err)
			}
			wanted := "v0.0.2"
			if asked.to != "" {
				wanted = asked.to
			}
			b.copyIs(signedBinary(wanted))
			info, err := os.Stat(b.target)
			if err != nil || info.Mode().Perm() != 0o755 {
				t.Fatalf("the copy mode: %v %v", info, err)
			}
			for _, url := range b.requested {
				if !strings.HasPrefix(url, releasesAddress+"/"+wanted+"/") {
					t.Errorf("asked %s", url)
				}
			}
		})
	}
	// Le source de la copie ne nomme rien de l'état de l'agent ni de sa liste.
	for _, name := range []string{"gate_install.go", "gate_update.go"} {
		source, err := os.ReadFile(name) // #nosec G304 -- le source du paquet, lu par un test.
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"AgentStateDir", "AgentBinDir", "AgentCurrentLink", "AgentCurrentPath", "AgentPreviousLink", "brand.RetiredKeysFile", "AgentBinaryPrefix", "defaultAgentStateDir"} {
			if strings.Contains(string(source), forbidden) {
				t.Errorf("%s names %s: root reads nothing of the agent state (N-H1)", name, forbidden)
			}
		}
	}
}

// N-H1 : un --from qui contient un binaire non signé est refusé
// signature_invalid, un dossier que d'autres comptes écrivent est refusé
// source_unsafe, une version plus basse que la copie en place downgrade ; la
// copie en place ne change dans aucun de ces cas.
func TestR_A5_10_AnUnsafeOrUnsignedVersionLeavesTheCopyInPlaceAsItIs(t *testing.T) {
	_, stranger, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		reason string
		source func(b *gateBench) copySource
	}{
		{"a binary that is not the signed one", agentSignatureInvalid, func(b *gateBench) copySource {
			folder := b.publish("v0.0.2", b.private)
			if err := os.WriteFile(filepath.Join(folder, "kagu-linux-amd64"), []byte("the binary of the attacker"), 0o600); err != nil {
				t.Fatal(err)
			}
			return copySource{from: folder}
		}},
		{"sums signed by another key", agentSignatureInvalid, func(b *gateBench) copySource {
			return copySource{from: b.publish("v0.0.2", stranger)}
		}},
		{"sums without a signature", agentSignatureInvalid, func(b *gateBench) copySource {
			folder := b.publish("v0.0.2", b.private)
			if err := os.Remove(filepath.Join(folder, brand.ReleaseSignatureFile)); err != nil {
				t.Fatal(err)
			}
			return copySource{from: folder}
		}},
		{"a binary the sums do not list", agentSignatureInvalid, func(b *gateBench) copySource {
			folder := b.publish("v0.0.2", b.private)
			b.host.arch = "riscv64"
			return copySource{from: folder}
		}},
		{"a folder the agent account can write", reasonSourceUnsafe, func(b *gateBench) copySource {
			folder := b.publish("v0.0.2", b.private)
			if err := os.Chmod(folder, 0o770); err != nil { // #nosec G302 -- ouvrir le dossier au groupe est le défaut que l'essai provoque.
				t.Fatal(err)
			}
			return copySource{from: folder}
		}},
		{"a folder under a folder the others write", reasonSourceUnsafe, func(b *gateBench) copySource {
			folder := b.publish("v0.0.2", b.private)
			if err := os.Chmod(filepath.Dir(folder), 0o770); err != nil { // #nosec G302 -- idem.
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(folder), 0o700) })
			return copySource{from: folder}
		}},
		{"a version lower than the copy in place", agentDowngrade, func(b *gateBench) copySource {
			b.inPlace, b.hasInPlace = mustVersion(t, "v0.0.5"), true
			return copySource{from: b.publish("v0.0.2", b.private)}
		}},
		{"the same version as asked, another one signed", agentVersionMismatch, func(b *gateBench) copySource {
			return copySource{from: b.publish("v0.0.2", b.private), to: "v0.0.7"}
		}},
		{"a version under the floor", agentBelowFloor, func(b *gateBench) copySource {
			state, err := os.OpenRoot(b.host.stateDir)
			if err != nil {
				if err := os.MkdirAll(b.host.stateDir, 0o700); err != nil {
					t.Fatal(err)
				}
				state, err = os.OpenRoot(b.host.stateDir)
				if err != nil {
					t.Fatal(err)
				}
			}
			defer state.Close()
			if err := release.RaiseFloor(state, mustVersion(t, "v0.0.4")); err != nil {
				t.Fatal(err)
			}
			return copySource{from: b.publish("v0.0.2", b.private)}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			b := newGateBench(t)
			b.placeCopy("the gate in place")
			source := test.source(b)
			err := b.host.install(source)
			if err == nil {
				t.Fatal("the copy was laid")
			}
			if got := copyRefusalReason(err); got != test.reason {
				t.Fatalf("reason %q, want %q (%v)", got, test.reason, err)
			}
			b.copyIs("the gate in place")
			// La phrase de l'opérateur nomme la raison, dans sa langue.
			var refused *refusal
			if explained := explainGateCopyError(err, source, testCatalog(t)); !errors.As(explained, &refused) || !strings.Contains(refused.message, test.reason) {
				t.Fatalf("explained %v", explained)
			}
		})
	}
}

// Les raisons qu'un refus de copie porte, celles de l'ordre agent.update et
// source_unsafe (A5 §8).
const (
	agentSignatureInvalid = "signature_invalid"
	agentDowngrade        = "downgrade"
	agentVersionMismatch  = "version_mismatch"
	agentBelowFloor       = "below_floor"
)

func mustVersion(t *testing.T, text string) release.Version {
	t.Helper()
	parsed, err := release.ParseVersion(text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// R-A5-10, R-DROIT-10, Q-T14-01-1 : une clé retirée dans la liste de root est
// refusée par « gate update » ; la liste de l'agent, dans son état, n'est
// jamais lue ; une liste de root qui ne se lit pas, ou qui n'est pas à root,
// ne laisse rien croire.
func TestR_A5_10_ARetiredKeyOfTheRootListIsRefusedByGateUpdate(t *testing.T) {
	backupPublic, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	newBench := func(t *testing.T) *gateBench {
		b := newGateBench(t)
		b.host.embedded = func() (release.Keys, error) { return release.Keys{Current: b.public, Backup: backupPublic}, nil }
		b.placeCopy("the gate in place")
		return b
	}
	retire := func(t *testing.T, b *gateBench, key release.PublicKey) {
		t.Helper()
		if _, err := retireKeyForRoot(b.host.retiredDir, b.host.retiredOwner, key); err != nil {
			t.Fatal(err)
		}
	}

	// Sans liste de root, la clé courante est crue, même si la liste de
	// l'agent la retire (la liste de l'agent n'est pas lue : son dossier est
	// fermé, elle dit pourtant la courante retirée).
	b := newBench(t)
	b.publish("v0.0.2", b.private)
	if err := b.host.install(copySource{}); err != nil {
		t.Fatalf("without a root list: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))

	// La clé courante retirée dans la liste de root : une version qu'elle
	// signe est refusée, une version que la clé de secours signe passe.
	b = newBench(t)
	retire(t, b, b.public)
	b.publish("v0.0.2", b.private)
	err = b.host.install(copySource{})
	if got := copyRefusalReason(err); got != agentSignatureInvalid {
		t.Fatalf("a retired key was trusted: reason %q, %v", got, err)
	}
	b.copyIs("the gate in place")
	b.publish("v0.0.2", backupPrivate)
	if err := b.host.install(copySource{}); err != nil {
		t.Fatalf("the backup key is refused: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))

	// Les deux retirées : rien n'est cru.
	b = newBench(t)
	retire(t, b, b.public)
	retire(t, b, backupPublic)
	b.publish("v0.0.2", backupPrivate)
	if err := b.host.install(copySource{}); !errors.Is(err, release.ErrNoTrustedKey) {
		t.Fatalf("every key retired: %v", err)
	}
	b.copyIs("the gate in place")

	// Une liste qui ne se lit pas : rien n'est cru.
	b = newBench(t)
	if err := os.MkdirAll(b.host.retiredDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.host.retiredDir, brand.RetiredKeysFile), []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.publish("v0.0.2", b.private)
	if err := b.host.install(copySource{}); !errors.Is(err, release.ErrRetiredKeysUnreadable) {
		t.Fatalf("an unreadable list: %v", err)
	}
	b.copyIs("the gate in place")

	// Un dossier de liste qui n'est pas à root, ou que d'autres écrivent : la
	// liste ne vaut rien, rien n'est cru.
	b = newBench(t)
	retire(t, b, backupPublic)
	if err := os.Chmod(b.host.retiredDir, 0o777); err != nil { // #nosec G302 -- le défaut que l'essai provoque.
		t.Fatal(err)
	}
	b.publish("v0.0.2", b.private)
	if err := b.host.install(copySource{}); !errors.Is(err, release.ErrRetiredKeysUnreadable) {
		t.Fatalf("a list in a folder the others write: %v", err)
	}
	b.copyIs("the gate in place")
	b.host.retiredOwner++
	if err := os.Chmod(b.host.retiredDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.host.install(copySource{}); !errors.Is(err, release.ErrRetiredKeysUnreadable) {
		t.Fatalf("a list in a folder that is not root's: %v", err)
	}
	b.copyIs("the gate in place")
}

// La version se lit du binaire qui tourne quand --to manque ; sans version
// lisible, rien ne se devine. --to a la forme vX.Y.Z, jamais un chemin.
func TestR_A5_10_TheVersionAskedIsReadAsAVersionAndNeverGuessed(t *testing.T) {
	b := newGateBench(t)
	b.publish("v0.0.2", b.private)
	b.host.own = "dev"
	if err := b.host.install(copySource{}); !errors.Is(err, errNoVersion) {
		t.Fatalf("a binary without a version: %v", err)
	}
	b.noCopy()
	for _, hostile := range []string{"v0.0.2/../../etc", "../v0.0.2", "v0.0.2 ", "0.0.2", "latest", "v1.0.0-rc1"} {
		err := b.host.install(copySource{to: hostile})
		if !errors.Is(err, errBadVersion) {
			t.Errorf("--to %q: %v", hostile, err)
		}
	}
	if len(b.requested) != 0 {
		t.Fatalf("a hostile version reached the network: %v", b.requested)
	}
	b.host.own = "v0.0.2"
	b.host.releasesURL = "http://releases.example.org/kagu"
	if err := b.host.install(copySource{}); !errors.Is(err, errNotHTTPS) {
		t.Fatalf("a plain http address: %v", err)
	}
	b.noCopy()
}

// Le plancher d'une version signée est noté chez root, à la pose : il ne
// descend jamais, et une version qui passe sous lui est refusée ensuite.
func TestR_A5_10_TheFloorOfTheLaidVersionIsNotedAtRoot(t *testing.T) {
	b := newGateBench(t)
	folder := closedToOthers(t, releasetest.WriteWithFloor(t, b.private, "v0.0.6", "v0.0.5", releasetest.Binaries("v0.0.6", "amd64")))
	if err := b.host.install(copySource{from: folder}); err != nil {
		t.Fatal(err)
	}
	state, err := os.OpenRoot(b.host.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if floor, err := release.ReadFloor(state); err != nil || floor.String() != "v0.0.5" {
		t.Fatalf("floor %v %v", floor, err)
	}
	b.copyIs(signedBinary("v0.0.6"))
	// Un binaire de développement qui n'a pas de version en place est corrigé
	// par la mise à jour, mais jamais sous le plancher.
	b.hasInPlace = false
	older := b.publish("v0.0.3", b.private)
	err = b.host.install(copySource{from: older})
	if got := copyRefusalReason(err); got != agentBelowFloor {
		t.Fatalf("under the floor: %q %v", got, err)
	}
	b.copyIs(signedBinary("v0.0.6"))
}

// terminalAnswering ouvre un terminal qui répond answer ; sans terminal, il
// refuse.
func terminalAnswering(answer string) terminalOpener {
	return func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(answer)), nil }
}

func noTerminalOpener() (io.ReadCloser, error) { return nil, errors.New("no tty") }

// R-A5-12 : « gate update » montre ce qu'il change (binaire visé, version en
// place, version signée, empreinte) et demande [o/N] ; sans terminal ni
// --yes, il n'écrit rien. Avec un terminal, --yes est ignoré.
func TestR_A5_12_GateUpdateWithoutTerminalWritesNothing(t *testing.T) {
	var out bytes.Buffer
	run := func(b *gateBench, terminal terminalOpener, euid int, args ...string) error {
		out.Reset()
		command := policyCommand{out: &out, openTerminal: terminal, euid: euid, system: &quietSystem{}}
		return runAgentGate(append([]string{gateUpdateVerb}, args...), command, b.host)
	}
	newBench := func(t *testing.T) (*gateBench, string) {
		b := newGateBench(t)
		b.placeCopy("the gate in place")
		b.inPlace, b.hasInPlace = mustVersion(t, "v0.0.1"), true
		return b, b.publish("v0.0.2", b.private)
	}
	var refused *refusal

	// Sans terminal ni --yes : ce qui change est dit, rien n'est écrit.
	b, folder := newBench(t)
	err := run(b, noTerminalOpener, 0, "--from", folder)
	if !errors.As(err, &refused) || refused.message != testCatalog(t).Get("agent.confirm_needs_tty") {
		t.Fatalf("without terminal nor --yes: %v", err)
	}
	b.copyIs("the gate in place")
	if _, statErr := os.Stat(b.host.stateDir + "/" + brand.AgentReleaseFloorFile); statErr == nil {
		t.Fatal("a floor was noted without a write")
	}
	for _, want := range []string{b.target, "v0.0.1", "v0.0.2", releasetestDigest(t, folder)} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output does not say %q:\n%s", want, out.String())
		}
	}

	// Un terminal qui répond non, Entrée, ou rien d'autre qu'un accord : rien.
	for _, answer := range []string{"n\n", "\n", "non\n", ""} {
		b, folder = newBench(t)
		if err := run(b, terminalAnswering(answer), 0, "--from", folder); !errors.As(err, &refused) {
			t.Fatalf("answer %q: %v", answer, err)
		}
		b.copyIs("the gate in place")
	}
	// Avec un terminal, --yes est ignoré : Entrée ne pose rien.
	b, folder = newBench(t)
	if err := run(b, terminalAnswering("\n"), 0, "--from", folder, "--yes"); !errors.As(err, &refused) {
		t.Fatalf("--yes with a terminal, Enter: %v", err)
	}
	if !strings.Contains(out.String(), testCatalog(t).Get("agent.confirm_yes_ignored")) {
		t.Errorf("--yes ignored but not said:\n%s", out.String())
	}
	b.copyIs("the gate in place")

	// Un « o » au clavier pose la version ; --yes sans terminal aussi.
	if err := run(b, terminalAnswering("o\n"), 0, "--from", folder); err != nil {
		t.Fatalf("o: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))
	if !strings.Contains(out.String(), testCatalog(t).Format("agent.gate_update_done", b.target, "v0.0.2")) {
		t.Errorf("done is not said:\n%s", out.String())
	}
	if len(b.audited) != 1 || !strings.Contains(b.audited[0], "gate update") || !strings.Contains(b.audited[0], "v0.0.2") {
		t.Errorf("journal: %q", b.audited)
	}
	b, folder = newBench(t)
	if err := run(b, noTerminalOpener, 0, "--from", folder, "--yes"); err != nil {
		t.Fatalf("--yes without terminal: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))

	// Un compte sans privilège est refusé avant tout : rien ne se lit, rien
	// ne se demande.
	b, folder = newBench(t)
	b.host.embedded = func() (release.Keys, error) {
		t.Error("a non-root account made the gate read keys")
		return release.Keys{}, nil
	}
	if err := run(b, terminalAnswering("o\n"), 1000, "--from", folder); !errors.As(err, &refused) {
		t.Fatalf("a non-root account: %v", err)
	}
	b.copyIs("the gate in place")

	// Une commande mal écrite se dit avec l'usage.
	for _, args := range [][]string{{}, {"upgrade"}, {gateUpdateVerb, "extra"}} {
		var buffer bytes.Buffer
		err := runAgentGate(args, policyCommand{out: &buffer, openTerminal: noTerminalOpener}, b.host)
		if !errors.As(err, &refused) || !strings.Contains(refused.message, "agent gate update") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// releasetestDigest lit l'empreinte du binaire de l'architecture de l'essai
// dans les sommes signées du dossier.
func releasetestDigest(t *testing.T, folder string) string {
	t.Helper()
	sums, err := os.ReadFile(filepath.Join(folder, brand.ReleaseSumsFile)) // #nosec G304 -- un fichier que le test vient d'écrire.
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := release.ParseSums(sums)
	if err != nil {
		t.Fatal(err)
	}
	return parsed["kagu-linux-amd64"]
}

// R-B2-10, R-B2-11 : une copie signée par la clé de secours retire la clé
// courante dans la liste de root et vaut plancher à sa version.
func TestR_B2_10_ACopySignedByTheBackupKeyRetiresTheCurrentKeyForRoot(t *testing.T) {
	backupPublic, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	newBench := func(t *testing.T) *gateBench {
		b := newGateBench(t)
		b.host.embedded = func() (release.Keys, error) { return release.Keys{Current: b.public, Backup: backupPublic}, nil }
		b.placeCopy("the gate in place")
		return b
	}

	b := newBench(t)
	b.publish("v0.0.2", backupPrivate)
	if err := b.host.install(copySource{}); err != nil {
		t.Fatalf("the backup remedy: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))

	list, err := os.OpenRoot(b.host.retiredDir)
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	retired, err := release.RetiredKeys(list)
	if err != nil || len(retired) != 1 || !retired[0].Equal(b.public) {
		t.Fatalf("the root list is %v, %v: want the current key", retired, err)
	}
	state, err := os.OpenRoot(b.host.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if floor, err := release.ReadFloor(state); err != nil || floor.String() != "v0.0.2" {
		t.Fatalf("floor %v %v: want v0.0.2", floor, err)
	}

	// La clé courante ne signe plus rien : la copie ne change pas.
	b.publish("v0.0.3", b.private)
	err = b.host.install(copySource{to: "v0.0.3"})
	if got := copyRefusalReason(err); got != agentSignatureInvalid {
		t.Fatalf("the retired current key signed: %q %v", got, err)
	}
	b.copyIs(signedBinary("v0.0.2"))

	// La clé de secours, elle, passe.
	b.publish("v0.0.3", backupPrivate)
	if err := b.host.install(copySource{to: "v0.0.3"}); err != nil {
		t.Fatalf("the backup key is refused: %v", err)
	}
	b.copyIs(signedBinary("v0.0.3"))

	// « gate update » dit la clé retirée avant la question.
	other := newBench(t)
	folder := other.publish("v0.0.2", backupPrivate)
	var out bytes.Buffer
	command := policyCommand{out: &out, openTerminal: terminalAnswering("n\n"), euid: 0, system: &quietSystem{}}
	_ = runAgentGate([]string{gateUpdateVerb, "--from", folder}, command, other.host)
	want := testCatalog(t).Format("agent.gate_update_retires", other.public)
	if !strings.Contains(out.String(), want) {
		t.Fatalf("the retired key is not said: %q", out.String())
	}
}
