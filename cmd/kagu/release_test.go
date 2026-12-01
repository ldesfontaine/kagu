package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/config"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

const testKeyVariable = "TEST_RELEASE_SIGNING_KEY"

// releaseFixture est un dossier de version : un binaire factice, ses sommes,
// et une paire de clés produite par keygen.
type releaseFixture struct {
	dir       string
	binary    string
	sums      string
	keyFile   string
	publicKey release.PublicKey
}

func newReleaseFixture(t *testing.T) releaseFixture {
	t.Helper()
	fixture := releaseFixture{dir: t.TempDir()}
	fixture.binary = filepath.Join(fixture.dir, release.BinaryName("amd64"))
	if err := os.WriteFile(fixture.binary, []byte("a few bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("a few bytes"))
	fixture.sums = filepath.Join(fixture.dir, "SHA256SUMS")
	if err := os.WriteFile(fixture.sums, []byte(hex.EncodeToString(digest[:])+"  "+release.BinaryName("amd64")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.keyFile = filepath.Join(fixture.dir, "release.key")
	var out bytes.Buffer
	if err := releaseCommand([]string{"keygen", "-o", fixture.keyFile}, &out, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if text, found := strings.CutPrefix(line, "Clé publique : "); found {
			key, err := release.ParsePublicKey(text)
			if err != nil {
				t.Fatal(err)
			}
			fixture.publicKey = key
		}
	}
	return fixture
}

func (fixture releaseFixture) privateKey(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(fixture.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func (fixture releaseFixture) trusted() (release.Keys, error) {
	return release.Keys{Current: fixture.publicKey}, nil
}

func (fixture releaseFixture) sign(t *testing.T) {
	t.Helper()
	getenv := func(name string) string {
		if name == testKeyVariable {
			return fixture.privateKey(t)
		}
		return ""
	}
	if err := releaseCommand([]string{"sign", "-key-env", testKeyVariable, "-version", "v0.0.2", fixture.sums}, &bytes.Buffer{}, getenv, nil); err != nil {
		t.Fatal(err)
	}
}

func mustRefuse(t *testing.T, err error, want string) {
	t.Helper()
	var refused *refusal
	if !errors.As(err, &refused) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if !strings.Contains(refused.message, want) {
		t.Fatalf("refusal %q does not contain %q", refused.message, want)
	}
}

// verifyArgs rend les arguments de `release verify` avec une configuration
// et un state_dir sous t.TempDir() : un test ne lit jamais la configuration
// de la machine où il tourne.
func verifyArgs(t *testing.T, args ...string) []string {
	t.Helper()
	configPath, stateDir := writeConfig(t)
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return append([]string{"verify", "-config", configPath}, args...)
}

func TestReleaseSign_WritesAMinisigThatVerifyAccepts(t *testing.T) {
	fixture := newReleaseFixture(t)
	fixture.sign(t)

	info, err := os.Stat(fixture.sums + ".minisig")
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("signature file: %v %v", info, err)
	}
	var out bytes.Buffer
	if err := releaseCommand(verifyArgs(t, fixture.binary), &out, nil, fixture.trusted); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("a few bytes"))
	want := "ok v0.0.2 " + release.BinaryName("amd64") + " sha256:" + hex.EncodeToString(digest[:]) + "\n"
	if out.String() != want {
		t.Fatalf("verify printed %q, want %q", out.String(), want)
	}

	// Les mêmes fichiers donnés un par un, depuis un autre dossier.
	moved := t.TempDir()
	for name, path := range map[string]string{"sums": fixture.sums, "sig": fixture.sums + ".minisig"} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(moved, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	args := verifyArgs(t, "-sums", filepath.Join(moved, "sums"), "-sig", filepath.Join(moved, "sig"), fixture.binary)
	if err := releaseCommand(args, &out, nil, fixture.trusted); err != nil || out.String() != want {
		t.Fatalf("explicit paths: %q %v", out.String(), err)
	}
}

func TestReleaseVerify_RefusesATamperedBinary(t *testing.T) {
	fixture := newReleaseFixture(t)
	fixture.sign(t)
	if err := os.WriteFile(fixture.binary, []byte("a few bytes, changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := releaseCommand(verifyArgs(t, fixture.binary), &out, nil, fixture.trusted)
	mustRefuse(t, err, "n'est pas celle de la version signée")
	if out.Len() != 0 {
		t.Fatalf("nothing must be printed on a refusal: %q", out.String())
	}
}

func TestReleaseVerify_RefusesChangedSumsAndAnotherKey(t *testing.T) {
	fixture := newReleaseFixture(t)
	fixture.sign(t)

	other, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	err = releaseCommand(verifyArgs(t, fixture.binary), &bytes.Buffer{}, nil, func() (release.Keys, error) { return release.Keys{Current: other}, nil })
	mustRefuse(t, err, "aucune des clés de version que ce binaire croit encore")

	sums, err := os.ReadFile(fixture.sums)
	if err != nil {
		t.Fatal(err)
	}
	// Le binaire change et ses sommes avec lui : la signature, elle, ne suit pas.
	forged := []byte("0" + string(sums[1:]))
	if sums[0] == '0' {
		forged[0] = '1'
	}
	if err := os.WriteFile(fixture.sums, forged, 0o600); err != nil {
		t.Fatal(err)
	}
	err = releaseCommand(verifyArgs(t, fixture.binary), &bytes.Buffer{}, nil, fixture.trusted)
	mustRefuse(t, err, "signature de SHA256SUMS est fausse")
}

func TestReleaseVerify_RefusesAFileNotInTheVersionAndMissingSums(t *testing.T) {
	fixture := newReleaseFixture(t)
	fixture.sign(t)
	renamed := filepath.Join(fixture.dir, "tool")
	if err := os.Rename(fixture.binary, renamed); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, releaseCommand(verifyArgs(t, renamed), &bytes.Buffer{}, nil, fixture.trusted), "n'est pas dans SHA256SUMS")

	alone := filepath.Join(t.TempDir(), release.BinaryName("amd64"))
	if err := os.WriteFile(alone, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, releaseCommand(verifyArgs(t, alone), &bytes.Buffer{}, nil, fixture.trusted), "côte à côte")
}

func TestReleaseVerify_WithoutEmbeddedKey_Refuses(t *testing.T) {
	fixture := newReleaseFixture(t)
	fixture.sign(t)
	noKey := func() (release.Keys, error) { return release.Keys{}, release.ErrNoTrustedKey }
	err := releaseCommand(verifyArgs(t, fixture.binary), &bytes.Buffer{}, nil, noKey)
	mustRefuse(t, err, "n'embarque pas de clé de version")
}

func TestRunRelease_EmbeddedKeyIsEmptyInThisBuild(t *testing.T) {
	if release.CurrentPublicKey != "" {
		t.Skip("une clé de version est embarquée")
	}
	fixture := newReleaseFixture(t)
	fixture.sign(t)
	mustRefuse(t, runRelease(verifyArgs(t, fixture.binary)), "n'embarque pas de clé de version")
}

func TestReleaseSign_RefusesAnEmptyKeyVariable(t *testing.T) {
	fixture := newReleaseFixture(t)
	args := []string{"sign", "-key-env", testKeyVariable, "-version", "v0.0.2", fixture.sums}
	empty := func(string) string { return "  \n" }
	mustRefuse(t, releaseCommand(args, &bytes.Buffer{}, empty, nil), testKeyVariable)
	if _, err := os.Stat(fixture.sums + ".minisig"); err == nil {
		t.Fatal("no signature must be written without a key")
	}

	secret := func(string) string { return "this-is-not-a-key" }
	err := releaseCommand(args, &bytes.Buffer{}, secret, nil)
	mustRefuse(t, err, "ne contient pas une clé privée")
	if strings.Contains(err.Error(), "this-is-not-a-key") {
		t.Fatal("the refusal must not repeat the variable")
	}
}

func TestReleaseSign_RefusesABadVersionAndUnreadableSums(t *testing.T) {
	fixture := newReleaseFixture(t)
	getenv := func(string) string { return fixture.privateKey(t) }
	mustRefuse(t, releaseCommand([]string{"sign", "-key-env", testKeyVariable, "-version", "0.0.2", fixture.sums}, &bytes.Buffer{}, getenv, nil), "vX.Y.Z")

	notSums := filepath.Join(fixture.dir, "notes.txt")
	if err := os.WriteFile(notSums, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, releaseCommand([]string{"sign", "-key-env", testKeyVariable, "-version", "v0.0.2", notSums}, &bytes.Buffer{}, getenv, nil), "n'est pas un fichier de sommes")
}

// R-B2-11, QA-17 : -floor pose le plancher dans le commentaire de confiance
// signé, jamais dans SHA256SUMS ; un plancher mal écrit ou au-dessus de la
// version est refusé avant de signer.
func TestReleaseSign_PutsTheFloorInTheTrustedComment(t *testing.T) {
	fixture := newReleaseFixture(t)
	getenv := func(string) string { return fixture.privateKey(t) }
	sign := func(floor string) error {
		return releaseCommand([]string{"sign", "-key-env", testKeyVariable, "-version", "v0.0.2", "-floor", floor, fixture.sums}, &bytes.Buffer{}, getenv, nil)
	}
	mustRefuse(t, sign("0.0.1"), "le plancher doit s'écrire vX.Y.Z")
	mustRefuse(t, sign("v0.0.3"), "le plancher v0.0.3 est au-dessus de la version v0.0.2")
	if _, err := os.Stat(fixture.sums + ".minisig"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("signed after a refusal: %v", err)
	}
	sumsBefore, err := os.ReadFile(fixture.sums)
	if err != nil {
		t.Fatal(err)
	}
	if err := sign("v0.0.2"); err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(fixture.sums)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := os.ReadFile(fixture.sums + ".minisig")
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := fixture.trusted()
	signed, err := release.VerifySums(sums, signature, keys)
	if err != nil || signed.Floor != (release.Version{Patch: 2}) || !bytes.Equal(sums, sumsBefore) {
		t.Fatalf("floor %s, sums changed %v, %v", signed.Floor, !bytes.Equal(sums, sumsBefore), err)
	}
}

func TestReleaseKeygen_RefusesAnExistingFileAndWrites0600(t *testing.T) {
	fixture := newReleaseFixture(t)
	info, err := os.Stat(fixture.keyFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private key file: %v %v", info, err)
	}
	if _, err := release.ParsePrivateKey(fixture.privateKey(t)); err != nil {
		t.Fatalf("keygen wrote something that is not a private key: %v", err)
	}
	before := fixture.privateKey(t)
	var out bytes.Buffer
	mustRefuse(t, releaseCommand([]string{"keygen", "-o", fixture.keyFile}, &out, nil, nil), "existe déjà")
	if fixture.privateKey(t) != before || out.Len() != 0 {
		t.Fatal("an existing key must be left untouched")
	}

	// Ce que l'opérateur lit : la clé publique, jamais la privée, et la suite à donner.
	var printed bytes.Buffer
	otherKeyFile := filepath.Join(t.TempDir(), "other.key")
	if err := releaseCommand([]string{"keygen", "-o", otherKeyFile}, &printed, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(printed.String(), "RELEASE_SIGNING_KEY") || !strings.Contains(printed.String(), "internal/kit/release/key.go") {
		t.Fatalf("keygen advice: %q", printed.String())
	}
	written, err := os.ReadFile(otherKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(printed.String(), strings.TrimSpace(string(written))) {
		t.Fatal("keygen must not print the private key")
	}
}

func TestReleaseCommand_RefusesAMissingOrUnknownSubcommand(t *testing.T) {
	mustRefuse(t, releaseCommand(nil, &bytes.Buffer{}, nil, nil), "sous-commande manquante")
	mustRefuse(t, releaseCommand([]string{"publish"}, &bytes.Buffer{}, nil, nil), "sous-commande inconnue")
	mustRefuse(t, releaseCommand(verifyArgs(t), &bytes.Buffer{}, nil, func() (release.Keys, error) { return release.Keys{}, nil }), "verify attend un fichier")
}

// importFixture signe une version avec une clé de test et rend le dossier que
// l'opérateur donnerait à `release import`.
func importFixture(t *testing.T, version string) (dir string, key release.PublicKey, private release.PrivateKey) {
	t.Helper()
	key, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return releasetest.Write(t, private, version, releasetest.Binaries(version, "amd64", "arm64")), key, private
}

func TestReleaseImport_ThenServeOffersTheUpdate(t *testing.T) {
	dir, key, _ := importFixture(t, "v0.0.2")
	configPath, stateDir := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: key}, nil }
	var out bytes.Buffer
	if err := releaseCommand([]string{"import", "-config", configPath, dir}, &out, nil, trusted); err != nil {
		t.Fatal(err)
	}
	if out.String() != "importé v0.0.2 : kagu-linux-amd64, kagu-linux-arm64\n" {
		t.Fatalf("output %q", out.String())
	}
	// serve lit la bibliothèque dans le même dossier d'état : la version est là.
	root, err := openStateDir(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	artifact, err := release.NewLibrary(root, release.Keys{Current: key}).Artifact(release.Version{Patch: 2}, "arm64")
	if err != nil || artifact.Name != "kagu-linux-arm64" {
		t.Fatalf("artifact %+v %v", artifact, err)
	}
	// Une seconde fois, rien ne change et la commande réussit.
	if err := releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, trusted); err != nil {
		t.Fatalf("second import: %v", err)
	}
}

// Une version signée par la clé de secours s'importe comme une autre.
func TestReleaseImport_AcceptsAVersionSignedByTheBackupKey(t *testing.T) {
	dir, backup, _ := importFixture(t, "v0.0.2")
	current, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	configPath, _ := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: current, Backup: backup}, nil }
	if err := releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, trusted); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseImport_RefusesWhatItCannotVerify(t *testing.T) {
	dir, key, private := importFixture(t, "v0.0.2")
	configPath, _ := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: key}, nil }
	run := func(arguments ...string) error {
		return releaseCommand(append([]string{"import", "-config", configPath}, arguments...), &bytes.Buffer{}, nil, trusted)
	}

	mustRefuse(t, run(), "attend le dossier")
	mustRefuse(t, run(filepath.Join(t.TempDir(), "absent")), "introuvable")
	mustRefuse(t, run(t.TempDir()), "introuvable")

	other, _, _ := importFixture(t, "v0.0.2")
	mustRefuse(t, run(other), "aucune des clés de version que ce binaire croit encore")

	// Un binaire modifié après la signature.
	if err := os.WriteFile(filepath.Join(dir, "kagu-linux-amd64"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, run(dir), "n'a pas la somme de la version signée")

	// Rien ne reste d'une version refusée ; une autre version avec d'autres
	// sommes sous le même numéro est refusée après la première.
	if err := run(releasetest.Write(t, private, "v0.0.2", releasetest.Binaries("v0.0.2", "amd64", "arm64"))); err != nil {
		t.Fatal(err)
	}
	conflicting := releasetest.Write(t, private, "v0.0.2", map[string][]byte{"kagu-linux-amd64": []byte("another")})
	mustRefuse(t, run(conflicting), "ne se réécrit jamais")

	noKey := func() (release.Keys, error) { return release.Keys{}, release.ErrNoTrustedKey }
	mustRefuse(t, releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, noKey), "n'embarque pas de clé de version")
}

// R-B2-10 : release import passe par la bibliothèque de serve. Une version de
// secours importée note la courante dans state_dir ; une version de
// l'ancienne courante est ensuite refusée. Une note illisible : rien n'est
// importé.
func TestR_B2_10_ReleaseImportRefusesAReleaseOfARetiredKey(t *testing.T) {
	_, current, currentPrivate := importFixture(t, "v0.0.1")
	remedy, backup, _ := importFixture(t, "v0.0.2")
	configPath, stateDir := writeConfig(t)
	trusted := func() (release.Keys, error) { return release.Keys{Current: current, Backup: backup}, nil }
	run := func(dir string) error {
		return releaseCommand([]string{"import", "-config", configPath, dir}, &bytes.Buffer{}, nil, trusted)
	}
	if err := run(remedy); err != nil {
		t.Fatalf("signed by the backup key: %v", err)
	}
	note, err := os.ReadFile(filepath.Join(stateDir, brand.RetiredKeysFile))
	if err != nil || string(note) != current.String()+"\n" {
		t.Fatalf("note %q %v", note, err)
	}
	former := releasetest.Write(t, currentPrivate, "v0.0.3", releasetest.Binaries("v0.0.3", "amd64"))
	mustRefuse(t, run(former), "que ce binaire croit encore")

	if err := os.WriteFile(filepath.Join(stateDir, brand.RetiredKeysFile), []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, run(remedy), "ne se lit pas")
	if _, err := os.Stat(filepath.Join(stateDir, brand.ReleasesDir, "v0.0.3")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the release of the retired key was stored: %v", err)
	}
}

// R-B2-10 (ARB-13) : verify croit les clés d'import et d'upgrade. Sur une
// machine Kagu dont state_dir retire la courante, une version qu'elle signe
// est refusée, la même signée par la secours passe. Sans config.toml (un
// poste sans serveur), les clés du binaire. Une note ou une configuration
// présente mais illisible : rien n'est cru.
func TestR_B2_10_ReleaseVerifyRefusesAReleaseOfARetiredKey(t *testing.T) {
	current, currentPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	backup, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	keys := release.Keys{Current: current, Backup: backup}
	trusted := func() (release.Keys, error) { return keys, nil }
	binaries := releasetest.Binaries("v1.0.0", "amd64")
	byCurrent := filepath.Join(releasetest.Write(t, currentPrivate, "v1.0.0", binaries), "kagu-linux-amd64")
	byBackup := filepath.Join(releasetest.Write(t, backupPrivate, "v1.0.0", binaries), "kagu-linux-amd64")
	configPath, stateDir := writeConfig(t)
	verify := func(configPath, file string) error {
		return releaseCommand([]string{"verify", "-config", configPath, file}, &bytes.Buffer{}, nil, trusted)
	}

	// Un -config nommé qui n'existe pas n'est pas un poste sans serveur.
	absent := filepath.Join(t.TempDir(), "absent.toml")
	mustRefuse(t, verify(absent, byCurrent), absent+" n'existe pas")
	t.Run("default path absent", func(t *testing.T) {
		if _, err := os.Stat(config.DefaultPath); !errors.Is(err, fs.ErrNotExist) {
			t.Skipf("%s is on this machine (%v): a station without a server cannot be played here", config.DefaultPath, err)
		}
		if err := verify(config.DefaultPath, byCurrent); err != nil {
			t.Fatalf("without config.toml at the default path, the embedded keys: %v", err)
		}
	})

	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := release.NoteRetirement(root, release.Release{ByBackup: true}, keys); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, verify(configPath, byCurrent), "une clé retirée n'en est plus une")
	if err := verify(configPath, byBackup); err != nil {
		t.Fatalf("signed by the backup key: %v", err)
	}

	if err := os.WriteFile(filepath.Join(stateDir, brand.RetiredKeysFile), []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = verify(configPath, byBackup)
	mustRefuse(t, err, "la note des clés de version retirées ne se lit pas")
	if !strings.Contains(err.Error(), release.ErrRetiredKeysUnreadable.Error()) {
		t.Fatalf("refusal does not say release.retired_keys_unreadable: %v", err)
	}

	unreadable := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(unreadable, []byte("state_dir = [[[\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, verify(unreadable, byBackup), "lancez verify en root")
	missingState, _ := writeConfig(t)
	mustRefuse(t, verify(missingState, byBackup), "lancez verify en root")
	// Le cas d'un opérateur qui n'est pas root : config.toml ne s'ouvre pas.
	if os.Geteuid() != 0 {
		if err := os.Chmod(configPath, 0); err != nil {
			t.Fatal(err)
		}
		mustRefuse(t, verify(configPath, byBackup), "lancez verify en root")
	}
}
