package release

import (
	"bytes"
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

// Les tests de T08-02 (PREP-T08-02.md §5), côté bibliothèque des versions :
// `catalog.tar.gz` est listé dans SHA256SUMS, donc signé ; Import le vérifie
// avant toute écriture et le range avec les binaires. La bibliothèque ne lit
// pas l'archive : elle en garde les octets vérifiés (lire l'archive est
// domain/catalog).

var catalogBytes = []byte("not a real tar.gz: the library only checks bytes")

// catalogRelease écrit un dossier de version : deux binaires et le catalogue,
// tous trois listés dans les sommes signées.
func catalogRelease(t *testing.T, version string) (dir string, public PublicKey, private PrivateKey) {
	t.Helper()
	public, private, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	files := binariesOf(version)
	files[catalogFileName] = slices.Clone(catalogBytes)
	return writeRelease(t, private, version, files), public, private
}

// binariesOf : releasetest.Binaries, que ce paquet ne peut pas importer
// (releasetest importe release).
func binariesOf(version string) map[string][]byte {
	return map[string][]byte{
		BinaryName("amd64"): []byte("the amd64 binary of " + version),
		BinaryName("arm64"): []byte("the arm64 binary of " + version),
	}
}

// writeRelease écrit les fichiers, leurs sommes et la signature : releasetest.Write.
func writeRelease(t *testing.T, private PrivateKey, version string, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	var sums string
	for _, name := range names {
		digest := sha256.Sum256(files[name])
		sums += hex.EncodeToString(digest[:]) + "  " + name + "\n"
		writeFile(t, filepath.Join(dir, name), files[name])
	}
	signature, err := Sign([]byte(sums), private, "timestamp:1\tfile:"+brand.ReleaseSumsFile+"\tversion:"+version)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, brand.ReleaseSumsFile), []byte(sums))
	writeFile(t, filepath.Join(dir, brand.ReleaseSignatureFile), signature)
	return dir
}

