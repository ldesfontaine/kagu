package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

// install.sh est joué par sh contre des versions de releasetest.Write,
// signées par des clés de test que le banc écrit dans le script à la place
// de celles de key.go, comme la publication y écrit MIN_VERSION.

const installScriptPath = "../../install.sh"

// installScriptTools sont les commandes qu'install.sh appelle ; le banc ne
// lui en donne pas d'autre, et choisit ainsi minisign ou openssl.
var installScriptTools = []string{
	"base64", "cat", "curl", "flock", "grep", "install", "mktemp", "od", "rm", "sed", "sha256sum", "tail", "tr", "uname", "wc",
}

// installVerifiers : les deux chemins de la vérification de la signature.
var installVerifiers = []string{"minisign", "openssl"}

func readInstallScript(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(installScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func scriptAssignment(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^` + name + `="([^"]*)"$`)
}

// scriptValue rend la valeur que le script donne à name, écrite une fois.
func scriptValue(t *testing.T, script, name string) string {
	t.Helper()
	found := scriptAssignment(name).FindAllStringSubmatch(script, -1)
	if len(found) != 1 {
		t.Fatalf("install.sh sets %s %d times", name, len(found))
	}
	return found[0][1]
}

// withScriptValue réécrit la ligne de name, comme la publication le fait de
// MIN_VERSION.
func withScriptValue(t *testing.T, script, name, value string) string {
	t.Helper()
	scriptValue(t, script, name)
	return scriptAssignment(name).ReplaceAllLiteralString(script, name+`="`+value+`"`)
}

// Le script porte les deux clés de key.go, la courante et la secours : une
// version de remède signée par la secours passe aussi.
func TestInstallScriptCarriesTheEmbeddedKeys(t *testing.T) {
	script := readInstallScript(t)
	if got := scriptValue(t, script, "CURRENT_KEY"); got != release.CurrentPublicKey {
		t.Errorf("CURRENT_KEY = %q, key.go has %q", got, release.CurrentPublicKey)
	}
	if got := scriptValue(t, script, "BACKUP_KEY"); got != release.BackupPublicKey {
		t.Errorf("BACKUP_KEY = %q, key.go has %q", got, release.BackupPublicKey)
	}
	if got := scriptValue(t, script, "MIN_VERSION"); got != "" {
		t.Errorf("MIN_VERSION is written at publication only, got %q", got)
	}
}

// Les noms du script sont ceux de brand : un renommage qui l'oublie casse ici.
func TestInstallScriptNamesAreTheBrands(t *testing.T) {
	script := readInstallScript(t)
	for name, want := range map[string]string{
		"BINARY_PREFIX":    brand.ReleaseBinaryPrefix,
		"SUMS_FILE":        brand.ReleaseSumsFile,
		"CATALOG_FILE":     brand.ReleaseCatalogFile,
		"SIGNATURE_FILE":   brand.ReleaseSignatureFile,
		"INSTALLED_BINARY": brand.InstalledBinary,
		"KEPT_DIR":         brand.SetupReleaseDir,
		"LOCK_FILE":        brand.SetupLockPath,
		"INSTALL_DOC":      brand.InstallDocURL,
	} {
		if got := scriptValue(t, script, name); got != want {
			t.Errorf("%s = %q, brand has %q", name, got, want)
		}
	}
	variable := brand.EnvPrefix + "RELEASES"
	if line := variable + "=${" + variable + ":-" + brand.ReleaseBaseURL + "}\n"; !strings.Contains(script, "\n"+line) {
		t.Errorf("install.sh does not default %s to %s", variable, brand.ReleaseBaseURL)
	}
}

