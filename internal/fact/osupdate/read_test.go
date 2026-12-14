package osupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// recorded lit une sortie réelle de « apt-get -s dist-upgrade », prise sur une
// machine du système nommé (podman, listes fraîches).
func recorded(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

type fakeApt struct {
	output []byte
	err    error
	calls  [][]string
}

func (f *fakeApt) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return f.output, f.err
}

func emptyPaths(t *testing.T) Paths {
	t.Helper()
	dir := t.TempDir()
	return Paths{
		Lists:          filepath.Join(dir, "lists"),
		RunningKernel:  filepath.Join(dir, "osrelease"),
		Boot:           filepath.Join(dir, "boot"),
		RebootRequired: filepath.Join(dir, "reboot-required"),
	}
}

// Le total vient de la ligne de bilan d'apt (« 16 upgraded, 0 newly
// installed »), la sécurité du nombre de lignes dont un dépôt finit par
// « -security » dans la sortie enregistrée.
var systems = []struct {
	file     string
	pending  int
	security int
}{
	{"debian12.txt", 16, 16},
	{"ubuntu2404.txt", 16, 15},
	{"proxmox8.txt", 18, 16},
}

func TestR_E1_3_SecurityIsARepositoryEndingInSecurity(t *testing.T) {
	for _, system := range systems {
		t.Run(system.file, func(t *testing.T) {
			report := Parse(recorded(t, system.file))
			if report.Pending != system.pending || report.Security != system.security {
				t.Errorf("pending %d, security %d ; attendu %d et %d", report.Pending, report.Security, system.pending, system.security)
			}
			for _, update := range report.Packages {
				if update.To == "" || update.Name == "" {
					t.Errorf("paquet sans nom ou sans version : %+v", update)
				}
			}
		})
	}
}

func TestR_E1_3_ProxmoxKeepsItsOwnRepositoryApart(t *testing.T) {
	report := Parse(recorded(t, "proxmox8.txt"))
	notSecurity := map[string]Package{}
	for _, update := range report.Packages {
		if !update.Security {
			notSecurity[update.Name] = update
		}
	}
	want := map[string]Package{
		"pve-xtermjs":       {Name: "pve-xtermjs", From: "4.16.0-3", To: "5.5.0-2"},
		"proxmox-termproxy": {Name: "proxmox-termproxy", To: "1.1.1"},
	}
	if len(notSecurity) != len(want) {
		t.Fatalf("hors sécurité : %v", notSecurity)
	}
	for name, update := range want {
		if notSecurity[name] != update {
			t.Errorf("%s = %+v, attendu %+v", name, notSecurity[name], update)
		}
	}
}

func TestR_E1_3_OnlyTheEndOfARepositoryNameDecides(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		secure bool
	}{
		{"Debian", "Inst libc6 [1.0-1] (1.0-2 Debian-Security:12/oldstable-security [amd64])", true},
		{"deux dépôts dont un de sécurité", "Inst libc6 [1.0-1] (1.0-2 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])", true},
		{"mises à jour courantes", "Inst libc6 [1.0-1] (1.0-2 Debian:12.8/oldstable-updates [amd64])", false},
		{"« security » au milieu", "Inst libc6 [1.0-1] (1.0-2 Debian:security-tools/stable [amd64])", false},
		{"suffixe collé à un autre mot", "Inst libc6 [1.0-1] (1.0-2 Evil:1/stable-securityx [amd64])", false},
		{"sans dépôt", "Inst libc6 [1.0-1] (1.0-2)", false},
	}
	for _, c := range cases {
		report := Parse([]byte(c.line + "\n"))
		if report.Pending != 1 || (report.Security == 1) != c.secure {
			t.Errorf("%s : pending %d, security %d", c.name, report.Pending, report.Security)
		}
	}
}

func TestParse_OnlyInstLinesCountAndTextFromTheMachineIsFiltered(t *testing.T) {
	output := "Conf libc6 (1.0-2 Debian-Security:12/oldstable-security [amd64])\n" +
		"Remv old [1.0]\n" +
		"Inst Bad\x1bName [1.0-1] (1.0-2 Debian-Security:12/oldstable-security [amd64])\n" +
		"Inst libc6 [1.0-1] (1.0-2 Debian-Security:12/oldstable-security [amd64])\n" +
		"Inst longversion [1.0-1] (" + strings.Repeat("9", 80) + " Debian:12/oldstable [amd64])\n" +
		"Inst garbled\n"
	report := Parse([]byte(output))
	if report.Pending != 4 || report.Security != 2 {
		t.Errorf("pending %d, security %d", report.Pending, report.Security)
	}
	if len(report.Packages) != 1 || report.Packages[0].Name != "libc6" {
		t.Errorf("seul un paquet de forme valide est listé : %+v", report.Packages)
	}
}

