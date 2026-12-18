package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

// Le bloc de GET /api/agent-migration est joué par sh contre un faux hôte des
// versions (file://). Les commandes de root qui toucheraient la machine
// (systemctl, runuser, sed -i, install hors du dossier de la copie) notent
// leurs appels sans rien faire ; install, pour la copie vérifiée, est le vrai,
// sans -o/-g (le test n'est pas root) et sous un dossier de test.

type migrationBench struct {
	t        *testing.T
	shell    string
	tools    string
	work     string
	releases string
	calls    string
	marker   string
	copyDir  string
	signed   release.Release
}

// newMigrationBench sert, sous v1.0.0, une version signée dont le binaire
// de chaque architecture est tamper(arch, contenu signé) ; à côté, un
// install.sh piégé qui écrirait marker s'il tournait.
func newMigrationBench(t *testing.T, tamper func(content []byte) []byte) *migrationBench {
	t.Helper()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	b := &migrationBench{
		t: t, shell: shell, tools: filepath.Join(dir, "tools"), work: filepath.Join(dir, "tmp"),
		releases: filepath.Join(dir, "releases"), calls: filepath.Join(dir, "calls"),
		marker: filepath.Join(dir, "install-sh-ran"), copyDir: filepath.Join(dir, "run", "migration"),
	}
	for _, folder := range []string{b.tools, b.work, b.releases} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"curl", "mktemp", "uname", "sed", "sha256sum", "grep", "cat"} {
		found, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s on this machine", tool)
		}
		if tool == "sed" {
			// sed -i est la réécriture de l'unité : noté, jamais fait.
			b.writeTool(tool, "case \" $*\" in *\" -i \"*) echo \"sed $*\" >> "+b.calls+"; exit 0 ;; esac\nexec "+found+" \"$@\"\n")
			continue
		}
		if err := os.Symlink(found, filepath.Join(b.tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"systemctl", "runuser"} {
		b.writeTool(tool, "echo \""+tool+" $*\" >> "+b.calls+"\necho ExecStart=shim\n")
	}
	realInstall, err := exec.LookPath("install")
	if err != nil {
		t.Skip("no install on this machine")
	}
	b.writeTool("install", b.installShim(realInstall))

	keys, private := testReleaseKeys(t)
	served := releasetest.Write(t, private, "v1.0.0", releasetest.Binaries("v1.0.0", "amd64", "arm64"))
	sums, _ := os.ReadFile(filepath.Join(served, brand.ReleaseSumsFile))
	signature, _ := os.ReadFile(filepath.Join(served, brand.ReleaseSignatureFile))
	if b.signed, err = release.VerifySums(sums, signature, keys); err != nil {
		t.Fatal(err)
	}
	// Le faux hôte sert, après la signature, un autre binaire que celui des sommes.
	for _, arch := range []string{"amd64", "arm64"} {
		name := filepath.Join(served, release.BinaryName(arch))
		content, err := os.ReadFile(name) // #nosec G304 -- un fichier du test.
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, tamper(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	trap := "#!/bin/sh\ntouch " + b.marker + "\n"
	if err := os.WriteFile(filepath.Join(served, brand.ReleaseInstallScript), []byte(trap), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(served, filepath.Join(b.releases, "v1.0.0")); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *migrationBench) writeTool(name, body string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.tools, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { // #nosec G306 -- un faux outil de banc.
		b.t.Fatal(err)
	}
}

// installShim laisse le vrai install poser la copie sous le dossier de test
// (sans -o ni -g) quand la destination est sous ce dossier ; tout autre appel est noté sans effet.
func (b *migrationBench) installShim(real string) string {
	return `for last; do :; done
case $last in "` + b.copyDir + `"*) ;; *) echo "install $*" >> ` + b.calls + `; exit 0 ;; esac
skip=no
for word in "$@"; do
	shift
	if [ "$skip" = yes ]; then skip=no; continue; fi
	case $word in -o | -g) skip=yes; continue ;; esac
	set -- "$@" "$word"
done
exec ` + real + ` "$@"
`
}

// block joue le bloc de la migration (variante root) ; rend sa sortie d'erreur
// et s'il a fini sans erreur.
func (b *migrationBench) block() (string, bool) {
	b.t.Helper()
	text, err := machine.GuardMigrationText("file://"+b.releases, "v1.0.0", b.signed, true)
	if err != nil {
		b.t.Fatal(err)
	}
	text = strings.ReplaceAll(text, brand.MigrationDir, b.copyDir)
	command := exec.Command(b.shell, "-c", text) // #nosec G204 -- le bloc que le test juge, sur un banc.
	command.Env = []string{"PATH=" + b.tools, "TMPDIR=" + b.work}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err = command.Run()
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		b.t.Fatal(err)
	}
	return stderr.String(), err == nil
}

func (b *migrationBench) callsMade() string {
	b.t.Helper()
	content, err := os.ReadFile(b.calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		b.t.Fatal(err)
	}
	return string(content)
}

// R-DROIT-10, R-A5-10, R-B2-12 : le bloc de migration ne pose le lanceur ni
// le binaire de l'agent que si le binaire servi est celui de l'empreinte que
// le serveur a lue, signature vérifiée. Le faux hôte sert un autre binaire :
// le bloc s'arrête avant systemctl stop et avant tout install vers le
// lanceur ; le lanceur reste absent ; l'install.sh piégé servi à côté ne
// tourne jamais. Témoin : le bon binaire va jusqu'au bout.
func TestR_DROIT_10_TheGuardMigrationRefusesUnsignedSums(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the block is for Linux machines")
	}
	t.Run("a binary other than the signed digest", func(t *testing.T) {
		b := newMigrationBench(t, func(content []byte) []byte { return append(content, "#backdoor\n"...) })
		stderr, ok := b.block()
		if ok {
			t.Fatalf("the block went through:\n%s", stderr)
		}
		if calls := b.callsMade(); calls != "" {
			t.Errorf("the block touched the machine before refusing:\n%s", calls)
		}
		if _, err := os.Lstat(b.marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a served file ran: %v", err)
		}
	})

	t.Run("the signed binary", func(t *testing.T) {
		b := newMigrationBench(t, func(content []byte) []byte { return content })
		stderr, ok := b.block()
		if !ok {
			t.Fatalf("the block stopped:\n%s", stderr)
		}
		if _, err := os.Lstat(b.marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a served file ran: %v", err)
		}
		if info, err := os.Stat(filepath.Join(b.copyDir, brand.Command)); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("the verified copy: %v %v", info, err)
		}
		calls := b.callsMade()
		for _, want := range []string{
			"systemctl stop " + brand.AgentUnit,
			"install -m 0755 -o root -g root " + filepath.Join(b.copyDir, brand.Command) + " " + brand.AgentGuardPath,
			"systemctl start " + brand.AgentUnit,
		} {
			if !strings.Contains(calls, want+"\n") {
				t.Errorf("the block did not call %q:\n%s", want, calls)
			}
		}
	})
}
