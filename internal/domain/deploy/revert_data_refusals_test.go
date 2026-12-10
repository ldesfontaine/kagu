package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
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

// chainRuns rend, pour chaque run de déploiement, un premier maillon de
// sauvegarde d'avant qui porte son propre run.
type chainRuns struct{ Runs }

func (chainRuns) ChainStepsOfRun(_ context.Context, runID string) ([]action.LinkStep, error) {
	return []action.LinkStep{{Key: step.DeployBackupBefore, RunID: "backup-of-" + runID}}, nil
}

// recordingBackups refuse la demande dont Before est refusedBefore, ouvre les
// autres, et garde les demandes reçues.
type recordingBackups struct {
	Backups
	refusedBefore time.Time
	received      []restic.RestoreQuery
}

func (b *recordingBackups) RestorePointsBefore(_ context.Context, _ string, queries []restic.RestoreQuery) ([]restic.RestoreOutcome, error) {
	b.received = queries
	outcomes := make([]restic.RestoreOutcome, len(queries))
	for at, query := range queries {
		if query.Before.Equal(b.refusedBefore) {
			outcomes[at].Err = restic.ErrRestoreNoSnapshot
		}
	}
	return outcomes, nil
}

// R-VIE-10 : les rangs arrivent du plus haut au plus bas, comme l'API les
// passe ; chaque version reçoit le refus de sa propre demande, bâtie sur la
// version qui l'a remplacée.
func TestR_VIE_10_EachReleaseGetsTheRefusalOfItsOwnQuery(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	releases := []Release{
		{Number: 4, State: ReleaseActive, RequestedAt: at.Add(3 * time.Hour), RunID: "deploy-4"},
		{Number: 3, State: ReleaseSuperseded, RequestedAt: at.Add(2 * time.Hour), RunID: "deploy-3"},
		{Number: 2, State: ReleaseSuperseded, RequestedAt: at.Add(time.Hour), RunID: "deploy-2"},
		{Number: 1, State: ReleaseSuperseded, RequestedAt: at, RunID: "deploy-1"},
	}
	backups := &recordingBackups{refusedBefore: releases[2].RequestedAt} // la version 2 remplace la 1
	service := &Service{backups: backups, runs: chainRuns{}}

	got, err := service.RevertDataRefusals(context.Background(), "svc", releases, []int{4, 3, 2, 1})
	if err != nil {
		t.Fatal(err)
	}

	noPoint, _ := refusal.KeyOf(restic.ErrRestoreNoPoint)
	noSnapshot, _ := refusal.KeyOf(restic.ErrRestoreNoSnapshot)
	want := map[int]string{4: noPoint, 3: "", 2: "", 1: noSnapshot}
	for number, key := range want {
		if got[number] != key {
			t.Errorf("version %d : %q, il faut %q", number, got[number], key)
		}
	}
	// Demandes, dans l'ordre des rangs : 3 (remplacée par 4), 2 (par 3), 1 (par 2).
	wantQueries := []restic.RestoreQuery{
		{Before: releases[0].RequestedAt, BackupRunID: "backup-of-deploy-4"},
		{Before: releases[1].RequestedAt, BackupRunID: "backup-of-deploy-3"},
		{Before: releases[2].RequestedAt, BackupRunID: "backup-of-deploy-2"},
	}
	if len(backups.received) != len(wantQueries) {
		t.Fatalf("%d demandes, il en faut %d", len(backups.received), len(wantQueries))
	}
	for at, query := range wantQueries {
		if !backups.received[at].Before.Equal(query.Before) || backups.received[at].BackupRunID != query.BackupRunID {
			t.Errorf("demande %d : %+v, il faut %+v", at, backups.received[at], query)
		}
	}
}
