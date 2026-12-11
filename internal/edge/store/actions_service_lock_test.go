package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func serviceRun(id string, found machine.Machine, serviceID string, kind agentwire.Kind, at time.Time) action.Run {
	run := pendingRun(id, found, at)
	run.Kind, run.ServiceID = kind, serviceID
	return run
}

func isServiceBusy(err error) bool {
	return errors.Is(err, deploy.ErrServiceBusy)
}

func openRunsOf(t *testing.T, db *DB, serviceID string) int {
	t.Helper()
	return count(t, db, `SELECT COUNT(*) FROM action_runs WHERE service_id = ? AND state IN ('queued', 'sent', 'accepted')`, serviceID)
}

// R-D1-6 : un seul geste à la fois par service, tenu par la base. L'index
// unique est pris dans la transaction qui écrit le run : deux écritures
// simultanées n'en laissent passer qu'une, et la seconde ne prend pas de rang.
func TestR_D1_6_OneGestureAtATimePerServiceHeldByTheDatabase(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)

	t.Run("two simultaneous gestures write one run", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")

		const racers = 8
		var start, done sync.WaitGroup
		start.Add(1)
		errs := make([]error, racers)
		for index := range racers {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				id := "race-" + string(rune('a'+index))
				_, errs[index] = db.InsertRun(ctx, serviceRun(id, found, service.ID, agentwire.KindDockerDeploy, at))
			}()
		}
		start.Done()
		done.Wait()

		written, busy := 0, 0
		for index, err := range errs {
			switch {
			case err == nil:
				written++
			case isServiceBusy(err):
				busy++
				if !refusal.IsConflict(err) {
					t.Errorf("racer %d: the busy refusal is a conflict (409): %v", index, err)
				}
			default:
				t.Errorf("racer %d: %v, want nil or %s", index, err, deploy.ErrServiceBusy)
			}
		}
		if written != 1 || busy != racers-1 {
			t.Fatalf("written %d, busy %d, want 1 and %d", written, busy, racers-1)
		}
		if got := openRunsOf(t, db, service.ID); got != 1 {
			t.Fatalf("open runs of the service: %d", got)
		}
		// Un refus annule toute la transaction : le rang pris d'abord est rendu.
		next, err := db.InsertRun(ctx, pendingRun("after", found, at))
		if err != nil || next.Seq != 2 {
			t.Fatalf("a refused gesture took a seq: %+v %v", next, err)
		}
	})

	t.Run("the refusal says nothing of the database", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("first", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		_, err = db.InsertRun(ctx, serviceRun("second", found, service.ID, agentwire.KindDockerUpdate, at))
		if !isServiceBusy(err) {
			t.Fatalf("got %v, want %s", err, deploy.ErrServiceBusy)
		}
		for _, leaked := range []string{"UNIQUE", "constraint", "action_runs", "sqlite"} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("the refusal shows %q: %v", leaked, err)
			}
		}
	})

	t.Run("every open state holds the lock, every end frees it", func(t *testing.T) {
		for _, state := range action.States() {
			db := openTestDB(t)
			found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
			if err != nil {
				t.Fatal(err)
			}
			service := declareOneUnit(t, db, found.ID, "web")
			if _, err := db.InsertRun(ctx, serviceRun("first", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
				t.Fatal(err)
			}
			if err := db.SetRunState(ctx, "first", state, "", time.Time{}); err != nil {
				t.Fatal(err)
			}
			_, err = db.InsertRun(ctx, serviceRun("second", found, service.ID, agentwire.KindDockerUpdate, at.Add(time.Minute)))
			if state.IsFinished() && err != nil {
				t.Errorf("%s: a finished run still holds the lock: %v", state, err)
			}
			if !state.IsFinished() && !isServiceBusy(err) {
				t.Errorf("%s: an open run does not hold the lock: %v", state, err)
			}
		}
	})

	t.Run("an accepted run that times out frees the lock", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("stuck", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		if err := db.SetRunState(ctx, "stuck", action.StateAccepted, "", time.Time{}); err != nil {
			t.Fatal(err)
		}
		now := at.Add(action.MaxRunDuration + time.Minute)
		if _, err := db.InsertRun(ctx, serviceRun("too-early", found, service.ID, agentwire.KindDockerUpdate, now)); !isServiceBusy(err) {
			t.Fatalf("before the timeout: %v", err)
		}
		if _, err := db.TimeoutRuns(ctx, now.Add(-action.MaxRunDuration), now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertRun(ctx, serviceRun("after", found, service.ID, agentwire.KindDockerUpdate, now)); err != nil {
			t.Fatalf("after the timeout: %v", err)
		}
	})

	t.Run("a run that expires before its agent takes it frees the lock", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("lost", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		now := at.Add(action.OrderLifetime + time.Second)
		if _, err := db.ExpireRuns(ctx, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertRun(ctx, serviceRun("after", found, service.ID, agentwire.KindDockerDeploy, now)); err != nil {
			t.Fatalf("after the expiry: %v", err)
		}
	})

	t.Run("the veto is never held", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("update", found, service.ID, agentwire.KindDockerUpdate, at)); err != nil {
			t.Fatal(err)
		}
		if err := db.SetRunState(ctx, "update", action.StateAccepted, "", time.Time{}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"veto-1", "veto-2"} {
			if _, err := db.InsertRun(ctx, serviceRun(id, found, service.ID, agentwire.KindDockerRollback, at)); err != nil {
				t.Fatalf("%s: docker.rollback held by the lock: %v", id, err)
			}
		}
	})

	t.Run("an order for the machine is never held", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("deploy", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"ping-1", "ping-2"} {
			if _, err := db.InsertRun(ctx, pendingRun(id, found, at)); err != nil {
				t.Fatalf("%s: an order without service held by the lock: %v", id, err)
			}
		}
	})

	t.Run("a revoked agent is still refused as such", func(t *testing.T) {
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		if _, err := db.InsertRun(ctx, serviceRun("open", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RevokeAgent(ctx, found.ID, at); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertRun(ctx, serviceRun("late", found, service.ID, agentwire.KindDockerDeploy, at)); !errors.Is(err, machine.ErrNoAgent) {
			t.Fatalf("revoked agent: %v, want machine.ErrNoAgent", err)
		}
	})
}

// R-VIE-5 : deux services différents d'une machine avancent en même temps,
// chacun avec son run ouvert.
func TestR_VIE_5_TwoServicesOfOneMachineMoveTogether(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	web, wiki := declareOneUnit(t, db, found.ID, "web"), declareOneUnit(t, db, found.ID, "wiki")

	if _, err := db.InsertRun(ctx, serviceRun("web-deploy", found, web.ID, agentwire.KindDockerDeploy, at)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRunState(ctx, "web-deploy", action.StateAccepted, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, serviceRun("wiki-deploy", found, wiki.ID, agentwire.KindDockerDeploy, at)); err != nil {
		t.Fatalf("the second service waits for the first: %v", err)
	}
	if openRunsOf(t, db, web.ID) != 1 || openRunsOf(t, db, wiki.ID) != 1 {
		t.Fatalf("open runs: web %d, wiki %d", openRunsOf(t, db, web.ID), openRunsOf(t, db, wiki.ID))
	}
}

// R-D2-2 : les images d'un ordre s'écrivent avec son run et sa version, dans
// la même transaction : un refus du verrou, ou une unité disparue, n'écrit ni
// le run, ni la version, ni l'image.
func TestR_D2_2_TheImagesAreWrittenWithTheRunOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	digest := "sha256:" + strings.Repeat("a", 64)
	setup := func(t *testing.T) (*DB, machine.Machine, directory.Service) {
		t.Helper()
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		return db, found, declareOneUnit(t, db, found.ID, "web")
	}
	draft := func(unitID string) action.ReleaseDraft {
		return action.ReleaseDraft{
			Snapshot: []byte(`{}`), Actor: audit.Operator("lucas"),
			Images: []container.UnitImage{{UnitID: unitID, Version: "29.0.5", Digest: digest}},
		}
	}
	unitOf := func(t *testing.T, db *DB, serviceID string) directory.Unit {
		t.Helper()
		read, err := db.GetDeclaredService(ctx, serviceID)
		if err != nil {
			t.Fatal(err)
		}
		return read.Units[0]
	}

	t.Run("run, version and image together", func(t *testing.T) {
		db, found, service := setup(t)
		if _, err := db.InsertServiceRun(ctx, serviceRun("run-a", found, service.ID, agentwire.KindDockerUpdate, at), draft(service.Units[0].ID)); err != nil {
			t.Fatal(err)
		}
		unit := unitOf(t, db, service.ID)
		if unit.Version != "29.0.5" || unit.Digest != digest {
			t.Fatalf("image %q %q", unit.Version, unit.Digest)
		}
		if count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ? AND state = 'pending'`, service.ID) != 1 {
			t.Fatal("the pending release is missing")
		}
	})

	t.Run("a service already busy keeps its images", func(t *testing.T) {
		db, found, service := setup(t)
		if _, err := db.InsertRun(ctx, serviceRun("run-open", found, service.ID, agentwire.KindDockerDeploy, at)); err != nil {
			t.Fatal(err)
		}
		_, err := db.InsertServiceRun(ctx, serviceRun("run-b", found, service.ID, agentwire.KindDockerUpdate, at), draft(service.Units[0].ID))
		if !isServiceBusy(err) {
			t.Fatalf("got %v", err)
		}
		if unit := unitOf(t, db, service.ID); unit.Version != "" || unit.Digest != "" {
			t.Fatalf("the refused run wrote the image: %q %q", unit.Version, unit.Digest)
		}
	})

	t.Run("a unit that is gone writes nothing", func(t *testing.T) {
		db, found, service := setup(t)
		_, err := db.InsertServiceRun(ctx, serviceRun("run-c", found, service.ID, agentwire.KindDockerUpdate, at), draft("unit_gone"))
		if !errors.Is(err, directory.ErrUnitNotFound) {
			t.Fatalf("got %v", err)
		}
		if count(t, db, `SELECT COUNT(*) FROM action_runs WHERE id = 'run-c'`) != 0 ||
			count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ?`, service.ID) != 0 {
			t.Fatal("the run or its release was written")
		}
	})
}
