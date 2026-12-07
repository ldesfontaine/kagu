package sftpaccess_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess/sftptest"
)

func TestNewKeyGivesAnEd25519PairWhosePublicLineHasNoPrivatePart(t *testing.T) {
	private, public, err := sftpaccess.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(public, "ssh-ed25519 AAAA") || strings.ContainsAny(public, "\n ") && strings.Count(public, " ") != 1 {
		t.Errorf("la ligne publique n'a pas la forme attendue : %q", public)
	}
	if !strings.Contains(string(private), "PRIVATE KEY") || strings.Contains(public, "PRIVATE") {
		t.Error("la clé privée n'est pas au format attendu, ou la ligne publique la mentionne")
	}
	other, otherPublic, err := sftpaccess.NewKey()
	if err != nil || string(other) == string(private) || otherPublic == public {
		t.Errorf("deux tirages donnent la même paire : %v", err)
	}
}

// jails pose deux dossiers de comptes sous une même racine : chacun est la racine de son compte.
func jails(t *testing.T) (a, b string) {
	t.Helper()
	root := t.TempDir()
	a, b = filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, dir := range []string{filepath.Join(a, "kagu", "vps-a"), filepath.Join(b, "kagu", "vps-b")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

func TestDialPinsTheHostAndTheKeyAndOpenDirStaysInTheJail(t *testing.T) {
	ctx := context.Background()
	server := sftptest.Start(t)
	jailA, jailB := jails(t)
	privateA, publicA, _ := sftpaccess.NewKey()
	_, publicB, _ := sftpaccess.NewKey()
	server.AddAccount(t, "compte-a", publicA, jailA)
	server.AddAccount(t, "compte-b", publicB, jailB)

	seen, err := sftpaccess.ScanHostKey(ctx, server.Addr)
	if err != nil || sftpaccess.Fingerprint(seen) != sftpaccess.Fingerprint(server.HostKey()) {
		t.Fatalf("l'empreinte vue n'est pas celle de l'hôte : %v", err)
	}
	client, err := sftpaccess.Dial(ctx, server.Addr, "compte-a", privateA, seen)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	statuses, err := client.OpenDir([]string{"kagu/vps-a", "kagu/vps-b", "../b/kagu/vps-b"})
	if err != nil {
		t.Fatal(err)
	}
	want := []sftpaccess.ListStatus{sftpaccess.ListAllowed, sftpaccess.ListMissing, sftpaccess.ListDenied}
	for index := range want {
		if statuses[index] != want[index] {
			t.Errorf("chemin %d : statut %d, attendu %d", index, statuses[index], want[index])
		}
	}

	// Un compte qui connaît une clé qui n'est pas la sienne est refusé.
	if _, err := sftpaccess.Dial(ctx, server.Addr, "compte-b", privateA, seen); !errors.Is(err, sftpaccess.ErrKeyRefused) {
		t.Errorf("la clé d'un autre compte : %v", err)
	}
	// Un hôte qui présente une autre clé que celle épinglée est refusé avant l'authentification.
	server.RotateHostKey(t)
	if _, err := sftpaccess.Dial(ctx, server.Addr, "compte-a", privateA, seen); !errors.Is(err, sftpaccess.ErrHostKeyChanged) {
		t.Errorf("un hôte qui change de clé : %v", err)
	}
}

func TestKnownHostsLineKeepsOnlyThePinnedKeyAndItsPort(t *testing.T) {
	server := sftptest.Start(t)
	line := sftpaccess.KnownHostsLine(server.Addr, server.HostKey())
	if !strings.HasPrefix(line, "[127.0.0.1]:") {
		t.Errorf("l'hôte à port non standard s'écrit entre crochets : %q", line)
	}
	key, err := sftpaccess.ParseKnownHosts([]byte(line))
	if err != nil || sftpaccess.Fingerprint(key) != sftpaccess.Fingerprint(server.HostKey()) {
		t.Errorf("la ligne ne rend pas la clé épinglée : %v", err)
	}
	if line := sftpaccess.KnownHostsLine("sftp.example.org", server.HostKey()); strings.Contains(line, "[") {
		t.Errorf("le port 22 ne s'écrit pas : %q", line)
	}
}
