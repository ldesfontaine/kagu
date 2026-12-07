// Package releasetest écrit des versions signées pour les tests, avec une clé
// tirée par le test : jamais la clé de confiance du binaire.
package releasetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// Binaries rend, pour chaque architecture, un contenu de binaire qui dit sa
// version et son architecture.
func Binaries(version string, arches ...string) map[string][]byte {
	binaries := make(map[string][]byte, len(arches))
	for _, arch := range arches {
		binaries[release.BinaryName(arch)] = []byte("the " + arch + " binary of " + version)
	}
	return binaries
}

// Write écrit dans un dossier neuf les binaires, SHA256SUMS et sa signature
// faite avec private pour cette version, et rend le dossier : c'est ce que
// `release import` reçoit.
func Write(t testing.TB, private release.PrivateKey, version string, binaries map[string][]byte) string {
	t.Helper()
	return WriteWithFloor(t, private, version, "", binaries)
}

// WriteWithFloor est Write pour une version qui porte un plancher de sécurité
// (vX.Y.Z) dans son commentaire de confiance ; vide, aucun.
func WriteWithFloor(t testing.TB, private release.PrivateKey, version, floor string, binaries map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	names := make([]string, 0, len(binaries))
	for name := range binaries {
		names = append(names, name)
	}
	slices.Sort(names)
	var sums string
	for _, name := range names {
		digest := sha256.Sum256(binaries[name])
		sums += hex.EncodeToString(digest[:]) + "  " + name + "\n"
		write(t, filepath.Join(dir, name), binaries[name])
	}
	SignSums(t, dir, private, version, floor, []byte(sums))
	return dir
}

// SignSums remplace les sommes d'une version déjà écrite par sums et les signe
// de nouveau, pour cette version et ce plancher (vide : aucun) : la signature
// est valable, seul le contenu des sommes a changé.
func SignSums(t testing.TB, dir string, private release.PrivateKey, version, floor string, sums []byte) {
	t.Helper()
	signature, err := release.Sign(sums, private, trustedComment(t, version, floor))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, brand.ReleaseSumsFile), sums)
	write(t, filepath.Join(dir, brand.ReleaseSignatureFile), signature)
}

// trustedComment écrit le commentaire de confiance ; une version qui ne se
// lit pas y est écrite telle quelle, pour les tests qui la veulent refusée.
func trustedComment(t testing.TB, version, floor string) string {
	t.Helper()
	parsed, err := release.ParseVersion(version)
	if err != nil {
		return "timestamp:1\tfile:" + brand.ReleaseSumsFile + "\tversion:" + version
	}
	var floorVersion release.Version
	if floor != "" {
		if floorVersion, err = release.ParseVersion(floor); err != nil {
			t.Fatal(err)
		}
	}
	return release.TrustedComment(1, parsed, floorVersion)
}

func write(t testing.TB, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// CatalogArchive écrit catalog.tar.gz : un dossier par modèle, son model.yml
// dedans (nom -> texte du modèle), dans l'ordre des noms.
func CatalogArchive(t testing.TB, models map[string]string) []byte {
	t.Helper()
	folders := make(map[string]map[string][]byte, len(models))
	for name, text := range models {
		folders[name] = map[string][]byte{"model.yml": []byte(text)}
	}
	return CatalogArchiveOf(t, folders)
}

// CatalogArchiveOf écrit une archive de catalogue dont les dossiers portent
// les fichiers donnés (nom du dossier -> nom du fichier -> contenu) : un
// model.yml, et les images d'un import. Dossiers et fichiers y sont dans
// l'ordre des noms.
func CatalogArchiveOf(t testing.TB, folders map[string]map[string][]byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	write := func(header tar.Header, content []byte) {
		if err := writer.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		write(tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755}, nil)
		for _, file := range slices.Sorted(maps.Keys(folders[name])) {
			content := folders[name][file]
			write(tar.Header{Name: name + "/" + file, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(content))}, content)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zipper := gzip.NewWriter(&out)
	if _, err := zipper.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