func TestParse_ListIsBoundedSecurityFirst(t *testing.T) {
	var output strings.Builder
	for i := range MaxPackages + 50 {
		origin := "Debian:12/oldstable-updates"
		if i >= MaxPackages {
			origin = "Debian-Security:12/oldstable-security"
		}
		output.WriteString("Inst pkg" + strings.Repeat("a", i%7) + string(rune('a'+i/26%26)) + string(rune('a'+i%26)) + " [1.0-1] (1.0-2 " + origin + " [amd64])\n")
	}
	report := Parse([]byte(output.String()))
	if report.Pending != MaxPackages+50 || report.Security != 50 {
		t.Errorf("pending %d, security %d : les comptes ne se bornent pas", report.Pending, report.Security)
	}
	if len(report.Packages) != MaxPackages {
		t.Fatalf("%d paquets listés, borne %d", len(report.Packages), MaxPackages)
	}
	for _, update := range report.Packages[:50] {
		if !update.Security {
			t.Fatalf("la sécurité passe en tête : %+v", update)
		}
	}
}

func TestR_E1_2_TheSimulationIsDistUpgradeNeverUpgrade(t *testing.T) {
	apt := &fakeApt{output: recorded(t, "debian12.txt")}
	Read(context.Background(), apt.run, emptyPaths(t))
	if len(apt.calls) != 1 {
		t.Fatalf("%d commandes lancées, une seule attendue : %v", len(apt.calls), apt.calls)
	}
	call := apt.calls[0]
	if call[0] != "/usr/bin/apt-get" {
		t.Errorf("programme %q", call[0])
	}
	if call[len(call)-1] != "dist-upgrade" || slices.Contains(call, "upgrade") {
		t.Errorf("la simulation est celle de dist-upgrade, jamais d'upgrade : %v", call)
	}
}

func TestR_E1_2_CountsOnTheRecordedOutputsGoThroughRead(t *testing.T) {
	for _, system := range systems {
		apt := &fakeApt{output: recorded(t, system.file)}
		report := Read(context.Background(), apt.run, emptyPaths(t))
		if report.PackageManager != "apt" || report.Failed || report.Pending != system.pending || report.Security != system.security {
			t.Errorf("%s : %+v", system.file, report)
		}
	}
}

func TestR_E1_1_TheOnlyCommandIsTheSimulation(t *testing.T) {
	apt := &fakeApt{output: recorded(t, "proxmox8.txt")}
	Read(context.Background(), apt.run, emptyPaths(t))
	if len(apt.calls) != 1 {
		t.Fatalf("%d commandes : %v", len(apt.calls), apt.calls)
	}
	if !slices.Contains(apt.calls[0], "-s") {
		t.Errorf("sans -s, apt appliquerait : %v", apt.calls[0])
	}
	for _, word := range []string{"update", "install", "upgrade", "full-upgrade", "autoremove", "reboot"} {
		if slices.Contains(apt.calls[0], word) {
			t.Errorf("la commande porte %q : %v", word, apt.calls[0])
		}
	}
}

func TestR_E1_1_NothingIsWrittenOnTheMachine(t *testing.T) {
	paths := emptyPaths(t)
	root := filepath.Dir(paths.Boot)
	apt := &fakeApt{output: recorded(t, "debian12.txt")}
	Read(context.Background(), apt.run, paths)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("la lecture a écrit : %v", entries)
	}
}

func TestExec_ReplacesTheEnvironment(t *testing.T) {
	t.Setenv("KAGU_SECRET_FOR_TEST", "ne-doit-pas-passer")
	output, err := Exec(context.Background(), "/usr/bin/env")
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != "LC_ALL=C\nSYSTEMD_COLORS=0\nPATH=/usr/bin:/bin:/usr/sbin:/sbin\n" {
		t.Errorf("environnement : %q", output)
	}
}

func TestRead_WithoutAptGetThereIsNoPackageManager(t *testing.T) {
	for _, missing := range []error{&fs.PathError{Op: "fork/exec", Path: "/usr/bin/apt-get", Err: fs.ErrNotExist}, exec.ErrNotFound} {
		paths := emptyPaths(t)
		write(t, paths.RunningKernel, "6.1.0-25-amd64\n")
		report := Read(context.Background(), (&fakeApt{err: missing}).run, paths)
		if report.PackageManager != "" || report.Failed || report.Pending != 0 || report.KernelRunning != "" || report.Packages == nil {
			t.Errorf("sans apt-get : %+v", report)
		}
	}
}