func stateHolds(t *testing.T, library *Library, name string) bool {
	t.Helper()
	_, err := library.root.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// R-D6-4 : une version dont le catalogue est signé s'importe avec lui.
func TestR_D6_4_AVerifiedCatalogIsImportedWithTheBinaries(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	signed, _, err := library.Import(dir)
	if err != nil {
		t.Fatalf("a release with a signed catalog is refused: %v", err)
	}
	got, err := library.root.ReadFile("releases/v0.0.2/" + catalogFileName)
	if err != nil || !bytes.Equal(got, catalogBytes) {
		t.Fatalf("catalog in the library: %q %v", got, err)
	}
	if _, listed := signed.Sums[catalogFileName]; !listed {
		t.Fatal("the signed sums do not list the catalog")
	}
	if want := []string{BinaryName("amd64"), BinaryName("arm64")}; !slices.Equal(signed.BinaryNames(), want) {
		t.Fatalf("BinaryNames = %v: the catalog is not a binary (want %v)", signed.BinaryNames(), want)
	}
	read, err := library.Read(Version{Patch: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Catalog; !bytes.Equal(got, catalogBytes) {
		t.Fatalf("Verified.Catalog = %q", got)
	}
	if got, err := library.Catalog(Version{Patch: 2}); err != nil || !bytes.Equal(got, catalogBytes) {
		t.Fatalf("Library.Catalog = %q %v", got, err)
	}
}

// R-D6-4, le test qui ferme : un octet de différence entre le catalogue et sa
// somme, et rien n'est importé : ni binaire, ni catalogue, ni dossier.
func TestR_D6_4_ACatalogOneByteOffImportsNothing(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	altered := slices.Clone(catalogBytes)
	altered[len(altered)-1] ^= 0x01
	if err := os.WriteFile(filepath.Join(dir, catalogFileName), altered, 0o600); err != nil {
		t.Fatal(err)
	}
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	_, _, err := library.Import(dir)
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("import of an altered catalog: %v", err)
	}
	if !strings.Contains(err.Error(), catalogFileName) {
		t.Fatalf("the refusal does not name the catalog: %v", err)
	}
	for _, name := range []string{"releases/v0.0.2", "releases/v0.0.2/" + BinaryName("amd64"), "releases/v0.0.2/" + catalogFileName} {
		if stateHolds(t, library, name) {
			t.Errorf("%s written by a refused import", name)
		}
	}
	if versions, err := library.Versions(); err != nil || len(versions) != 0 {
		t.Fatalf("versions after a refused import: %v %v", versions, err)
	}
}

// Un octet de trop ou de moins se refuse comme un octet changé.
func TestR_D6_4_ATruncatedOrExtendedCatalogImportsNothing(t *testing.T) {
	for name, content := range map[string][]byte{
		"truncated": catalogBytes[:len(catalogBytes)-1],
		"extended":  append(slices.Clone(catalogBytes), 0),
		"empty":     {},
	} {
		t.Run(name, func(t *testing.T) {
			dir, public, _ := catalogRelease(t, "v0.0.2")
			if err := os.WriteFile(filepath.Join(dir, catalogFileName), content, 0o600); err != nil {
				t.Fatal(err)
			}
			library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
			if _, _, err := library.Import(dir); !errors.Is(err, ErrDigestMismatch) {
				t.Fatalf("import: %v", err)
			}
			if stateHolds(t, library, "releases/v0.0.2") {
				t.Error("a folder is left by a refused import")
			}
		})
	}
}

// Les sommes signées listent le catalogue, le dossier ne l'a pas : refus comme
// un binaire absent, rien d'écrit.
func TestR_D6_4_AListedCatalogMissingFromTheFolderImportsNothing(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	if err := os.Remove(filepath.Join(dir, catalogFileName)); err != nil {
		t.Fatal(err)
	}
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); !errors.Is(err, ErrFolderUnreadable) {
		t.Fatalf("import without the listed catalog: %v", err)
	}
	if stateHolds(t, library, "releases/v0.0.2") {
		t.Error("a folder is left by a refused import")
	}
}

// Un catalogue qui est un lien vers un autre fichier ne se suit pas : le
// dossier est ouvert par os.Root, et le lien sort de la racine.
func TestR_D6_4_ACatalogThatIsASymlinkOutOfTheFolderImportsNothing(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	outside := filepath.Join(t.TempDir(), "elsewhere.tar.gz")
	if err := os.WriteFile(outside, catalogBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, catalogFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, catalogFileName)); err != nil {
		t.Skipf("no symlink here: %v", err)
	}
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); err == nil {
		t.Fatal("a catalog reached through a link out of the folder was imported")
	}
	if stateHolds(t, library, "releases/v0.0.2") {
		t.Error("a folder is left by a refused import")
	}
}

// Le catalogue est signé avec les binaires : une signature d'une autre clé le
// refuse comme le reste.
func TestR_D6_4_ACatalogOfAStrangerSignatureImportsNothing(t *testing.T) {
	dir, _, _ := catalogRelease(t, "v0.0.2")
	other, _, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: other})
	if _, _, err := library.Import(dir); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("import with another key: %v", err)
	}
	if stateHolds(t, library, "releases/v0.0.2") {
		t.Error("a folder is left by a refused import")
	}
}

// Garde verte : un catalogue posé dans le dossier mais que les sommes ne
// listent pas n'est jamais copié (ce que Import fait déjà des autres noms).
func TestR_D6_4_ACatalogTheSumsDoNotListIsNeverCopied(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	writeFile(t, filepath.Join(fixture.dir, catalogFileName), catalogBytes)
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if stateHolds(t, library, "releases/v0.0.2/"+catalogFileName) {
		t.Fatal("a catalog the signature does not cover was copied")
	}
}

