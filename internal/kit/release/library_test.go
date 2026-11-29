package release

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// importFixture est un dossier de version tel que la page des versions le
// donne : deux binaires, leurs sommes et la signature, faits avec une clé de
// test tirée ici.
type importFixture struct {
	dir        string
	version    Version
	publicKey  PublicKey
	privateKey PrivateKey
	binaries   map[string][]byte
}

func newImportFixture(t *testing.T, version Version) importFixture {
	t.Helper()
	publicKey, privateKey, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fixture := importFixture{
		dir: t.TempDir(), version: version, publicKey: publicKey, privateKey: privateKey,
		binaries: map[string][]byte{
			BinaryName("amd64"): []byte("an amd64 binary"),
			BinaryName("arm64"): []byte("an arm64 binary"),
		},
	}
	fixture.writeSigned(t)
	return fixture
}

// writeSigned écrit les binaires, leurs sommes et la signature.
func (fixture importFixture) writeSigned(t *testing.T) {
	t.Helper()
	var sums string
	for _, name := range []string{BinaryName("amd64"), BinaryName("arm64")} {
		content := fixture.binaries[name]
		digest := sha256.Sum256(content)
		sums += hex.EncodeToString(digest[:]) + "  " + name + "\n"
		writeFile(t, filepath.Join(fixture.dir, name), content)
	}
	writeFile(t, filepath.Join(fixture.dir, brand.ReleaseSumsFile), []byte(sums))
	signature, err := Sign([]byte(sums), fixture.privateKey, "timestamp:1\tfile:"+brand.ReleaseSumsFile+"\tversion:"+fixture.version.String())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fixture.dir, brand.ReleaseSignatureFile), signature)
}

