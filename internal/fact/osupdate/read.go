package osupdate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/systemdunits"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Run lance une commande et rend sa sortie standard : la machine fictive d'un
// test prend la place d'Exec.
type Run = systemdunits.Run

const (
	// La simulation d'apt se borne à deux minutes : sur un Pi lent elle prend
	// du temps, et l'agent ne l'attend pas plus.
	readTimeout = 120 * time.Second
	// Plus de sortie que cela n'est pas la simulation d'un système.
	maxOutputBytes = 4 << 20
	// aptGetPath est le seul programme lancé : un chemin constant.
	aptGetPath = "/usr/bin/apt-get"
)

// simulateArgs : la simulation de dist-upgrade, jamais celle d'upgrade, qui
// garde en arrière les paquets qui en tirent d'autres (noyau, Proxmox) et
// sous-compte (R-E1-2). -s n'installe rien ; sans verrou, elle tourne même
// sous le compte sans droit de l'agent et pendant un unattended-upgrades.
var simulateArgs = []string{"-s", "-o", "Debug::NoLocking=1", "dist-upgrade"}

var errTooLarge = errors.New("apt output is too large")

// Paths : où Read regarde la machine. Un test les pose dans un dossier
// temporaire.
type Paths struct {
	// Les listes de paquets : leurs fichiers *Release disent l'âge.
	Lists string
	// Le noyau qui tourne.
	RunningKernel string
	// Les noyaux installés : un fichier vmlinuz-<version> chacun.
	Boot string
	// Posé par un paquet qui demande un redémarrage ; un indice de plus.
	RebootRequired string
}

func SystemPaths() Paths {
	return Paths{
		Lists:          "/var/lib/apt/lists",
		RunningKernel:  "/proc/sys/kernel/osrelease",
		Boot:           "/boot",
		RebootRequired: "/var/run/reboot-required",
	}
}

// Exec lance une commande avec un environnement remplacé : un PATH fixe et
// LC_ALL=C, rien de ce que l'agent porte en variables n'arrive à apt. La
// sortie est bornée et la commande s'arrête à readTimeout.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	return execBounded(ctx, readTimeout, name, args...)
}

func execBounded(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...) // #nosec G204 -- la commande et ses arguments sont des constantes de ce paquet.
	command.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	command.WaitDelay = 5 * time.Second
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	output, readErr := fsx.ReadLimited(stdout, maxOutputBytes)
	if errors.Is(readErr, fsx.ErrTooLarge) {
		cancel()
		_ = command.Wait()
		return nil, errTooLarge
	}
	waitErr := command.Wait()
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case readErr != nil:
		return nil, readErr
	case waitErr != nil:
		return nil, waitErr
	}
	return output, nil
}

// Read relève les mises à jour de la machine. Un échec n'est pas une erreur :
// le rapport dit pourquoi les comptes manquent. Sans apt-get, il est vide.
func Read(ctx context.Context, run Run, paths Paths) Report {
	output, err := run(ctx, aptGetPath, simulateArgs...)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		return Report{Packages: []Package{}}
	}
	report := Report{PackageManager: PackageManagerApt, Packages: []Package{}}
	if err == nil {
		report = Parse(output)
	} else {
		report.Failed = true
		report.Reason = reasonOf(err)
	}
	report.KernelRunning = readRunningKernel(paths.RunningKernel)
	report.KernelInstalled = newestInstalledKernel(paths.Boot)
	report.RebootHint = fileExists(paths.RebootRequired)
	report.ListsRefreshedAt = newestListDate(paths.Lists)
	return report
}

func reasonOf(err error) Reason {
	var exit *exec.ExitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return ReasonTimeout
	case errors.As(err, &exit):
		return ReasonAptFailed
	}
	return ReasonUnreadable
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// readRunningKernel : la version du noyau qui tourne ; vide si elle n'a pas la
// forme d'une version.
func readRunningKernel(path string) string {
	content, err := os.ReadFile(path) // #nosec G304 -- chemin constant.
	if err != nil {
		return ""
	}
	version := strings.TrimSpace(string(content))
	if !shape.DebianVersion(version) {
		return ""
	}
	return version
}

// newestInstalledKernel : le plus récent des /boot/vmlinuz-<version>, dans
// l'ordre des versions de Debian ; vide sans noyau reconnu.
func newestInstalledKernel(bootDir string) string {
	files, err := filepath.Glob(filepath.Join(bootDir, "vmlinuz-*"))
	if err != nil {
		return ""
	}
	newest := ""
	for _, file := range files {
		version := strings.TrimPrefix(filepath.Base(file), "vmlinuz-")
		if !shape.DebianVersion(version) {
			continue
		}
		if newest == "" || CompareVersions(version, newest) > 0 {
			newest = version
		}
	}
	return newest
}

// newestListDate : la date la plus récente des fichiers *Release des listes,
// en secondes ; zéro sans liste.
func newestListDate(listsDir string) int64 {
	files, err := filepath.Glob(filepath.Join(listsDir, "*Release"))
	if err != nil {
		return 0
	}
	var newest time.Time
	for _, file := range files {
		info, err := os.Stat(file)
		if err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if newest.IsZero() {
		return 0
	}
	return newest.Unix()
}