// Garde verte : une version sans catalogue (toutes celles d'avant) s'importe
// comme avant, et ne porte pas de catalogue.
func TestR_D6_4_AReleaseWithoutCatalogStillImports(t *testing.T) {
	fixture := newImportFixture(t, Version{0, 0, 2})
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: fixture.publicKey})
	if _, _, err := library.Import(fixture.dir); err != nil {
		t.Fatal(err)
	}
	if stateHolds(t, library, "releases/v0.0.2/"+catalogFileName) {
		t.Fatal("a catalog appeared out of nothing")
	}
	read, err := library.Read(Version{Patch: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Catalog; len(got) != 0 {
		t.Fatalf("Verified.Catalog = %q for a release without one", got)
	}
}

// Une version ne se réécrit pas : le même dossier deux fois ne change rien ;
// la même version avec un autre catalogue (donc d'autres sommes) est refusée.
func TestR_D6_4_ADifferentCatalogUnderTheSameVersionIsAConflict(t *testing.T) {
	dir, public, private := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := library.Import(dir); err != nil {
		t.Fatalf("second import of the same folder: %v", err)
	}
	files := binariesOf("v0.0.2")
	files[catalogFileName] = []byte("another catalog")
	other := writeRelease(t, private, "v0.0.2", files)
	if _, _, err := library.Import(other); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("same version, another catalog: %v", err)
	}
	if got, _ := library.root.ReadFile("releases/v0.0.2/" + catalogFileName); !bytes.Equal(got, catalogBytes) {
		t.Fatalf("the catalog of an imported version was rewritten: %q", got)
	}
}

// Les sommes viennent en dernier : une coupure à l'écriture de SHA256SUMS
// laisse une version non importée (comme avant), que la reprise complète avec
// son catalogue.
func TestR_D6_4_TheSumsAreWrittenAfterTheCatalog(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	var order []string
	library.writeFile = func(root *os.Root, name string, data []byte, perm os.FileMode) error {
		order = append(order, filepath.Base(name))
		return fsx.WriteAtomic(root, name, data, perm)
	}
	if _, _, err := library.Import(dir); err != nil {
		t.Fatal(err)
	}
	if last := order[len(order)-1]; last != brand.ReleaseSumsFile {
		t.Fatalf("the last file written is %s, want the sums: %v", last, order)
	}
	if !slices.Contains(order, catalogFileName) {
		t.Fatalf("the catalog is never written: %v", order)
	}
}

func TestR_D6_4_ACutImportOfACatalogReleaseIsCompletedByTheNext(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	library.writeFile = func(root *os.Root, name string, data []byte, perm os.FileMode) error {
		if filepath.Base(name) == brand.ReleaseSumsFile {
			return &os.PathError{Op: "write", Path: name, Err: syscall.EIO}
		}
		return fsx.WriteAtomic(root, name, data, perm)
	}
	if _, _, err := library.Import(dir); err == nil {
		t.Fatal("import survived a failed write of the sums")
	}
	if versions, _ := library.Versions(); len(versions) != 0 {
		t.Fatalf("a version without its sums is listed: %v", versions)
	}
	library.writeFile = fsx.WriteAtomic
	if _, _, err := library.Import(dir); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if got, err := library.root.ReadFile("releases/v0.0.2/" + catalogFileName); err != nil || !bytes.Equal(got, catalogBytes) {
		t.Fatalf("catalog after the retry: %q %v", got, err)
	}
}

// Le catalogue ne part pas aux machines : la route des versions ne sert que
// les sommes, leur signature et les binaires (OpenServed).
func TestR_D6_4_TheCatalogIsNotServedToAJoiningMachine(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); err != nil {
		t.Fatal(err)
	}
	if file, err := library.OpenServed(Version{Patch: 2}, catalogFileName); !errors.Is(err, ErrNoRelease) {
		if file != nil {
			_ = file.Close()
		}
		t.Fatalf("OpenServed(catalog) = %v", err)
	}
	if _, err := library.Artifact(Version{Patch: 2}, "catalog.tar.gz"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("Artifact with the catalog as an architecture: %v", err)
	}
}