func TestRead_AFailureSaysWhyWithAClosedReason(t *testing.T) {
	exit := exec.Command("/bin/false").Run()
	cases := []struct {
		name string
		err  error
		want Reason
	}{
		{"temps dépassé", context.DeadlineExceeded, ReasonTimeout},
		{"apt répond par une erreur", exit, ReasonAptFailed},
		{"lancement impossible", errors.New("permission denied"), ReasonUnreadable},
	}
	for _, c := range cases {
		report := Read(context.Background(), (&fakeApt{err: c.err}).run, emptyPaths(t))
		if report.PackageManager != "apt" || !report.Failed || report.Reason != c.want || report.Pending != 0 || report.Packages == nil {
			t.Errorf("%s : %+v", c.name, report)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestR_E1_4_ANewerInstalledKernelExpectsARebootWithoutTheFlagFile(t *testing.T) {
	paths := emptyPaths(t)
	write(t, paths.RunningKernel, "6.1.0-25-amd64\n")
	write(t, filepath.Join(paths.Boot, "vmlinuz-6.1.0-25-amd64"), "")
	write(t, filepath.Join(paths.Boot, "vmlinuz-6.1.0-26-amd64"), "")
	report := Read(context.Background(), (&fakeApt{output: recorded(t, "debian12.txt")}).run, paths)
	if report.RebootHint {
		t.Fatal("le fichier reboot-required n'existe pas")
	}
	if report.KernelRunning != "6.1.0-25-amd64" || report.KernelInstalled != "6.1.0-26-amd64" || !report.RebootExpected() {
		t.Errorf("redémarrage attendu : tourne %q, installé %q, indice %v", report.KernelRunning, report.KernelInstalled, report.RebootHint)
	}
}

func TestR_E1_4_TheKernelDecidesAndTheFileIsOneMoreHint(t *testing.T) {
	cases := []struct {
		name      string
		running   string
		installed []string
		hint      bool
		want      bool
	}{
		{"même noyau", "6.1.0-25-amd64", []string{"6.1.0-25-amd64"}, false, false},
		{"installé plus ancien", "6.1.0-26-amd64", []string{"6.1.0-25-amd64"}, false, false},
		{"l'ordre est celui des nombres", "6.1.0-9-amd64", []string{"6.1.0-9-amd64", "6.1.0-10-amd64"}, false, true},
		{"Proxmox", "6.8.12-4-pve", []string{"6.8.12-4-pve", "6.8.12-9-pve"}, false, true},
		{"le plus récent de plusieurs", "6.1.0-25-amd64", []string{"6.1.0-27-amd64", "6.1.0-26-amd64", "6.1.0-25-amd64"}, false, true},
		{"aucun noyau installé lisible", "6.1.0-25-amd64", nil, false, false},
		{"le fichier seul est un indice", "6.1.0-25-amd64", []string{"6.1.0-25-amd64"}, true, true},
	}
	for _, c := range cases {
		paths := emptyPaths(t)
		write(t, paths.RunningKernel, c.running+"\n")
		for _, version := range c.installed {
			write(t, filepath.Join(paths.Boot, "vmlinuz-"+version), "")
		}
		if c.hint {
			write(t, paths.RebootRequired, "")
		}
		report := Read(context.Background(), (&fakeApt{output: recorded(t, "debian12.txt")}).run, paths)
		if report.RebootExpected() != c.want {
			t.Errorf("%s : tourne %q, installé %q, indice %v, attendu %v", c.name, report.KernelRunning, report.KernelInstalled, report.RebootHint, c.want)
		}
	}
}

func TestRead_KernelNamesFromTheMachineAreFiltered(t *testing.T) {
	paths := emptyPaths(t)
	write(t, paths.RunningKernel, "6.1.0 25\x1b[0m\n")
	write(t, filepath.Join(paths.Boot, "vmlinuz-9.9.9 evil"), "")
	report := Read(context.Background(), (&fakeApt{output: recorded(t, "debian12.txt")}).run, paths)
	if report.KernelRunning != "" || report.KernelInstalled != "" {
		t.Errorf("un nom hors forme voyage : %+v", report)
	}
}

func TestRead_ListsAgeIsTheNewestReleaseFile(t *testing.T) {
	paths := emptyPaths(t)
	old := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 8, 6, 30, 0, 0, time.UTC)
	files := map[string]time.Time{
		"deb.debian.org_debian_dists_bookworm_InRelease":          old,
		"deb.debian.org_debian_dists_bookworm_Release":            old,
		"security.debian.org_dists_bookworm-security_Release":     recent,
		"security.debian.org_dists_bookworm-security_Release.gpg": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		"lock": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
	}
	for name, moment := range files {
		path := filepath.Join(paths.Lists, name)
		write(t, path, "")
		if err := os.Chtimes(path, moment, moment); err != nil {
			t.Fatal(err)
		}
	}
	report := Read(context.Background(), (&fakeApt{output: recorded(t, "debian12.txt")}).run, paths)
	if report.ListsRefreshedAt != recent.Unix() {
		t.Errorf("listes du %d, attendu %d", report.ListsRefreshedAt, recent.Unix())
	}
	if empty := Read(context.Background(), (&fakeApt{output: recorded(t, "debian12.txt")}).run, emptyPaths(t)); empty.ListsRefreshedAt != 0 {
		t.Errorf("sans liste : %d", empty.ListsRefreshedAt)
	}
}

func TestReport_JSONKeys(t *testing.T) {
	report := Report{PackageManager: "apt", Pending: 14, Security: 3, KernelRunning: "6.1.0-25-amd64", KernelInstalled: "6.1.0-26-amd64", ListsRefreshedAt: 1762790400,
		Packages: []Package{{Name: "openssl", From: "3.0.14-1~deb12u2", To: "3.0.15-1~deb12u1", Security: true}}}
	got, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"package_manager":"apt","pending":14,"security":3,"kernel_running":"6.1.0-25-amd64","kernel_installed":"6.1.0-26-amd64","reboot_hint":false,"lists_refreshed_at":1762790400,"packages":[{"name":"openssl","from":"3.0.14-1~deb12u2","to":"3.0.15-1~deb12u1","security":true}]}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0-1", "1.0-2", -1},
		{"1.0~rc1", "1.0", -1},
		{"1:0.5", "2.0", 1},
		{"1.0+deb12u1", "1.0", 1},
		{"6.1.0-9-amd64", "6.1.0-10-amd64", -1},
		{"1.0-01", "1.0-1", 0},
		{"1.0a", "1.0+", -1},
	}
	for _, c := range cases {
		got := CompareVersions(c.a, c.b)
		if (got > 0) != (c.want > 0) || (got < 0) != (c.want < 0) {
			t.Errorf("CompareVersions(%q, %q) = %d, attendu le signe de %d", c.a, c.b, got, c.want)
		}
		if reverse := CompareVersions(c.b, c.a); (reverse > 0) != (c.want < 0) {
			t.Errorf("CompareVersions(%q, %q) = %d : pas antisymétrique", c.b, c.a, reverse)
		}
	}
}