// Le script reconnaît le système comme setup et join à « Système reconnu » :
// la même liste, le même os-release, le même signe de systemd.
func TestInstallScriptKnowsTheSystemsOfSetup(t *testing.T) {
	script := readInstallScript(t)
	for name, want := range map[string]string{
		"SUPPORTED_SYSTEMS": strings.Join(supportedSystems, "|"),
		"OS_RELEASE":        hostinfo.OSReleasePath,
		"SYSTEMD_DIR":       systemdRunDir,
	} {
		if got := scriptValue(t, script, name); got != want {
			t.Errorf("%s = %q, setup has %q", name, got, want)
		}
	}
}

// debianOSRelease est l'os-release d'une Debian 12, que setup reconnaît.
const debianOSRelease = `PRETTY_NAME="Debian GNU/Linux 12 (bookworm)"
NAME="Debian GNU/Linux"
VERSION_ID="12"
ID=debian
`

// installBench est une machine où install.sh tourne : ses outils seuls dans
// le PATH, un faux id qui dit root, une Debian 12 menée par systemd, le
// binaire, le dossier gardé et le verrou sous un dossier de test, et les
// versions servies par file://.
type installBench struct {
	t          *testing.T
	shell      string
	script     string
	tools      string
	work       string
	releases   string
	minVersion string
	binary     string
	kept       string
	marker     string
	lock       string
	lockSeen   string
	osRelease  string
	systemdDir string
}

