package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

// Les tests de T08-02 côté commande et script (PREP-T08-02.md §5) : `release
// import` copie le catalogue avec les binaires et n'ouvre pas la base (Q-T08-02-1) ;
// install.sh accepte le nom exact du catalogue dans les sommes, et lui seul.

const catalogName = "catalog.tar.gz"

var catalogContent = []byte("an archive of models; release import only checks its bytes")

// catalogRelease écrit une version signée : binaires factices et catalogue.
func catalogRelease(t *testing.T, version string) (dir string, key release.PublicKey, private release.PrivateKey) {
	t.Helper()
	key, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	files := releasetest.Binaries(version, "amd64", "arm64")
	files[catalogName] = slices.Clone(catalogContent)
	return releasetest.Write(t, private, version, files), key, private
}

func TestR_D6_4_ReleaseImportCopiesTheCatalogAndNeverOpensTheDatabase(t *testing.T) {
	dir, key, _ := catalogRelease(t, "v0.0.2")
	configPath, stateDir := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: key}, nil }
	var out bytes.Buffer
	if err := releaseCommand([]string{"import", "-config", configPath, dir}, &out, nil, trusted); err != nil {
		t.Fatalf("a release with a signed catalog is refused: %v", err)
	}
	if !strings.Contains(out.String(), "kagu-linux-amd64, kagu-linux-arm64") {
		t.Fatalf("output %q does not list the binaries", out.String())
	}
	got, err := os.ReadFile(filepath.Join(stateDir, brand.ReleasesDir, "v0.0.2", catalogName))
	if err != nil || !bytes.Equal(got, catalogContent) {
		t.Fatalf("catalog in the library: %q %v", got, err)
	}
	// Q-T08-02-1 : c'est serve qui remplit catalog_models ; release import n'ouvre pas la base.
	if _, err := os.Lstat(filepath.Join(stateDir, brand.DatabaseFile)); !os.IsNotExist(err) {
		t.Fatalf("release import opened the database: %v", err)
	}
}

func TestR_D6_4_ReleaseImportRefusesAnAlteredCatalogAndSaysSo(t *testing.T) {
	dir, key, _ := catalogRelease(t, "v0.0.2")
	altered := slices.Clone(catalogContent)
	altered[0] ^= 0x01
	if err := os.WriteFile(filepath.Join(dir, catalogName), altered, 0o600); err != nil {
		t.Fatal(err)
	}
	configPath, stateDir := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: key}, nil }
	err := releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, trusted)
	mustRefuse(t, err, "catalogue")
	// Le refus ne dit pas « un binaire » : c'est le catalogue qui est abîmé.
	if strings.Contains(err.Error(), "un binaire") {
		t.Fatalf("the refusal blames a binary: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(stateDir, brand.ReleasesDir, "v0.0.2")); !os.IsNotExist(err) {
		t.Fatalf("a refused import left a folder: %v", err)
	}
}

// Un binaire abîmé garde son message d'avant, catalogue sain.
func TestR_D6_4_ReleaseImportStillBlamesTheBinaryForABinary(t *testing.T) {
	dir, key, _ := catalogRelease(t, "v0.0.2")
	if err := os.WriteFile(filepath.Join(dir, "kagu-linux-amd64"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath, _ := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: key}, nil }
	mustRefuse(t, releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, trusted), "un binaire n'a pas la somme")
}

// install.sh juge comme le binaire : le nom exact du catalogue passe, par
// minisign comme par openssl ; setup le garde avec la version, join ne prend
// que son binaire. Un nom voisin est refusé (une liste fermée, jamais un motif).
func TestR_D6_4_InstallScriptAcceptsTheCatalogByItsExactName(t *testing.T) {
	for _, verifier := range installVerifiers {
		t.Run(verifier+"/setup keeps the catalog with the release", func(t *testing.T) {
			keys, private := testReleaseKeys(t)
			b := newInstallBench(t, verifier, keys, "1.0.0")
			files := b.binaries("v1.0.0")
			files[catalogName] = slices.Clone(catalogContent)
			served := releasetest.Write(t, private, "v1.0.0", files)
			b.serve(served)
			stderr, ok := b.run()
			b.installed(stderr, ok, served) // chaque fichier du dossier servi est gardé, catalogue compris
			if kept, err := os.ReadFile(filepath.Join(b.kept, catalogName)); err != nil || !bytes.Equal(kept, catalogContent) {
				t.Fatalf("catalog kept for setup: %q %v", kept, err)
			}
			sameVerdictAsGo(t, served, keys, "1.0.0", ok)
		})
		t.Run(verifier+"/join takes only its binary", func(t *testing.T) {
			keys, private := testReleaseKeys(t)
			b := newInstallBench(t, verifier, keys, "1.0.0")
			files := b.binaries("v1.0.0")
			files[catalogName] = slices.Clone(catalogContent)
			served := releasetest.Write(t, private, "v1.0.0", files)
			line := joinLine(b.serveLibrary(served))
			stderr, ok := b.runWith(line...)
			b.joined(stderr, ok, served, line...)
		})
		t.Run(verifier+"/a catalog changed after the signature", func(t *testing.T) {
			keys, private := testReleaseKeys(t)
			b := newInstallBench(t, verifier, keys, "1.0.0")
			files := b.binaries("v1.0.0")
			files[catalogName] = slices.Clone(catalogContent)
			served := releasetest.Write(t, private, "v1.0.0", files)
			if err := os.WriteFile(filepath.Join(served, catalogName), []byte("changed"), 0o600); err != nil {
				t.Fatal(err)
			}
			b.serve(served)
			stderr, ok := b.run()
			b.refused(stderr, ok, "somme fausse")
		})
		for _, name := range []string{"Catalog.tar.gz", "catalog.tgz", "catalog.tar.gz.sig", "dir/catalog.tar.gz", "../catalog.tar.gz", "catalog-2.tar.gz"} {
			t.Run(verifier+"/near name "+name, func(t *testing.T) {
				keys, private := testReleaseKeys(t)
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
				signWithExtraSumsLine(t, served, private, "v1.0.0", "", name, "")
				b.serve(served)
				stderr, ok := b.run()
				b.refused(stderr, ok, "SHA256SUMS mal formé")
				sameVerdictAsGo(t, served, keys, "1.0.0", ok)
			})
		}
	}
}

// `kagu upgrade` pose la version vérifiée sous un dossier de passage, puis
// l'importe : si ce dossier n'a pas le catalogue que les sommes listent,
// l'import suivant le refuse (fichier introuvable). Le catalogue part donc
// avec les binaires, comme les sommes et la signature.
func TestR_D6_4_UpgradeStagesTheCatalogWithTheBinaries(t *testing.T) {
	dir, key, _ := catalogRelease(t, "v0.0.2")
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	library := release.NewLibrary(root, release.Keys{Current: key})
	if _, _, err := library.Import(dir); err != nil {
		t.Fatalf("a release with a signed catalog is refused: %v", err)
	}
	verified, err := library.Read(release.Version{Patch: 2})
	if err != nil {
		t.Fatal(err)
	}
	staged := (&upgradeRun{verified: verified}).stagedFiles()
	if !bytes.Equal(staged[catalogName], catalogContent) {
		t.Fatalf("the staged files are %v: the catalog is missing", slices.Sorted(maps.Keys(staged)))
	}
	if size := (&upgradeRun{verified: verified}).stagedSize(); size < uint64(len(catalogContent)) {
		t.Fatalf("stagedSize %d does not count the catalog", size)
	}
}
