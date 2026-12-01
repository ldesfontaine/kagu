package alert_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
)

// L'alerte backup_failed (R-E3-7) : un échec de sauvegarde, une alerte par objet.
const (
	kindBackupFailed    = alert.Kind("backup_failed")
	findingBackupFailed = restic.FindingKind("backup_failed")
)

func failedFinding(objectID, name string) restic.Finding {
	return restic.Finding{Kind: findingBackupFailed, ObjectID: objectID, ObjectName: name, MachineID: remoteID, Reason: "restic_failed"}
}

// R-E3-7 : le type est au catalogue (donc mutable, filtrable, traduit).
func TestR_E3_7_BackupFailedIsAnAlertKind(t *testing.T) {
	if !slices.Contains(alert.Kinds(), kindBackupFailed) {
		t.Fatal("backup_failed n'est pas dans alert.Kinds()")
	}
}

// R-E3-7 : un échec de sauvegarde ouvre son alerte ; une autre sauvegarde en
// échec en ouvre une autre (« une alerte par échec », une par objet) ; elle
// s'attache à la machine source ; une sauvegarde qui réussit à nouveau la
// reprend.
func TestR_E3_7_AFailedBackupOpensOneAlertPerBackupAndResolvesWithTheSuccess(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.enrollRemote(t)

	f.BackupsJudged(ctx, []restic.Finding{failedFinding("restic:b1", "nextcloud"), failedFinding("restic:b2", "ghost")})
	for _, objectID := range []string{"restic:b1", "restic:b2"} {
		opened, err := f.db.GetOpenAlert(ctx, kindBackupFailed, alert.ObjectBackup, objectID)
		if err != nil {
			t.Fatalf("%s : pas d'alerte backup_failed : %v", objectID, err)
		}
		if opened.MachineID != remoteID || opened.Details.Reason != "restic_failed" {
			t.Errorf("%s : l'alerte ne dit pas sa machine ni sa raison : %+v", objectID, opened)
		}
	}

	// b2 réussit : son constat ne revient plus, son alerte est reprise ; b1
	// reste ouverte.
	f.BackupsJudged(ctx, []restic.Finding{failedFinding("restic:b1", "nextcloud")})
	if _, err := f.db.GetOpenAlert(ctx, kindBackupFailed, alert.ObjectBackup, "restic:b2"); err == nil {
		t.Error("b2 a réussi depuis : son alerte backup_failed reste ouverte")
	}
	if _, err := f.db.GetOpenAlert(ctx, kindBackupFailed, alert.ObjectBackup, "restic:b1"); err != nil {
		t.Errorf("b1 échoue toujours : son alerte a disparu : %v", err)
	}
	f.BackupsJudged(ctx, nil)
	if got := f.kinds(t); got != "" {
		t.Fatalf("rien n'échoue plus, alertes ouvertes : %q", got)
	}
}