func newInstallBench(t *testing.T, verifier string, keys release.Keys, minVersion string) *installBench {
	t.Helper()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	b := &installBench{
		t: t, shell: shell, tools: filepath.Join(dir, "tools"), work: filepath.Join(dir, "tmp"),
		releases: filepath.Join(dir, "releases"), minVersion: minVersion,
		binary: filepath.Join(dir, "usr", "bin", brand.Command), kept: filepath.Join(dir, "var", "setup", "release"),
		marker: filepath.Join(dir, "setup-args"), lock: filepath.Join(dir, "run", "setup.lock"),
		lockSeen: filepath.Join(dir, "lock-seen"), osRelease: filepath.Join(dir, "etc", "os-release"),
		systemdDir: filepath.Join(dir, "run", "systemd", "system"),
	}
	for _, folder := range []string{b.tools, b.work, b.releases, filepath.Dir(b.binary), filepath.Dir(b.osRelease), b.systemdDir} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range append(installScriptTools, verifier) {
		found, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s on this machine", tool)
		}
		if err := os.Symlink(found, filepath.Join(b.tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(b.tools, "id"), []byte("#!/bin/sh\necho 0\n"), 0o755); err != nil { // #nosec G306 -- un faux id de banc.
		t.Fatal(err)
	}
	if err := os.WriteFile(b.osRelease, []byte(debianOSRelease), 0o600); err != nil {
		t.Fatal(err)
	}
	script := readInstallScript(t)
	backup := ""
	if keys.HasBackup() {
		backup = keys.Backup.String()
	}
	for name, value := range map[string]string{
		"MIN_VERSION": minVersion, "CURRENT_KEY": keys.Current.String(), "BACKUP_KEY": backup,
		"INSTALLED_BINARY": b.binary, "KEPT_DIR": b.kept, "LOCK_FILE": b.lock,
		"OS_RELEASE": b.osRelease, "SYSTEMD_DIR": b.systemdDir,
	} {
		script = withScriptValue(t, script, name, value)
	}
	b.script = filepath.Join(dir, "install.sh")
	if err := os.WriteFile(b.script, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

// binaries rend des binaires de version qui, lancés, notent leurs arguments
// (ce que setup recevrait) et si le verrou de setup est libre pour eux.
func (b *installBench) binaries(version string) map[string][]byte {
	binaries := make(map[string][]byte)
	for _, arch := range []string{"amd64", "arm64"} {
		binaries[release.BinaryName(arch)] = []byte("#!/bin/sh\n# " + arch + " " + version + "\n" +
			"exec 8>>" + b.lock + "\nif flock -n 8; then echo free; else echo held; fi > " + b.lockSeen + "\n" +
			"printf '%s\\n' \"$@\" > " + b.marker + "\n")
	}
	return binaries
}

// serve met dir à l'adresse de la version que le script attend : un miroir
// peut y servir n'importe quelle version signée.
func (b *installBench) serve(dir string) {
	if err := os.Symlink(dir, filepath.Join(b.releases, "v"+b.minVersion)); err != nil {
		b.t.Fatal(err)
	}
}

// run lance « sh install.sh --rights observe » ; rend sa sortie d'erreur et
// s'il a fini sans erreur.
func (b *installBench) run() (string, bool) {
	b.t.Helper()
	return b.runWith("--rights", "observe")
}

// runWith lance « sh install.sh args… ».
func (b *installBench) runWith(args ...string) (string, bool) {
	b.t.Helper()
	command := exec.Command(b.shell, append([]string{b.script}, args...)...) // #nosec G204 -- le script du dépôt, joué par le test.
	command.Env = []string{"PATH=" + b.tools, "TMPDIR=" + b.work, brand.EnvPrefix + "RELEASES=file://" + b.releases}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err := command.Run()
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		b.t.Fatal(err)
	}
	if left, _ := os.ReadDir(b.work); len(left) != 0 {
		b.t.Errorf("install.sh left its temporary folder: %v", left)
	}
	return stderr.String(), err == nil
}

// refused vérifie un refus qui dit reason, avant toute écriture : ni binaire,
// ni dossier gardé, ni setup lancé.
func (b *installBench) refused(stderr string, ok bool, reason string) {
	b.t.Helper()
	if ok || !strings.Contains(stderr, reason) {
		b.t.Fatalf("install.sh did not refuse with %q: ok=%v\n%s", reason, ok, stderr)
	}
	for _, written := range []string{b.binary, filepath.Dir(filepath.Dir(b.kept)), b.marker} {
		if _, err := os.Lstat(written); !errors.Is(err, os.ErrNotExist) {
			b.t.Errorf("written before the refusal: %s", written)
		}
	}
}

// installed vérifie que le binaire de cette machine est posé, que les
// fichiers de la version sont gardés pour setup, et que setup a reçu
// l'adresse des versions et les arguments du script.
func (b *installBench) installed(stderr string, ok bool, served string) {
	b.t.Helper()
	if !ok {
		b.t.Fatalf("install.sh refused:\n%s", stderr)
	}
	want, err := os.ReadFile(filepath.Join(served, release.BinaryName(runtime.GOARCH)))
	if err != nil {
		b.t.Fatal(err)
	}
	if got, err := os.ReadFile(b.binary); err != nil || !bytes.Equal(got, want) {
		b.t.Fatalf("installed binary %q %v", got, err)
	}
	entries, err := os.ReadDir(served)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, entry := range entries {
		original, _ := os.ReadFile(filepath.Join(served, entry.Name()))
		if kept, err := os.ReadFile(filepath.Join(b.kept, entry.Name())); err != nil || !bytes.Equal(kept, original) {
			b.t.Errorf("%s is not kept for setup: %v", entry.Name(), err)
		}
	}
	args, err := os.ReadFile(b.marker)
	if err != nil {
		b.t.Fatalf("setup was not launched: %v", err)
	}
	wantArgs := "setup\n--releases-url\nfile://" + b.releases + "\n--rights\nobserve\n"
	if string(args) != wantArgs {
		b.t.Fatalf("setup received %q, want %q", args, wantArgs)
	}
	b.lockFreeForTheCommand()
}

// lockFreeForTheCommand : setup ou join, lancés par le script, trouvent le
// verrou libre et le prennent.
func (b *installBench) lockFreeForTheCommand() {
	b.t.Helper()
	if seen, err := os.ReadFile(b.lockSeen); err != nil || string(seen) != "free\n" {
		b.t.Fatalf("the command launched by install.sh saw the lock %q %v", seen, err)
	}
}

// goAccepts est le jugement de référence, celui du binaire : la signature
// par release.VerifySums (signature globale comprise), puis la version
// minimale.
func goAccepts(t *testing.T, dir string, keys release.Keys, minVersion string) bool {
	t.Helper()
	sums, _ := os.ReadFile(filepath.Join(dir, brand.ReleaseSumsFile))
	signature, _ := os.ReadFile(filepath.Join(dir, brand.ReleaseSignatureFile))
	signed, err := release.VerifySums(sums, signature, keys)
	if err != nil {
		return false
	}
	floor, err := release.ParseVersion("v" + minVersion)
	if err != nil {
		t.Fatal(err)
	}
	return signed.Version.Compare(floor) >= 0
}

// sameVerdictAsGo : le script refait en shell ce que release.Verify fait ; il
// juge comme lui.
func sameVerdictAsGo(t *testing.T, dir string, keys release.Keys, minVersion string, scriptAccepted bool) {
	t.Helper()
	if goAccepts(t, dir, keys, minVersion) != scriptAccepted {
		t.Fatalf("install.sh accepted=%v, release.VerifySums says the opposite", scriptAccepted)
	}
}

func testReleaseKeys(t *testing.T) (release.Keys, release.PrivateKey) {
	t.Helper()
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return release.Keys{Current: public}, private
}

// rewriteFile change old en new dans un fichier de la version servie.
func rewriteFile(t *testing.T, name, old, new string) {
	t.Helper()
	content, err := os.ReadFile(name) // #nosec G304 -- un fichier du test.
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte(old)) {
		t.Fatalf("%s has no %q", name, old)
	}
	if err := os.WriteFile(name, bytes.Replace(content, []byte(old), []byte(new), 1), 0o600); err != nil {
		t.Fatal(err)
	}
}

// R-B1-14, W-F5 : une v0.9.0 signée servie à la place de la v1.0.0 est
// refusée avant toute écriture ; une signature des sommes valable dont le
// commentaire de confiance a été changé aussi ; la bonne version est posée.
// Par minisign comme par openssl.
func TestR_B1_14_InstallScriptRefusesAnOlderSignedVersionOrAChangedTrustedComment(t *testing.T) {
	for _, verifier := range installVerifiers {
		t.Run(verifier, func(t *testing.T) {
			keys, private := testReleaseKeys(t)

			t.Run("older signed version", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v0.9.0", b.binaries("v0.9.0"))
				b.serve(served)
				stderr, ok := b.run()
				b.refused(stderr, ok, "version plus ancienne que celle attendue : v0.9.0 servie, v1.0.0 au moins")
				sameVerdictAsGo(t, served, keys, "1.0.0", ok)
			})

			t.Run("changed trusted comment", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v0.9.0", b.binaries("v0.9.0"))
				// Les sommes et leur signature sont intactes : seule la
				// version du commentaire a changé.
				rewriteFile(t, filepath.Join(served, brand.ReleaseSignatureFile), "version:v0.9.0", "version:v1.0.0")
				b.serve(served)
				stderr, ok := b.run()
				b.refused(stderr, ok, "commentaire de confiance")
				sameVerdictAsGo(t, served, keys, "1.0.0", ok)
			})

			t.Run("right version", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
				b.serve(served)
				stderr, ok := b.run()
				b.installed(stderr, ok, served)
				sameVerdictAsGo(t, served, keys, "1.0.0", ok)
			})
		})
	}
}

