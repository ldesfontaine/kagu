package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// countingBackups compte les appels qui lisent l'historique des sauvegardes.
type countingBackups struct {
	Backups
	calls int
}

func (b *countingBackups) RestorePointsBefore(_ context.Context, _ string, queries []restic.RestoreQuery) ([]restic.RestoreOutcome, error) {
	b.calls++
	outcomes := make([]restic.RestoreOutcome, len(queries))
	for at := range outcomes {
		outcomes[at].Err = restic.ErrRestoreNoPoint
	}
	return outcomes, nil
}

// R-VIE-10 : les refus de toutes les versions se jugent sur une seule lecture
// de l'historique ; la dernière version, que rien n'a remplacée, refuse sans lecture.
func TestR_VIE_10_TheRefusalsOfAllTheReleasesCostOneRead(t *testing.T) {
	backups := &countingBackups{}
	service := &Service{backups: backups}
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	releases := []Release{ // le rang le plus haut d'abord
		{Number: 4, State: ReleaseActive, RequestedAt: at.Add(3 * time.Hour)},
		{Number: 3, State: ReleaseSuperseded, RequestedAt: at.Add(2 * time.Hour)},
		{Number: 2, State: ReleaseSuperseded, RequestedAt: at.Add(time.Hour)},
		{Number: 1, State: ReleaseSuperseded, RequestedAt: at},
	}
	got, err := service.RevertDataRefusals(context.Background(), "svc", releases, []int{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if backups.calls != 1 {
		t.Errorf("%d lectures pour 4 versions, il en faut une", backups.calls)
	}
	noPoint, _ := refusal.KeyOf(restic.ErrRestoreNoPoint)
	for number := 1; number <= 4; number++ {
		if got[number] != noPoint {
			t.Errorf("version %d : %q, il faut %q", number, got[number], noPoint)
		}
	}
}
