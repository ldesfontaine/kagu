package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
)

// Le plus bas libre d'une machine sur une fenêtre, lu dans le brut.
// LowestFreeMemory rend resource.ErrNoSample quand aucun échantillon n'est plus
// récent que `since`.

const gib = int64(1) << 30

// memorySample : un échantillon dont le libre est exactement `free`.
func memorySample(at time.Time, total, free int64) sampler.Reading {
	return sampler.Reading{SampledAt: at, CPUCores: 1, MemTotal: total, MemUsed: total - free}
}

// R-D6-9 : « le plus bas libre sur 24 h » se lit dans le brut, jamais dans
// l'étage horaire, qui ne garde que des moyennes. Un creux de dix secondes à
// 0,5 Gio libre, dans une heure qui en moyenne a 7 Gio libres, doit ressortir
// même après l'agrégation de l'heure.
func TestR_D6_9_TheLowestFreeIsReadInTheRawSamplesNotTheHourlyAverages(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	hour := now.Add(-5 * time.Hour).Truncate(time.Hour)

	readings := []sampler.Reading{
		memorySample(hour.Add(10*time.Second), 8*gib, 7*gib),
		memorySample(hour.Add(20*time.Second), 8*gib, 512<<20),
		memorySample(hour.Add(30*time.Second), 8*gib, 7*gib),
		memorySample(hour.Add(40*time.Second), 8*gib, 7*gib),
	}
	if err := db.InsertSamples(ctx, machine.LocalID, readings); err != nil {
		t.Fatal(err)
	}
	if err := db.RollupHourly(ctx, hour, hour.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	hours, err := db.ListRollups(ctx, machine.LocalID, resource.GranularityHour, hour, hour.Add(time.Hour))
	if err != nil || len(hours) != 1 {
		t.Fatalf("heures = %+v (%v)", hours, err)
	}
	if average := hours[0].MemTotal - hours[0].MemUsed; average < 4*gib {
		t.Fatalf("le banc est faux : la moyenne horaire (%d libres) ne cache pas le creux", average)
	}

	free, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if free != 512<<20 {
		t.Fatalf("le plus bas libre = %d, want %d (le creux du brut)", free, int64(512<<20))
	}
}

// Le libre se calcule échantillon par échantillon (total − utilisé), puis on
// prend le plus bas : MIN(total) − MAX(utilisé) donnerait 2 Gio ici, et ce
// n'est le libre d'aucun échantillon.
func TestR_D6_9_TheLowestFreeIsTheLowestOfEachSampleNotMinTotalMinusMaxUsed(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	readings := []sampler.Reading{
		memorySample(now.Add(-3*time.Hour), 8*gib, 6*gib),
		memorySample(now.Add(-2*time.Hour), 4*gib, 3*gib),
	}
	if err := db.InsertSamples(ctx, machine.LocalID, readings); err != nil {
		t.Fatal(err)
	}
	free, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour))
	if err != nil || free != 3*gib {
		t.Fatalf("le plus bas libre = %d (%v), want %d", free, err, 3*gib)
	}
}

// La fenêtre est de 24 h : un creux d'il y a 30 h (le brut garde 48 h) ne
// compte pas ; un échantillon juste dans la fenêtre compte.
func TestR_D6_9_TheWindowIsTwentyFourHoursEvenThoughRawKeepsFortyEight(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	readings := []sampler.Reading{
		memorySample(now.Add(-30*time.Hour), 8*gib, 100<<20),
		memorySample(since.Add(-time.Second), 8*gib, 200<<20),
		memorySample(since, 8*gib, 3*gib),
		memorySample(now.Add(-time.Hour), 8*gib, 5*gib),
	}
	if err := db.InsertSamples(ctx, machine.LocalID, readings); err != nil {
		t.Fatal(err)
	}
	free, err := reader.LowestFreeMemory(ctx, machine.LocalID, since)
	if err != nil || free != 3*gib {
		t.Fatalf("le plus bas libre = %d (%v), want %d (ni 100 Mio ni 200 Mio : hors fenêtre)", free, err, 3*gib)
	}
}

// Jamais des zéros : sans échantillon dans la fenêtre, l'erreur est
// resource.ErrNoSample, pas un libre de 0 (qui dirait « rouge »).
func TestR_D6_9_NoSampleInTheWindowIsErrNoSampleNeverZero(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	if free, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour)); !errors.Is(err, resource.ErrNoSample) {
		t.Fatalf("machine sans échantillon : %d, %v, want ErrNoSample", free, err)
	}
	old := []sampler.Reading{memorySample(now.Add(-30*time.Hour), 8*gib, gib)}
	if err := db.InsertSamples(ctx, machine.LocalID, old); err != nil {
		t.Fatal(err)
	}
	if free, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour)); !errors.Is(err, resource.ErrNoSample) {
		t.Fatalf("échantillon hors fenêtre seulement : %d, %v, want ErrNoSample", free, err)
	}
}

// Une machine ne lit que ses échantillons.
func TestR_D6_9_TheLowestFreeOfAMachineIgnoresTheOthers(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('pi', 'pi', 1)`)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := db.InsertSamples(ctx, machine.LocalID, []sampler.Reading{memorySample(now.Add(-time.Hour), 8*gib, 6*gib)}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSamples(ctx, "pi", []sampler.Reading{memorySample(now.Add(-time.Hour), 2*gib, 100<<20)}); err != nil {
		t.Fatal(err)
	}
	free, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour))
	if err != nil || free != 6*gib {
		t.Fatalf("le plus bas libre = %d (%v), want %d", free, err, 6*gib)
	}
}

// Une lecture ne change rien en base : la requête est un SELECT.
func TestR_D6_9_ReadingTheLowestFreeWritesNothing(t *testing.T) {
	db := openTestDB(t)
	reader := db
	ctx := context.Background()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, 'kagu', 1)`, machine.LocalID)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := db.InsertSamples(ctx, machine.LocalID, []sampler.Reading{memorySample(now.Add(-time.Hour), 8*gib, 6*gib)}); err != nil {
		t.Fatal(err)
	}
	before := count(t, db, `SELECT COUNT(*) FROM machine_samples`)
	for range 3 {
		if _, err := reader.LowestFreeMemory(ctx, machine.LocalID, now.Add(-24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if after := count(t, db, `SELECT COUNT(*) FROM machine_samples`); after != before {
		t.Fatalf("machine_samples : %d lignes, %d après la lecture", before, after)
	}
}
