package restic

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// countingHistoryStore compte les lectures de l'historique des sauvegardes.
type countingHistoryStore struct {
	Store
	backups []Backup
	history map[string][]RunRecord
	reads   int
}

func (s *countingHistoryStore) ListResticBackups(context.Context) ([]Backup, error) {
	s.reads++
	return s.backups, nil
}

func (s *countingHistoryStore) ListRecentResticRuns(context.Context, int) (map[string][]RunRecord, error) {
	s.reads++
	return s.history, nil
}

func passAt(runID string, finished time.Time) RunRecord {
	return RunRecord{
		RunID: runID, FinishedAt: finished, State: StateSucceeded,
		Parts: []PartResult{{Kind: agentwire.ResticPartFolder, State: agentwire.ResticPartOK, SnapshotID: "snap-" + runID}},
	}
}

// R-VIE-10 : la liste des versions lit l'historique des sauvegardes une fois,
// quel que soit le nombre de versions, et chaque demande a sa réponse.
func TestR_VIE_10_TheHistoryOfBackupsIsReadOnceForAllTheReleases(t *testing.T) {
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store := &countingHistoryStore{
		backups: []Backup{{ID: "b1", ServiceID: "svc", Scope: agentwire.ResticScopeService}},
		history: map[string][]RunRecord{"b1": {passAt("late", noon.Add(2*time.Hour)), passAt("early", noon)}},
	}
	service := &Service{store: store}
	queries := []RestoreQuery{
		{Before: noon.Add(time.Hour)},
		{Before: noon.Add(3 * time.Hour)},
		{Before: noon.Add(-time.Hour)},
		{BackupRunID: "late"},
	}
	outcomes, err := service.RestorePointsBefore(context.Background(), "svc", queries)
	if err != nil {
		t.Fatal(err)
	}
	if store.reads != 2 {
		t.Errorf("%d lectures pour %d demandes : les sauvegardes et leur historique se lisent une fois chacun", store.reads, len(queries))
	}
	for at, wantRun := range []string{"early", "late", "", "late"} {
		got := outcomes[at]
		if wantRun == "" {
			if got.Err != ErrRestoreNoPoint {
				t.Errorf("demande %d : %v, il faut ErrRestoreNoPoint", at, got.Err)
			}
			continue
		}
		if got.Err != nil || got.Point.Pass.RunID != wantRun {
			t.Errorf("demande %d : %+v %v, il faut le passage %s", at, got.Point, got.Err, wantRun)
		}
	}
}
