package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func capturedAt(at int64, unit string) agentwire.LogCaptureOf {
	return agentwire.LogCaptureOf{ServiceID: "svc_1", LogCapture: agentwire.LogCapture{
		Unit: unit, Reason: agentwire.CaptureExited, CapturedAt: at, Lines: []string{"boom", "bang"}, Masking: agentwire.CaptureMaskingEnv,
	}}
}

func logCaptureBench(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	insertBareMachine(t, db, "m1", "vps-1")
	insertBareMachine(t, db, "m2", "vps-2")
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_1', 'm1', 'nextcloud', 'application', 'container', 'operator', 1, 1)`)
	return db
}

// Cinq captures par unité : la sixième emporte la plus ancienne, sans toucher
// l'unité d'à côté.
func TestLogCaptures_KeepFivePerUnit(t *testing.T) {
	db := logCaptureBench(t)
	ctx := context.Background()
	for at := int64(1); at <= 7; at++ {
		if err := db.InsertLogCaptures(ctx, "m1", []agentwire.LogCaptureOf{capturedAt(at, "app"), capturedAt(at, "db")}); err != nil {
			t.Fatal(err)
		}
	}
	for _, unit := range []string{"app", "db"} {
		if got := count(t, db, `SELECT COUNT(*) FROM service_log_captures WHERE unit = ?`, unit); got != agentwire.MaxCapturesPerUnit {
			t.Errorf("%s: %d captures, want %d", unit, got, agentwire.MaxCapturesPerUnit)
		}
		if oldest := count(t, db, `SELECT MIN(captured_at) FROM service_log_captures WHERE unit = ?`, unit); oldest != 3 {
			t.Errorf("%s: the oldest kept is %d, want 3", unit, oldest)
		}
	}
}

// Le service d'une autre machine, ou un service qui n'existe plus : rien
// n'est écrit, rien n'échoue.
func TestLogCaptures_NeverForAnotherMachinesOrAMissingService(t *testing.T) {
	db := logCaptureBench(t)
	ctx := context.Background()
	if err := db.InsertLogCaptures(ctx, "m2", []agentwire.LogCaptureOf{capturedAt(1, "app")}); err != nil {
		t.Fatal(err)
	}
	missing := capturedAt(1, "app")
	missing.ServiceID = "svc_gone"
	if err := db.InsertLogCaptures(ctx, "m1", []agentwire.LogCaptureOf{missing}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_log_captures`); got != 0 {
		t.Fatalf("%d captures written for a service that is not the machine's", got)
	}
}

// 30 jours, et la purge du service les emporte (ON DELETE CASCADE).
func TestLogCaptures_ArePurgedByAgeAndWithTheirService(t *testing.T) {
	db := logCaptureBench(t)
	ctx := context.Background()
	now := time.Unix(2_000_000_000, 0)
	old := capturedAt(now.Add(-agentwire.LogCaptureRetention-time.Hour).Unix(), "app")
	fresh := capturedAt(now.Unix(), "db")
	if err := db.InsertLogCaptures(ctx, "m1", []agentwire.LogCaptureOf{old, fresh}); err != nil {
		t.Fatal(err)
	}
	if err := db.PurgeLogCaptures(ctx, now.Add(-agentwire.LogCaptureRetention)); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_log_captures`); got != 1 {
		t.Fatalf("%d captures after the age purge, want 1", got)
	}
	exec(t, db, `DELETE FROM declared_services WHERE id = 'svc_1'`)
	if got := count(t, db, `SELECT COUNT(*) FROM service_log_captures`); got != 0 {
		t.Fatalf("%d captures left after the service was purged", got)
	}
}

func TestLogCaptures_TheSchemaRefusesWhatTheProtocolRefuses(t *testing.T) {
	db := logCaptureBench(t)
	for name, query := range map[string]string{
		"reason":  `INSERT INTO service_log_captures (service_id, machine_id, unit, reason, captured_at, lines, masking) VALUES ('svc_1', 'm1', 'app', 'boom', 1, 'x', 'env')`,
		"masking": `INSERT INTO service_log_captures (service_id, machine_id, unit, reason, captured_at, lines, masking) VALUES ('svc_1', 'm1', 'app', 'exited', 1, 'x', 'none')`,
		"size":    fmt.Sprintf(`INSERT INTO service_log_captures (service_id, machine_id, unit, reason, captured_at, lines, masking) VALUES ('svc_1', 'm1', 'app', 'exited', 1, '%0*d', 'env')`, 8193, 0),
	} {
		if _, err := db.sql.Exec(query); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Le résultat d'un run qui échoue porte ses captures : elles sont écrites avec
// lui, sous le service du run, et pas pour un run sans service.
func TestApplyRunResult_WritesTheCapturesUnderTheRunsService(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_1', ?, 'nextcloud', 'application', 'container', 'operator', 1, 1)`, found.ID)
	at := time.Unix(1_800_000_000, 0)
	withService := pendingRun("r1", found, at)
	withService.ServiceID = "svc_1"
	withoutService := pendingRun("r2", found, at)
	for _, run := range []action.Run{withService, withoutService} {
		if _, err := db.InsertRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	captured := []agentwire.LogCapture{{
		Unit: "app", Reason: agentwire.CaptureDeployFailed, CapturedAt: at.Unix(), Lines: []string{"boom", "[.env]"},
		Truncated: true, Masking: agentwire.CaptureMaskingPartial,
	}}
	for _, id := range []string{"r1", "r2"} {
		result := action.Result{RunID: id, State: action.StateFailed, Reason: agentwire.ReasonComposeFailed, LogCaptures: captured}
		if _, changed, err := db.ApplyRunResult(ctx, found.ID, result, at); err != nil || !changed {
			t.Fatalf("%s: %v %v", id, changed, err)
		}
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_log_captures`); got != 1 {
		t.Fatalf("%d captures, want one: the run without a service has none", got)
	}
	if got := text(t, db, `SELECT service_id || '|' || machine_id || '|' || unit || '|' || reason || '|' || lines || '|' || truncated || '|' || masking FROM service_log_captures`); got != "svc_1|"+found.ID+"|app|deploy_failed|boom\n[.env]|1|env_partial" {
		t.Fatalf("row %q", got)
	}
}

// R-G1-4 (part « marqué ») : la ligne écrite d'une capture filtrée porte
// stripped = 1 ; une capture propre, 0.
func TestR_G1_4_StoredCaptureKeepsTheStrippedMarker(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_1', ?, 'nextcloud', 'application', 'container', 'operator', 1, 1)`, found.ID)
	capture := func(unit string, stripped bool) agentwire.LogCaptureOf {
		return agentwire.LogCaptureOf{ServiceID: "svc_1", LogCapture: agentwire.LogCapture{
			Unit: unit, Reason: agentwire.CaptureExited, CapturedAt: 1, Lines: []string{"ab"},
			Masking: agentwire.CaptureMaskingEnv, Stripped: stripped,
		}}
	}
	if err := db.InsertLogCaptures(ctx, found.ID, []agentwire.LogCaptureOf{capture("dirty", true), capture("clean", false)}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT stripped FROM service_log_captures WHERE unit = 'dirty'`); got != 1 {
		t.Fatalf("dirty: stripped = %d, want 1", got)
	}
	if got := count(t, db, `SELECT stripped FROM service_log_captures WHERE unit = 'clean'`); got != 0 {
		t.Fatalf("clean: stripped = %d, want 0", got)
	}
}