// Les autres refus, avant toute écriture, et ce qui passe : une version plus
// récente que MIN_VERSION, une version de remède signée par la secours, une
// version à son plancher (R-B2-11) ; un plancher au-dessus de sa version est
// refusé, comme release.VerifySums le refuse.
func TestInstallScript_JudgesLikeTheBinary(t *testing.T) {
	keys, private := testReleaseKeys(t)
	backupPublic, backupPrivate, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	keys.Backup = backupPublic
	_, stranger, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name            string
		signer          release.PrivateKey
		version         string
		floor           string
		minVersion      string
		change          func(t *testing.T, served string)
		reason          string
		extraSumsName   string // nom d'une ligne ajoutée aux sommes, signées de nouveau
		goReadsNoBinary bool   // la somme d'un binaire ne se juge que dans le script : le Go ne lit pas le binaire
		extraSumsMark   string // séparateur de cette ligne ; deux espaces si vide
	}{
		{name: "newer version", signer: private, version: "v1.0.1", minVersion: "1.0.0"},
		{name: "remedy signed by the backup key", signer: backupPrivate, version: "v1.0.0", minVersion: "1.0.0"},
		{name: "version at its floor", signer: private, version: "v1.0.1", floor: "v1.0.1", minVersion: "1.0.0"},
		{name: "floor above the version", signer: private, version: "v1.0.1", floor: "v1.0.2", minVersion: "1.0.0",
			reason: "plancher v1.0.2 au-dessus de la version v1.0.1"},
		{name: "another key", signer: stranger, version: "v1.0.0", minVersion: "1.0.0", reason: "faite par une autre clé"},
		{name: "unpublished script", signer: private, version: "v1.0.0", minVersion: "", reason: "MIN_VERSION vide"},
		{name: "changed sums", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "signature refusée",
			change: func(t *testing.T, served string) {
				rewriteFile(t, filepath.Join(served, brand.ReleaseSumsFile), "  ", "  ./")
			}},
		{name: "changed binary", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "somme fausse", goReadsNoBinary: true,
			change: func(t *testing.T, served string) {
				rewriteFile(t, filepath.Join(served, release.BinaryName(runtime.GOARCH)), "printf", "echo pwned;printf")
			}},
		{name: "legacy algorithm", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "non pré-haché",
			change: func(t *testing.T, served string) {
				legacySignature(t, filepath.Join(served, brand.ReleaseSignatureFile))
			}},
		{name: "other file in the trusted comment", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "commentaire de confiance",
			change: func(t *testing.T, served string) {
				rewriteFile(t, filepath.Join(served, brand.ReleaseSignatureFile), "file:SHA256SUMS", "file:other")
			}},
		// Des sommes signées dont un nom sortirait de $work ou de $KEPT_DIR (R-B1-14).
		{name: "sums naming a parent folder", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "SHA256SUMS mal formé",
			extraSumsName: "../pwned"},
		{name: "sums naming a file without the binary prefix", signer: private, version: "v1.0.0", minVersion: "1.0.0",
			reason:        "SHA256SUMS mal formé",
			extraSumsName: "pwned"},
		// La borne de l'architecture est celle de release.IsBinaryName.
		{name: "sums naming a one character architecture", signer: private, version: "v1.0.0", minVersion: "1.0.0",
			reason: "SHA256SUMS mal formé", extraSumsName: release.BinaryName("x")},
		{name: "sums naming a seventeen character architecture", signer: private, version: "v1.0.0", minVersion: "1.0.0",
			reason: "SHA256SUMS mal formé", extraSumsName: release.BinaryName(strings.Repeat("x", 17))},
		{name: "sums with a binary-mode star", signer: private, version: "v1.0.0", minVersion: "1.0.0", reason: "SHA256SUMS mal formé",
			extraSumsName: release.BinaryName("extra"), extraSumsMark: " *"},
	}
	for _, verifier := range installVerifiers {
		for _, c := range cases {
			t.Run(verifier+"/"+c.name, func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, c.minVersion)
				served := releasetest.WriteWithFloor(t, c.signer, c.version, c.floor, b.binaries(c.version))
				if c.change != nil {
					c.change(t, served)
				}
				if c.extraSumsName != "" {
					signWithExtraSumsLine(t, served, private, c.version, c.floor, c.extraSumsName, c.extraSumsMark)
				}
				if c.minVersion == "" {
					b.minVersion = "0.0.0"
				}
				b.serve(served)
				stderr, ok := b.run()
				if c.reason == "" {
					b.installed(stderr, ok, served)
				} else {
					b.refused(stderr, ok, c.reason)
				}
				if c.minVersion != "" && !c.goReadsNoBinary {
					sameVerdictAsGo(t, served, keys, c.minVersion, ok)
				}
			})
		}
	}
}