// Sortie réelle d'Ubuntu 24.04 (podman) : gpgv ne vient que de noble-updates,
// il compte mais n'est pas de sécurité.
func TestR_E1_3_UbuntuUpdatesOnlyPackageIsNotSecurity(t *testing.T) {
	report := Parse(recorded(t, "ubuntu2404.txt"))
	for _, update := range report.Packages {
		if update.Name == "gpgv" && update.Security {
			t.Errorf("gpgv (noble-updates seul) compté de sécurité : %+v", update)
		}
		if update.Name == "libc6" && !update.Security {
			t.Errorf("libc6 (noble-security) non compté de sécurité : %+v", update)
		}
	}
}

func TestR_E1_5_ALineTooLongIsAFailureNotZeroUpdates(t *testing.T) {
	long := "Inst " + strings.Repeat("a", 1<<20+1) + "\n"
	output := []byte(long + "Inst libc6 [1.0-1] (1.0-2 Debian-Security:12/oldstable-security [amd64])\n")
	report := Parse(output)
	if !report.Failed || report.Reason != ReasonUnreadable || report.Pending != 0 || report.Security != 0 {
		t.Errorf("ligne de plus de 1 Mio : %+v", report)
	}
}

func TestParse_AForeignArchitecturePackageIsListed(t *testing.T) {
	report := Parse([]byte("Inst libc6:i386 [1.0-1] (1.0-2 Debian-Security:12/oldstable-security [i386])\n"))
	if report.Pending != 1 || len(report.Packages) != 1 || report.Packages[0].Name != "libc6:i386" {
		t.Errorf("libc6:i386 : %+v", report)
	}
}