func writeFile(t *testing.T, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImport_CopiesAVerifiedRelease(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	state := testkit.EmptyRoot(t)
	library := NewLibrary(state, Keys{Current: fixture.publicKey})
	signed, _, err := library.Import(fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	if signed.Version != (Version{0, 0, 2}) {
		t.Fatalf("version %v", signed.Version)
	}
	artifact, err := library.Artifact(Version{0, 0, 2}, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Name != "kagu-linux-arm64" || artifact.Path != "releases/v0.0.2/kagu-linux-arm64" ||
		artifact.SumsPath != "releases/v0.0.2/SHA256SUMS" || artifact.SignaturePath != "releases/v0.0.2/SHA256SUMS.minisig" ||
		artifact.Size != int64(len("an arm64 binary")) || artifact.Version != (Version{0, 0, 2}) {
		t.Fatalf("artifact %+v", artifact)
	}
	info, err := state.Stat(artifact.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("binary mode %v", info.Mode().Perm())
	}
}

func TestImport_RefusesABadSignatureAndLeavesNothing(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	otherKey, _, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(t *testing.T) *Library{
		"another key": func(t *testing.T) *Library { return NewLibrary(testkit.EmptyRoot(t), Keys{Current: otherKey}) },
		"a binary changed after the signature": func(t *testing.T) *Library {
			writeFile(t, filepath.Join(fixture.dir, BinaryName("amd64")), []byte("not the signed one"))
			return NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
		},
		"a listed binary missing": func(t *testing.T) *Library {
			if err := os.Remove(filepath.Join(fixture.dir, BinaryName("arm64"))); err != nil {
				t.Fatal(err)
			}
			return NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
		},
	}
	for name, build := range cases {
		library := build(t)
		if _, _, err := library.Import(fixture.dir); err == nil {
			t.Errorf("%s: imported", name)
		}
		if _, err := library.root.Stat("releases"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: something was left in the state (%v)", name, err)
		}
	}
}

func TestImport_TwiceIsHarmless_ButADifferentFileIsRefused(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	before, err := library.root.Stat("releases/v0.0.2/kagu-linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatalf("second import: %v", err)
	}
	after, err := library.root.Stat("releases/v0.0.2/kagu-linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the second import rewrote a file that did not change")
	}

	// La même version, signée avec d'autres sommes (par la même clé).
	other := fixture
	other.dir = t.TempDir()
	other.binaries = map[string][]byte{BinaryName("amd64"): []byte("another amd64"), BinaryName("arm64"): []byte("another arm64")}
	other.writeSigned(t)
	if _, _, err := library.Import(other.dir); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("other sums under the same version: %v", err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); err != nil {
		t.Fatalf("the first import must stay usable: %v", err)
	}
}

func TestImport_ACutImportIsCompletedByTheNext(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	// Une coupure avant les sommes : un binaire manque, SHA256SUMS aussi.
	for _, name := range []string{BinaryName("arm64"), brand.ReleaseSumsFile} {
		if err := library.root.Remove("releases/v0.0.2/" + name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("a cut import is not a version: %v", err)
	}
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "arm64"); err != nil {
		t.Fatal(err)
	}
}

// Le disque se remplit au second binaire : l'import se dit ErrNoSpace et ne
// laisse pas le dossier de la version qu'il a créé (E05-09).
func TestImport_ADiskFullImportSaysSoAndLeavesNoFolder(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	written := 0
	library.writeFile = func(root *os.Root, name string, data []byte, perm os.FileMode) error {
		if written == 1 {
			return &os.PathError{Op: "write", Path: name, Err: syscall.ENOSPC}
		}
		written++
		return fsx.WriteAtomic(root, name, data, perm)
	}
	_, _, err := library.Import(fixture.dir)
	if !errors.Is(err, ErrNoSpace) {
		t.Fatalf("import on a full disk: %v", err)
	}
	if _, err := library.root.Lstat("releases/v0.0.2"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("version folder left: %v", err)
	}
}

// Un import coupé d'avant reste à compléter : l'échec suivant ne l'efface
// pas, ce n'est pas lui qui l'a créé.
func TestImport_AFailedImportKeepsAFolderItDidNotCreate(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if err := library.root.MkdirAll("releases/v0.0.2", 0o750); err != nil {
		t.Fatal(err)
	}
	library.writeFile = func(_ *os.Root, name string, _ []byte, _ os.FileMode) error {
		return &os.PathError{Op: "write", Path: name, Err: syscall.ENOSPC}
	}
	if _, _, err := library.Import(fixture.dir); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("import on a full disk: %v", err)
	}
	if _, err := library.root.Lstat("releases/v0.0.2"); err != nil {
		t.Fatalf("folder of an earlier import removed: %v", err)
	}
}

func TestArtifact_ReverifiesAfterImport(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if err := library.root.WriteFile("releases/v0.0.2/kagu-linux-amd64", []byte("an amd64 binarY"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("a changed byte: %v", err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "arm64"); err != nil {
		t.Fatalf("the other binary is untouched: %v", err)
	}

	// Les sommes changées après l'import ne passent plus la signature.
	if err := library.root.WriteFile("releases/v0.0.2/SHA256SUMS", []byte(sumsLine("x")), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "arm64"); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("changed sums: %v", err)
	}
}

func TestArtifact_NotImportedOrNotPublishedForThisArch(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("nothing imported: %v", err)
	}
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"riscv64", "", "../amd64"} {
		if _, err := library.Artifact(Version{0, 0, 2}, arch); !errors.Is(err, ErrNoRelease) {
			t.Errorf("arch %q: %v", arch, err)
		}
	}
	if _, err := library.Artifact(Version{0, 0, 3}, "amd64"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("another version: %v", err)
	}
}

func TestArtifact_RefusesAFolderThatHoldsAnotherVersion(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 3})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	// Le dossier v0.0.2 reçoit les fichiers signés de v0.0.3 : le dossier
	// nomme la version, la signature la dit.
	if err := library.root.Rename("releases/v0.0.3", "releases/v0.0.2"); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("renamed folder: %v", err)
	}
}

func sumsLine(name string) string {
	digest := sha256.Sum256([]byte(name))
	return hex.EncodeToString(digest[:]) + "  " + name + "\n"
}