// signWithExtraSumsLine ajoute aux sommes de la version servie une ligne qui
// nomme name, et les signe de nouveau : la signature est valable, seul le nom
// est hors forme.
func signWithExtraSumsLine(t *testing.T, served string, private release.PrivateKey, version, floor, name, mark string) {
	t.Helper()
	if mark == "" {
		mark = "  "
	}
	sums, err := os.ReadFile(filepath.Join(served, brand.ReleaseSumsFile)) // #nosec G304 -- un fichier du test.
	if err != nil {
		t.Fatal(err)
	}
	sums = append(sums, strings.Repeat("0", 64)+mark+name+"\n"...)
	releasetest.SignSums(t, served, private, version, floor, sums)
}

// legacySignature donne à la signature l'algorithme « Ed », non pré-haché.
func legacySignature(t *testing.T, name string) {
	t.Helper()
	content, err := os.ReadFile(name) // #nosec G304 -- un fichier du test.
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(content), "\n")
	header, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	header[1] = 'd'
	lines[1] = base64.StdEncoding.EncodeToString(header)
	if err := os.WriteFile(name, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// serveLibrary met dir dans la bibliothèque d'un faux serve, à
// <serveur>/releases/v<MIN_VERSION>/ ; rend l'adresse du serveur.
func (b *installBench) serveLibrary(dir string) string {
	b.t.Helper()
	library := filepath.Join(filepath.Dir(b.releases), "serve", "releases")
	if err := os.MkdirAll(library, 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(library, "v"+b.minVersion)); err != nil {
		b.t.Fatal(err)
	}
	return "file://" + filepath.Dir(library)
}

// joined vérifie que le binaire de cette machine est posé depuis served, que
// rien n'est gardé pour setup, et que join a reçu les arguments de la ligne,
// tels quels.
func (b *installBench) joined(stderr string, ok bool, served string, args ...string) {
	b.t.Helper()
	if !ok {
		b.t.Fatalf("install.sh join refused:\n%s", stderr)
	}
	want, err := os.ReadFile(filepath.Join(served, release.BinaryName(runtime.GOARCH)))
	if err != nil {
		b.t.Fatal(err)
	}
	if got, err := os.ReadFile(b.binary); err != nil || !bytes.Equal(got, want) {
		b.t.Fatalf("installed binary %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Dir(filepath.Dir(b.kept))); !errors.Is(err, os.ErrNotExist) {
		b.t.Errorf("join kept the release for setup: %v", err)
	}
	received, err := os.ReadFile(b.marker)
	if err != nil {
		b.t.Fatalf("join was not launched: %v", err)
	}
	if wantArgs := strings.Join(args, "\n") + "\n"; string(received) != wantArgs {
		b.t.Fatalf("join received %q, want %q", received, wantArgs)
	}
	b.lockFreeForTheCommand()
}

// joinLine rend les arguments de la ligne d'ajout, join en tête.
func joinLine(server string) []string {
	return []string{"join", "--server", server, "--server-key", "SHA256:kq3V9xA", "--rights", "manage"}
}

// withoutOtherBinaries retire de la version servie les binaires d'une autre
// architecture : join ne prend que le sien.
func withoutOtherBinaries(t *testing.T, served string) {
	t.Helper()
	for _, arch := range []string{"amd64", "arm64"} {
		if arch == runtime.GOARCH {
			continue
		}
		if err := os.Remove(filepath.Join(served, release.BinaryName(arch))); err != nil {
			t.Fatal(err)
		}
	}
}

// R-B1-12, N-M8 : la ligne d'ajout lance ce même script, qui vérifie la
// version comme pour setup puis lance join. La bibliothèque de serve n'est
// qu'une source de fichiers, prise quand l'adresse des versions ne répond
// pas : un binaire changé, des sommes changées ou une version signée par une
// autre clé y sont refusés avant toute écriture. Par minisign comme par
// openssl.
func TestR_B1_12_TheJoinLineRunsTheReleasesScriptNeverOneFromServe(t *testing.T) {
	_, stranger, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, verifier := range installVerifiers {
		t.Run(verifier, func(t *testing.T) {
			keys, private := testReleaseKeys(t)

			t.Run("from the releases address", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
				withoutOtherBinaries(t, served)
				b.serve(served)
				line := joinLine("https://kagu.example.org")
				stderr, ok := b.runWith(line...)
				b.joined(stderr, ok, served, line...)
			})

			t.Run("from the library of serve", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
				line := joinLine(b.serveLibrary(served))
				stderr, ok := b.runWith(line...)
				b.joined(stderr, ok, served, line...)
			})

			t.Run("from the library, --server=", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
				line := []string{"join", "--server=" + b.serveLibrary(served), "--rights", "observe"}
				stderr, ok := b.runWith(line...)
				b.joined(stderr, ok, served, line...)
			})

			refusals := []struct {
				name   string
				signer release.PrivateKey
				change func(t *testing.T, served string)
				reason string
			}{
				{name: "changed binary in the library", signer: private, reason: "somme fausse",
					change: func(t *testing.T, served string) {
						rewriteFile(t, filepath.Join(served, release.BinaryName(runtime.GOARCH)), "printf", "echo pwned;printf")
					}},
				{name: "changed sums in the library", signer: private, reason: "signature refusée",
					change: func(t *testing.T, served string) {
						rewriteFile(t, filepath.Join(served, brand.ReleaseSumsFile), "  ", "  ./")
					}},
				{name: "release signed by another key in the library", signer: stranger, reason: "faite par une autre clé"},
				{name: "older release in the library", signer: private, reason: "version plus ancienne"},
			}
			for _, c := range refusals {
				t.Run(c.name, func(t *testing.T) {
					b := newInstallBench(t, verifier, keys, "1.0.0")
					version := "v1.0.0"
					if strings.HasPrefix(c.name, "older") {
						version = "v0.9.0"
					}
					served := releasetest.Write(t, c.signer, version, b.binaries(version))
					if c.change != nil {
						c.change(t, served)
					}
					stderr, ok := b.runWith(joinLine(b.serveLibrary(served))...)
					b.refused(stderr, ok, c.reason)
				})
			}

			t.Run("no releases address and no server", func(t *testing.T) {
				b := newInstallBench(t, verifier, keys, "1.0.0")
				stderr, ok := b.runWith("join", "--rights", "observe")
				b.refused(stderr, ok, "pas de --server")
			})
		})
	}
}

