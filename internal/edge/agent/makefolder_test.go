package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/fsx"
)

// folderBench est un dossier du test et le système de la machine, jugé comme
// en production, sauf que le compte du test y tient la place de root : les
// dossiers à root (« / », /home) restent jugés par rootOnlyDir. hook voit
// chaque dossier jugé, après son ouverture.
type folderBench struct {
	base   string
	owner  fsx.Owner
	system HostSystem
	hook   func(path string)
}

func newFolderBench(t *testing.T) *folderBench {
	t.Helper()
	base := t.TempDir()
	closeToOthers(t, base)
	b := &folderBench{base: base, owner: fsx.Owner{UID: os.Getuid(), GID: os.Getgid()}}
	b.system = HostSystem{judgeDir: func(path string, stat *syscall.Stat_t) error {
		if b.hook != nil {
			b.hook(path)
		}
		if stat.Uid == 0 {
			return rootOnlyDir(path, stat)
		}
		return judgeOwnedDir(path, stat, uint32(b.owner.UID)) // #nosec G115 -- un uid.
	}}
	return b
}

// closeToOthers fixe le mode des dossiers que la garde jugera : t.TempDir()
// et ce que le banc crée héritent du umask (002 sur la VM, en CI), et la
// garde refuse, à raison, un dossier ouvert au groupe. Le dossier passe en
// 0700 ; ses ancêtres au compte du test perdent seulement l'écriture du
// groupe et des autres (jamais rien d'ouvert).
func closeToOthers(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for parent := filepath.Dir(dir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		info, err := os.Stat(parent)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Getuid() || info.Mode().Perm()&0o022 == 0 {
			continue
		}
		if err := os.Chmod(parent, info.Mode().Perm()&^0o022); err != nil {
			t.Fatal(err)
		}
	}
}

// mkdirClosed crée un dossier et lui fixe son mode, quel que soit le umask.
func mkdirClosed(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Mkdir(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func (b *folderBench) path(names ...string) string {
	return filepath.Join(append([]string{b.base}, names...)...)
}

// target est un dossier hors de la route, avec un dossier « x » en 0700 : un
// Fchown ou un Fchmod qui le toucherait le passerait en 0755.
func (b *folderBench) target(t *testing.T) string {
	t.Helper()
	target := b.path("target")
	mkdirClosed(t, target, 0o700)
	mkdirClosed(t, filepath.Join(target, "x"), 0o700)
	return target
}

func untouched(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("%s was given away: %s", path, info.Mode())
	}
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s was created: %v", path, err)
	}
}

// Le chemin normal : les parents qui manquent se créent, le dossier prend
// son mode.
func TestMakeFolder_CreatesUnderJudgedParents(t *testing.T) {
	b := newFolderBench(t)
	if err := b.system.MakeFolder(b.path("a", "b", "c"), 0o700, b.owner); err != nil {
		t.Fatal(err)
	}
	untouched(t, b.path("a", "b", "c"))
}

// Un parent qui est un lien n'est pas suivi : rien n'est créé ni donné au
// bout du lien.
func TestMakeFolder_RefusesALinkedParent(t *testing.T) {
	b := newFolderBench(t)
	target := b.target(t)
	if err := os.Symlink(target, b.path("link")); err != nil {
		t.Fatal(err)
	}
	err := b.system.MakeFolder(b.path("link", "x"), 0o755, b.owner)
	if err == nil || !strings.Contains(err.Error(), b.path("link")) {
		t.Fatalf("a linked parent: %v", err)
	}
	untouched(t, filepath.Join(target, "x"))
}

// Un parent qui n'est pas à root (ici, pas au compte qui en tient lieu) est
// refusé, et rien n'est créé dessous.
func TestMakeFolder_RefusesAParentNotOwnedByRoot(t *testing.T) {
	b := newFolderBench(t)
	b.owner.UID++
	err := b.system.MakeFolder(b.path("x"), 0o755, b.owner)
	if err == nil || !strings.Contains(err.Error(), "does not belong to root") {
		t.Fatalf("a parent of another account: %v", err)
	}
	absent(t, b.path("x"))
}

// Un parent à root mais ouvert en écriture au groupe ou à tous (/tmp, un
// 0775) est un nom que le compte de l'agent contrôle : refusé.
func TestMakeFolder_RefusesAParentWritableByOthers(t *testing.T) {
	for _, mode := range []fs.FileMode{0o777 | fs.ModeSticky, 0o775, 0o757} {
		b := newFolderBench(t)
		open := b.path("open")
		mkdirClosed(t, open, 0o700)
		if err := os.Chmod(open, mode); err != nil {
			t.Fatal(err)
		}
		err := b.system.MakeFolder(filepath.Join(open, "x"), 0o755, b.owner)
		if err == nil || !strings.Contains(err.Error(), "writable by its group or others") {
			t.Fatalf("mode %s: %v", mode, err)
		}
		absent(t, filepath.Join(open, "x"))
	}
}

