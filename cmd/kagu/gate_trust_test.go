package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// retiredKeyBench est « trust add retired-release-key » dans un dossier de
// test : le dossier de root, son propriétaire, ce qui s'imprime et se journalise.
type retiredKeyBench struct {
	t   *testing.T
	dir string
	out bytes.Buffer
	key release.PublicKey
}

func newRetiredKeyBench(t *testing.T) *retiredKeyBench {
	t.Helper()
	key, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	// 0700 explicite : t.TempDir suit le umask (002 en CI), et la liste de
	// root refuse, à raison, un dossier ouvert au groupe.
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	return &retiredKeyBench{t: t, dir: filepath.Join(parent, "kagu-agent"), key: key}
}

func (b *retiredKeyBench) run(terminal terminalOpener, euid int, yes bool, verb, value string) error {
	b.out.Reset()
	command := policyCommand{out: &b.out, openTerminal: terminal, euid: euid, retiredKeysDir: b.dir, retiredKeysOwner: uint32(os.Getuid())} // #nosec G115 -- un uid.
	return runTrustRetiredKey(agent.TrustRequest{Verb: verb, Kind: trustRetiredReleaseKey, Value: value}, yes, command, testCatalog(b.t))
}

func (b *retiredKeyBench) retired() []release.PublicKey {
	b.t.Helper()
	dir, err := os.OpenRoot(b.dir)
	if err != nil {
		return nil
	}
	defer dir.Close()
	keys, err := release.RetiredKeys(dir)
	if err != nil {
		b.t.Fatal(err)
	}
	return keys
}

// R-DROIT-10, Q-T14-01-1 : le geste trust retire une clé de version pour root,
// dans la liste de root (jamais l'état de l'agent). Il dit ce qu'il change,
// demande [o/N] (R-A3-15, R-DROIT-8), et n'écrit rien sans accord ; une clé
// retirée ne revient pas (ni remove ni set) ; un compte sans privilège ou un
// dossier qui n'est pas à root n'écrit rien.
func TestR_DROIT_10_TrustRetiresAReleaseKeyForRootAndItNeverComesBack(t *testing.T) {
	var refused *refusal
	b := newRetiredKeyBench(t)

	// Entrée, un non, ou aucun terminal sans --yes : rien n'est écrit, ce qui change est dit.
	for _, terminal := range []terminalOpener{fakeTerminal("\n"), fakeTerminal("n\n"), noTerminal} {
		if err := b.run(terminal, 0, false, agent.TrustAdd, b.key.String()); !errors.As(err, &refused) {
			t.Fatalf("not confirmed: %v", err)
		}
		if len(b.retired()) != 0 {
			t.Fatal("a key was retired without an accord")
		}
		if !strings.Contains(b.out.String(), b.key.String()) {
			t.Errorf("the change is not said:\n%s", b.out.String())
		}
	}
	// Avec un terminal, --yes est ignoré.
	if err := b.run(fakeTerminal("\n"), 0, true, agent.TrustAdd, b.key.String()); !errors.As(err, &refused) || len(b.retired()) != 0 {
		t.Fatalf("--yes with a terminal: %v", err)
	}

	// Un « o » au clavier retire la clé ; une seconde fois, rien de plus.
	if err := b.run(fakeTerminal("o\n"), 0, false, agent.TrustAdd, b.key.String()); err != nil {
		t.Fatal(err)
	}
	if got := b.retired(); len(got) != 1 || !got[0].Equal(b.key) {
		t.Fatalf("retired %v", got)
	}
	info, err := os.Stat(filepath.Join(b.dir, brand.RetiredKeysFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("list file: %v %v", info, err)
	}
	if err := b.run(fakeTerminal("o\n"), 0, false, agent.TrustAdd, b.key.String()); err != nil || !strings.Contains(b.out.String(), testCatalog(t).Get("agent.trust_retired_same")) {
		t.Fatalf("same key: %v\n%s", err, b.out.String())
	}
	if len(b.retired()) != 1 {
		t.Fatalf("retired twice: %v", b.retired())
	}

	// Sans terminal, --yes : une seconde clé est retirée.
	other, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.run(noTerminal, 0, true, agent.TrustAdd, other.String()); err != nil || len(b.retired()) != 2 {
		t.Fatalf("--yes without terminal: %v %v", err, b.retired())
	}

	// Une clé retirée ne revient pas ; une clé mal écrite ne s'écrit pas.
	for _, verb := range []string{agent.TrustRemove, agent.TrustSet} {
		if err := b.run(fakeTerminal("o\n"), 0, false, verb, b.key.String()); !errors.As(err, &refused) {
			t.Errorf("%s: %v", verb, err)
		}
	}
	for _, value := range []string{"", "not a key", b.key.String() + "x", strings.ToLower(b.key.String())} {
		if err := b.run(fakeTerminal("o\n"), 0, false, agent.TrustAdd, value); !errors.As(err, &refused) {
			t.Errorf("value %q: %v", value, err)
		}
	}
	if len(b.retired()) != 2 {
		t.Fatalf("retired %v", b.retired())
	}

	// Un compte sans privilège : ni question ni écriture.
	fresh := newRetiredKeyBench(t)
	if err := fresh.run(fakeTerminal("o\n"), 1000, false, agent.TrustAdd, fresh.key.String()); !errors.As(err, &refused) || len(fresh.retired()) != 0 {
		t.Fatalf("a non-root account: %v", err)
	}
	// Un dossier qui n'est pas à root : rien n'est écrit dedans.
	command := policyCommand{out: &fresh.out, openTerminal: fakeTerminal("o\n"), retiredKeysDir: fresh.dir, retiredKeysOwner: uint32(os.Getuid()) + 1} // #nosec G115 -- un uid.
	err = runTrustRetiredKey(agent.TrustRequest{Verb: agent.TrustAdd, Kind: trustRetiredReleaseKey, Value: fresh.key.String()}, false, command, testCatalog(t))
	if !errors.As(err, &refused) || len(fresh.retired()) != 0 {
		t.Fatalf("a folder that is not root's: %v", err)
	}
}

// « trust list » dit les clés que root ne croit plus.
func TestR_DROIT_10_TrustListSaysTheKeysRootNoLongerTrusts(t *testing.T) {
	b := newRetiredKeyBench(t)
	text := testCatalog(t)
	var out bytes.Buffer
	if err := printRetiredReleaseKeys(&out, text, b.dir); err != nil || !strings.Contains(out.String(), trustRetiredReleaseKey+"\t"+text.Get("agent.trust_list_none")) {
		t.Fatalf("no list: %v %q", err, out.String())
	}
	if err := b.run(fakeTerminal("o\n"), 0, false, agent.TrustAdd, b.key.String()); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := printRetiredReleaseKeys(&out, text, b.dir); err != nil || out.String() != trustRetiredReleaseKey+"\t"+b.key.String()+"\n" {
		t.Fatalf("one key: %v %q", err, out.String())
	}
	if err := os.WriteFile(filepath.Join(b.dir, brand.RetiredKeysFile), []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := printRetiredReleaseKeys(&out, text, b.dir); err != nil || !strings.Contains(out.String(), text.Get("agent.trust_list_unreadable")) {
		t.Fatalf("an unreadable list: %v %q", err, out.String())
	}
}