// Un chemin relatif se lirait depuis le dossier courant de serve ; un dossier
// que le compte qui importe ne voit pas, un binaire ou une signature qui y
// manque, se dit comme tel, avec sa clé.
func TestImport_RefusesAFolderItCannotRead(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(filepath.Base(fixture.dir)); !errors.Is(err, ErrFolderNotAbsolute) {
		t.Fatalf("a relative folder: %v", err)
	}
	if _, _, err := library.Import(filepath.Join(fixture.dir, "absent")); !errors.Is(err, ErrFolderUnreadable) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing folder: %v", err)
	}
	if err := os.Remove(filepath.Join(fixture.dir, BinaryName("arm64"))); err != nil {
		t.Fatal(err)
	}
	if _, _, err := library.Import(fixture.dir); !errors.Is(err, ErrFolderUnreadable) {
		t.Fatalf("a listed binary missing: %v", err)
	}
	if err := os.Remove(filepath.Join(fixture.dir, brand.ReleaseSignatureFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := library.Import(fixture.dir); !errors.Is(err, ErrSignatureMissing) || errors.Is(err, ErrFolderUnreadable) {
		t.Fatalf("a missing signature: %v", err)
	}
	if _, err := library.root.Stat("releases"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("something was left in the state (%v)", err)
	}
}

func TestVersions_ListsTheImportedVersionsOldestFirst(t *testing.T) {
	newer := newImportFixture(t, Version{1, 1, 0})
	keys := Keys{Current: newer.publicKey}
	older := newImportFixture(t, Version{1, 0, 0})
	older.publicKey, older.privateKey = newer.publicKey, newer.privateKey
	older.writeSigned(t)
	library := NewLibrary(testkit.EmptyRoot(t), keys)
	if versions, err := library.Versions(); err != nil || len(versions) != 0 {
		t.Fatalf("nothing imported: %v %v", versions, err)
	}
	for _, dir := range []string{newer.dir, older.dir} {
		if _, _, err := library.Import(dir); err != nil {
			t.Fatal(err)
		}
	}
	// Un dossier coupé avant ses sommes, un nom qui n'est pas une version :
	// ni l'un ni l'autre n'est importé.
	for _, name := range []string{"releases/v2.0.0", "releases/latest"} {
		if err := library.root.MkdirAll(name, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := library.Versions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(versions, []Version{{1, 0, 0}, {1, 1, 0}}) {
		t.Fatalf("versions %v", versions)
	}
}

func TestVersions_LeavesOutAVersionWhoseSumsNoLongerVerify(t *testing.T) {
	fixture := newImportFixture(t, Version{1, 1, 0})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if err := library.root.WriteFile("releases/v1.1.0/SHA256SUMS", []byte(sumsLine("x")), 0o640); err != nil {
		t.Fatal(err)
	}
	if versions, err := library.Versions(); err != nil || len(versions) != 0 {
		t.Fatalf("changed sums: %v %v", versions, err)
	}
}

// Read rend les octets vérifiés d'une version importée ; un binaire changé
// depuis l'import, ou une version absente, ne rend rien.
func TestRead_ReturnsTheVerifiedBytesOfAnImportedRelease(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	state := testkit.EmptyRoot(t)
	library := NewLibrary(state, Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	verified, err := library.Read(Version{0, 0, 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(verified.Binaries[BinaryName("arm64")]) != "an arm64 binary" || verified.Version != (Version{0, 0, 2}) {
		t.Fatalf("read %v %q", verified.Version, verified.Binaries)
	}
	if _, err := library.Read(Version{0, 0, 3}); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("absent version: %v", err)
	}
	if err := state.WriteFile(filepath.Join(brand.ReleasesDir, "v0.0.2", BinaryName("amd64")), []byte("changed"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Read(Version{0, 0, 2}); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("changed binary: %v", err)
	}
}

// La route des versions ne sert que les sommes, leur signature et les
// binaires listés, chacun revérifié : un binaire changé depuis l'import
// n'est jamais ouvert.
func TestOpenServed_OnlyTheVerifiedFilesOfAVersion(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{brand.ReleaseSumsFile, brand.ReleaseSignatureFile, BinaryName("arm64")} {
		file, err := library.OpenServed(Version{0, 0, 2}, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = file.Close()
	}
	for _, name := range []string{"", "..", "../../server.key", "identity.json", BinaryName("riscv64"), BinaryName("../arm64")} {
		if file, err := library.OpenServed(Version{0, 0, 2}, name); !errors.Is(err, ErrNoRelease) {
			if file != nil {
				_ = file.Close()
			}
			t.Errorf("%q is served: %v", name, err)
		}
	}
	if err := library.root.WriteFile("releases/v0.0.2/kagu-linux-amd64", []byte("an amd64 binarY"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := library.OpenServed(Version{0, 0, 2}, BinaryName("amd64")); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("a changed binary: %v", err)
	}
}

// R-B2-10 : une version signée par la clé de secours, importée, retire la
// courante pour la bibliothèque, sans redémarrer serve. Une version déjà
// importée de l'ancienne courante cesse d'être signée (la fiche ne la
// propose plus) ; une nouvelle n'est plus importée.
func TestR_B2_10_TheServerRefusesAReleaseOfARetiredKey(t *testing.T) {
	former := newImportFixture(t, Version{0, 0, 2})
	remedy := newImportFixture(t, Version{0, 0, 3})
	keys := Keys{Current: former.publicKey, Backup: remedy.publicKey}
	state := testkit.EmptyRoot(t)
	library := NewLibrary(state, keys)
	if _, retiredKey, err := library.Import(former.dir); err != nil || retiredKey {
		t.Fatalf("signed by the current key: retired %v, %v", retiredKey, err)
	}
	if _, err := state.Stat(brand.RetiredKeysFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a release of the current key retired something: %v", err)
	}
	if _, retiredKey, err := library.Import(remedy.dir); err != nil || !retiredKey {
		t.Fatalf("signed by the backup key: retired %v, %v", retiredKey, err)
	}
	note, err := state.ReadFile(brand.RetiredKeysFile)
	if err != nil || string(note) != former.publicKey.String()+"\n" {
		t.Fatalf("note %q %v", note, err)
	}

	if versions, err := library.Versions(); err != nil || !slices.Equal(versions, []Version{{0, 0, 3}}) {
		t.Fatalf("versions %v %v", versions, err)
	}
	if _, err := library.Signed(Version{0, 0, 2}); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("signed: %v", err)
	}
	if _, err := library.Read(Version{0, 0, 2}); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("read: %v", err)
	}
	if _, err := library.Artifact(Version{0, 0, 2}, "amd64"); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("artifact: %v", err)
	}
	next := newImportFixture(t, Version{0, 0, 4})
	next.publicKey, next.privateKey = former.publicKey, former.privateKey
	next.writeSigned(t)
	if _, _, err := library.Import(next.dir); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("import of the retired key: %v", err)
	}
	// Un serve qui démarre ensuite, avec les mêmes clés embarquées, ne la
	// croit pas davantage.
	if _, err := NewLibrary(state, keys).Signed(Version{0, 0, 2}); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("after a restart: %v", err)
	}
}

// Une note illisible : rien n'est cru, rien n'est importé.
func TestLibrary_AnUnreadableNoteTrustsNothing(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	state := testkit.EmptyRoot(t)
	library := NewLibrary(state, Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteFile(brand.RetiredKeysFile, []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if versions, err := library.Versions(); err != nil || len(versions) != 0 {
		t.Fatalf("versions %v %v", versions, err)
	}
	if _, err := library.Read(Version{0, 0, 2}); !errors.Is(err, ErrRetiredKeysUnreadable) {
		t.Fatalf("read: %v", err)
	}
	other := newImportFixture(t, Version{0, 0, 3})
	other.publicKey, other.privateKey = fixture.publicKey, fixture.privateKey
	other.writeSigned(t)
	if _, _, err := library.Import(other.dir); !errors.Is(err, ErrRetiredKeysUnreadable) {
		t.Fatalf("import: %v", err)
	}
	if _, err := state.Stat("releases/v0.0.3"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stored with an unreadable note: %v", err)
	}
}

// Une version de secours dont la note ne s'écrit pas n'est pas rangée : la
// bibliothèque la tendrait sans avoir retiré la courante.
func TestImport_RefusesABackupReleaseWhoseNoteCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through the mode")
	}
	current, _, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	remedy := newImportFixture(t, Version{0, 0, 3})
	stateDir := t.TempDir()
	state, err := os.OpenRoot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })
	library := NewLibrary(state, Keys{Current: current, Backup: remedy.publicKey})
	if _, _, err := library.Import(remedy.dir); err == nil || !strings.Contains(err.Error(), "retire release key") {
		t.Fatalf("import: %v", err)
	}
	if _, err := state.Stat(brand.ReleasesDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stored without the note: %v", err)
	}
}
