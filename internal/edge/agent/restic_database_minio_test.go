package agent

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// listSnapshotFiles joue `restic ls <instantané>` : les fichiers que
// l'instantané contient, l'oracle de R-E3-2 pour la base.
func listSnapshotFiles(t *testing.T, resticBinary string, s3 minioFixture, password, snapshot string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), resticBinary, "-r", "s3:"+s3.Endpoint+"/"+s3.Bucket+"/"+minioRepoPath, "ls", snapshot, "--no-cache")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "AWS_ACCESS_KEY_ID=" + s3.User, "AWS_SECRET_ACCESS_KEY=" + s3.Password, "RESTIC_PASSWORD=" + password}
	output, err := command.Output()
	if err != nil {
		t.Fatalf("restic ls : %v", err)
	}
	return string(output)
}

// Critère 1 d'E3, partie base (R-E3-2, R-SAUV-2), avec le vrai restic et un
// vrai MinIO : l'archive que l'agent de la machine Kagu a reçue pour la nuit
// est dans l'instantané du dépôt de CETTE machine, que `restic snapshots` montre
// avec le mot de passe dérivé de son identifiant (« kagu/restic/local »).
// Comme celui des services, ce test saute sans les binaires en local et
// échoue en CI (lookTool) : il ne se tient pas en sautant (ARB-44).
func TestR_E3_2_OnMinIO_TheSnapshotHoldsTheArchiveOfTheNight(t *testing.T) {
	for name, held := range map[string][]agentpolicy.Capability{
		"observe": nil,
		"manage":  {{Name: agentpolicy.CapabilityResticProduce}, {Name: agentpolicy.CapabilityResticDocker}},
	} {
		t.Run(name, func(t *testing.T) { snapshotHoldsTheArchive(t, held) })
	}
}

// snapshotHoldsTheArchive joue la nuit sous le jeu dit par held : l'archive reçue
// est dans l'instantané du dépôt de la machine Kagu.
func snapshotHoldsTheArchive(t *testing.T, held []agentpolicy.Capability) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	s3 := startMinIO(t)
	derived, err := hkdf.Key(sha256.New, []byte("0123456789abcdef0123456789abcdef"), nil, "kagu/restic/local", 32)
	if err != nil {
		t.Fatal(err)
	}
	password := base64.RawURLEncoding.EncodeToString(derived)

	b := newResticBench(t)
	b.holdDatabaseRights(t, held...)
	b.runner.restic.source.runner = execResticRunner{}
	b.runner.checks.findRestic = func() (string, error) { return resticBinary, nil }
	night := agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC))
	b.putReceivedArchive(t, night)

	expectResult(t, b.play(t, minioProvisionOrder(s3, password)), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, databaseBackupOrder()), agentwire.ActionSucceeded, "")

	snapshots := listSnapshots(t, resticBinary, s3, password)
	if len(snapshots) != 1 {
		t.Fatalf("%d instantané(s), il en faut un", len(snapshots))
	}
	if files := listSnapshotFiles(t, resticBinary, s3, password, snapshots[0].ID); !strings.Contains(files, night) {
		t.Errorf("l'instantané ne contient pas l'archive de la nuit %s :\n%s", night, files)
	}

	// Une seconde nuit : la nouvelle archive s'ajoute, l'ancienne n'est pas
	// effacée par la sauvegarde (c'est backup.prune qui élague le dossier).
	next := agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC))
	b.putReceivedArchive(t, next)
	expectResult(t, b.play(t, databaseBackupOrder()), agentwire.ActionSucceeded, "")
	latest := listSnapshots(t, resticBinary, s3, password)
	files := listSnapshotFiles(t, resticBinary, s3, password, latest[len(latest)-1].ID)
	if !strings.Contains(files, night) || !strings.Contains(files, next) {
		t.Errorf("le second instantané ne porte pas les deux archives :\n%s", files)
	}
}