// Octets changés après l'import : la relecture revérifie le catalogue comme
// elle revérifie un binaire (Artifact).
func TestR_D6_4_ACatalogChangedAfterTheImportIsNeverRead(t *testing.T) {
	dir, public, _ := catalogRelease(t, "v0.0.2")
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); err != nil {
		t.Fatal(err)
	}
	if err := library.root.WriteFile("releases/v0.0.2/"+catalogFileName, []byte("changed"), 0o640); err != nil {
		t.Fatal(err)
	}
	if got, err := library.Catalog(Version{Patch: 2}); err == nil || len(got) != 0 {
		t.Fatalf("a catalog changed after the import was read: %q %v", got, err)
	}
	if _, err := library.Read(Version{Patch: 2}); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("Read of a version whose catalog changed: %v", err)
	}
}

// Borne de taille : un catalogue au-delà de la borne est refusé à la lecture,
// jamais mis en mémoire en entier (P3). Saute tant que la borne n'est pas posée.
func TestR_D6_4_ACatalogOverTheSizeLimitIsRefused(t *testing.T) {
	files := map[string][]byte{BinaryName("amd64"): []byte("a binary")}
	files[catalogFileName] = make([]byte, catalogBridgeLimit+1)
	public, private, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dir := writeRelease(t, private, "v0.0.2", files)
	library := NewLibrary(testkit.EmptyRoot(t), Keys{Current: public})
	if _, _, err := library.Import(dir); !errors.Is(err, ErrMalformed) {
		t.Fatalf("import of an oversized catalog: %v", err)
	}
}

// Le nom du catalogue est exact : un motif ouvert élargirait ce que la
// signature couvre sans que install.sh le sache (D6 §5).
func TestR_D6_4_ParseSumsKnowsTheCatalogByItsExactName(t *testing.T) {
	line := func(name string) []byte { return []byte(strings.Repeat("a", 64) + "  " + name + "\n") }
	if _, err := ParseSums(line(catalogFileName)); err != nil {
		t.Fatalf("the catalog is refused by ParseSums: %v", err)
	}
	both := append(line(BinaryName("amd64")), line(catalogFileName)...)
	sums, err := ParseSums(both)
	if err != nil || len(sums) != 2 {
		t.Fatalf("binary and catalog: %v %v", sums, err)
	}
}

func TestR_D6_4_ParseSumsRefusesEveryNameNearTheCatalog(t *testing.T) {
	for _, name := range []string{
		"Catalog.tar.gz", "catalog.tgz", "catalog.tar", "catalog.tar.gz.sig", "catalog.tar.gz ",
		"./catalog.tar.gz", "../catalog.tar.gz", "/catalog.tar.gz", "dir/catalog.tar.gz",
		"catalog.tar.gz\n" + strings.Repeat("0", 64) + "  other", "catalog-2.tar.gz", "xcatalog.tar.gz",
		"catalog.tar.gz*", "*catalog.tar.gz", "catalog",
	} {
		t.Run(name, func(t *testing.T) {
			content := []byte(strings.Repeat("a", 64) + "  " + name + "\n")
			if _, err := ParseSums(content); !errors.Is(err, ErrMalformed) {
				t.Fatalf("ParseSums accepted %q: %v", name, err)
			}
		})
	}
	// Binary-mode star (« sha256sum -b ») stays refused for the catalog too.
	if _, err := ParseSums([]byte(strings.Repeat("a", 64) + " *" + catalogFileName + "\n")); !errors.Is(err, ErrMalformed) {
		t.Fatalf("a binary-mode catalog line: %v", err)
	}
	twice := strings.Repeat("a", 64) + "  " + catalogFileName + "\n" + strings.Repeat("b", 64) + "  " + catalogFileName + "\n"
	if _, err := ParseSums([]byte(twice)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("the catalog listed twice: %v", err)
	}
}

// La forme d'un binaire ne s'élargit pas au catalogue : IsBinaryName reste la
// liste fermée des binaires (agent/update.go la lit pour le nom d'un ordre).
func TestR_D6_4_TheCatalogNameIsNotABinaryName(t *testing.T) {
	if IsBinaryName(catalogFileName) {
		t.Fatal("IsBinaryName accepts the catalog: an agent could be ordered to install it")
	}
}