// Un parent remplacé par un lien entre deux composants : avant son
// ouverture, il est refusé ; après, le descripteur tient le vrai dossier et
// le lien ne mène nulle part. Jamais rien n'est donné au bout du lien
// (files.write=/tmp/a/cron.d, /tmp/a -> /etc).
func TestMakeFolder_RefusesAParentSwappedForALink(t *testing.T) {
	for _, swapAt := range []string{"before", "after"} {
		b := newFolderBench(t)
		target := b.target(t)
		mkdirClosed(t, b.path("a"), 0o700)
		swapped := false
		b.hook = func(path string) {
			if swapped || (swapAt == "before" && path != b.base) || (swapAt == "after" && path != b.path("a")) {
				return
			}
			swapped = true
			if err := os.Rename(b.path("a"), b.path("a-old")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, b.path("a")); err != nil {
				t.Fatal(err)
			}
		}
		err := b.system.MakeFolder(b.path("a", "x"), 0o755, b.owner)
		switch swapAt {
		case "before":
			if err == nil || !strings.Contains(err.Error(), "is a link or not a directory") {
				t.Fatalf("swapped before its opening: %v", err)
			}
		case "after":
			if err != nil {
				t.Fatalf("swapped after its opening: %v", err)
			}
			if _, err := os.Stat(b.path("a-old", "x")); err != nil {
				t.Fatalf("not made in the folder that was opened: %v", err)
			}
		}
		if !swapped {
			t.Fatal("the swap did not happen")
		}
		untouched(t, filepath.Join(target, "x"))
	}
}

// En production, la garde est root seul : un dossier du test (à son compte)
// est refusé, sans que rien soit créé.
func TestHostSystem_TheDefaultGuardIsRootOnly(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("the test account is root")
	}
	base := t.TempDir()
	closeToOthers(t, base)
	err := HostSystem{}.MakeFolder(filepath.Join(base, "x"), 0o755, fsx.Owner{UID: os.Getuid(), GID: os.Getgid()})
	if err == nil || !strings.Contains(err.Error(), "does not belong to root") {
		t.Fatalf("default guard: %v", err)
	}
	absent(t, filepath.Join(base, "x"))
}

// uidOf rend le propriétaire d'un dossier, par ownerOf.
func uidOf(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, err := ownerOf(info, path)
	if err != nil {
		t.Fatal(err)
	}
	return uid
}

// R-A3-8, FIX-REVUE-RACINE : un dossier qui existe déjà à un autre
// propriétaire que le compte à qui le donner est refusé, mode et propriétaire
// inchangés ; celui qui est déjà au compte se reprend et prend son mode.
func TestR_A3_8_MakeFolderRefusesAnExistingFolderOfAnotherOwner(t *testing.T) {
	b := newFolderBench(t)
	existing := b.target(t)
	other := fsx.Owner{UID: b.owner.UID + 1, GID: b.owner.GID}
	err := b.system.MakeFolder(existing, 0o755, other)
	if !errors.Is(err, ErrFolderOwnedByOther) || !strings.Contains(err.Error(), existing) {
		t.Fatalf("a folder of another owner: %v", err)
	}
	untouched(t, existing)
	if uid := uidOf(t, existing); uid != uint32(b.owner.UID) { // #nosec G115 -- un uid.
		t.Fatalf("given to uid %d", uid)
	}
	if err := b.system.MakeFolder(existing, 0o755, b.owner); err != nil {
		t.Fatalf("a folder already of the account: %v", err)
	}
	if info, _ := os.Lstat(existing); info.Mode().Perm() != 0o755 {
		t.Fatalf("mode %s", info.Mode())
	}
}

// R-A3-8, FIX-REVUE-RACINE : /etc, à root, n'est jamais donné au compte de
// l'agent, même sous un parent jugé sûr.
func TestR_A3_8_MakeFolderNeverGivesAwayARootFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("the test account is root: a regression would give /etc away")
	}
	b := newFolderBench(t)
	before, err := os.Lstat("/etc")
	if err != nil {
		t.Fatal(err)
	}
	err = b.system.MakeFolder("/etc", 0o755, b.owner)
	if !errors.Is(err, ErrFolderOwnedByOther) {
		t.Fatalf("/etc: %v", err)
	}
	after, err := os.Lstat("/etc")
	if err != nil || after.Mode() != before.Mode() || uidOf(t, "/etc") != 0 {
		t.Fatalf("/etc changed: %s %v", after.Mode(), err)
	}
}