// setup n'a pas de repli : sans l'adresse des versions, il refuse même si
// une bibliothèque répond.
func TestInstallScript_SetupHasNoLibraryFallback(t *testing.T) {
	keys, private := testReleaseKeys(t)
	b := newInstallBench(t, "openssl", keys, "1.0.0")
	served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
	stderr, ok := b.runWith("--server", b.serveLibrary(served), "--rights", "observe")
	b.refused(stderr, ok, "téléchargement impossible")
}

// E04-16, R-B1-2 : un système que setup ne reconnaît pas, ou que systemd ne
// mène pas, est refusé avant toute écriture, verrou compris, pour setup
// comme pour join, avec le lien de l'installation à la main.
func TestInstallScript_RefusesAnUnsupportedSystemBeforeWriting(t *testing.T) {
	keys, private := testReleaseKeys(t)
	systems := []struct {
		name   string
		change func(b *installBench)
		reason string
	}{
		{name: "alpine", reason: "système non pris en charge : Alpine Linux 3.20.3", change: func(b *installBench) {
			if err := os.WriteFile(b.osRelease, []byte("NAME=\"Alpine Linux\"\nID=alpine\nVERSION_ID=3.20.3\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "no os-release", reason: "système non pris en charge : sans /", change: func(b *installBench) {
			if err := os.Remove(b.osRelease); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "debian 12 without systemd", reason: "systemd ne mène pas cette machine", change: func(b *installBench) {
			if err := os.Remove(b.systemdDir); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, system := range systems {
		for _, line := range [][]string{{"--rights", "observe"}, joinLine("https://kagu.example.org")} {
			t.Run(system.name+"/"+line[0], func(t *testing.T) {
				b := newInstallBench(t, "openssl", keys, "1.0.0")
				b.serve(releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0")))
				system.change(b)
				stderr, ok := b.runWith(line...)
				b.refused(stderr, ok, system.reason)
				if !strings.Contains(stderr, brand.InstallDocURL) {
					t.Errorf("the refusal does not link the manual installation:\n%s", stderr)
				}
				if _, err := os.Lstat(b.lock); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the lock was written for an unsupported system: %v", err)
				}
			})
		}
	}
}

// E04-12, R-B1-3 : pendant qu'un setup, un join ou un autre install.sh tient
// le verrou de setup, install.sh s'arrête en le disant, avant toute écriture.
func TestInstallScript_StopsOnTheLockOfSetup(t *testing.T) {
	keys, private := testReleaseKeys(t)
	for _, line := range [][]string{{"--rights", "observe"}, joinLine("https://kagu.example.org")} {
		t.Run(line[0], func(t *testing.T) {
			b := newInstallBench(t, "openssl", keys, "1.0.0")
			served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
			b.serve(served)
			if err := os.MkdirAll(filepath.Dir(b.lock), 0o755); err != nil {
				t.Fatal(err)
			}
			release, held, err := holdLock(b.lock)
			if err != nil || !held {
				t.Fatalf("take the lock: held=%v %v", held, err)
			}
			stderr, ok := b.runWith(line...)
			b.refused(stderr, ok, "une autre installation (install.sh, setup ou join) tourne déjà sur cette machine (verrou "+b.lock+")")

			release()
			stderr, ok = b.run()
			b.installed(stderr, ok, served)
		})
	}
}

// E04-16 : le sha256sum de BusyBox n'a pas --strict. Le script ne passe
// aucune option à sha256sum : un sha256sum qui les refuse toutes laisse
// poser la bonne version, et refuse toujours un binaire changé.
func TestInstallScript_ChecksSumsWithoutSha256sumOptions(t *testing.T) {
	keys, private := testReleaseKeys(t)
	for _, changed := range []bool{false, true} {
		b := newInstallBench(t, "openssl", keys, "1.0.0")
		real, err := exec.LookPath("sha256sum")
		if err != nil {
			t.Skip("no sha256sum")
		}
		strict := filepath.Join(b.tools, "sha256sum")
		if err := os.Remove(strict); err != nil {
			t.Fatal(err)
		}
		wrapper := "#!/bin/sh\n[ $# -eq 0 ] || { echo \"sha256sum: unrecognized option: $1\" >&2; exit 1; }\nexec " + real + "\n"
		if err := os.WriteFile(strict, []byte(wrapper), 0o755); err != nil { // #nosec G306 -- un faux outil de banc.
			t.Fatal(err)
		}
		served := releasetest.Write(t, private, "v1.0.0", b.binaries("v1.0.0"))
		if changed {
			rewriteFile(t, filepath.Join(served, release.BinaryName(runtime.GOARCH)), "printf", "echo pwned;printf")
		}
		b.serve(served)
		stderr, ok := b.run()
		if changed {
			b.refused(stderr, ok, "somme fausse : binaire changé")
		} else {
			b.installed(stderr, ok, served)
		}
	}
}
