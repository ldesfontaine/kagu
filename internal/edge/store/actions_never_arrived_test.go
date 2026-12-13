package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// D8 §5 : un ordre qui n'arrive jamais (expiré avant la prise, ou parti sans
// être livré) finit sa version en échec et remet les images d'avant, version
// et empreinte, dans la même transaction. Un ordre qui réussit les garde.
func TestR_D8_5_AnOrderThatNeverArrivedPutsTheImagesBack(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	oldDigest := "sha256:" + strings.Repeat("a", 64)
	newDigest := "sha256:" + strings.Repeat("b", 64)

	// L'état d'avant a tourné (version active 29.0.4) ; la montée écrit 29.0.5
	// et sa nouvelle empreinte, partie sous le même run.
	setup := func(t *testing.T) (*DB, directory.Service, func(version, digest string) action.ReleaseDraft) {
		t.Helper()
		db := openTestDB(t)
		found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
		if err != nil {
			t.Fatal(err)
		}
		service := declareOneUnit(t, db, found.ID, "web")
		unitID := service.Units[0].ID
		if err := db.SetUnitImage(ctx, container.UnitImage{UnitID: unitID, Version: "29.0.4", Digest: oldDigest}, at); err != nil {
			t.Fatal(err)
		}
		draftOf := func(version, digest string) action.ReleaseDraft {
			read, err := db.GetDeclaredService(ctx, service.ID)
			if err != nil {
				t.Fatal(err)
			}
			read.Units[0].Version, read.Units[0].Digest = version, digest
			snapshot, err := deploy.SnapshotOf(read.Definition(), nil)
			if err != nil {
				t.Fatal(err)
			}
			draft := action.ReleaseDraft{Snapshot: snapshot, Actor: audit.Operator("lucas")}
			if version != "29.0.4" || digest != oldDigest {
				draft.Images = []container.UnitImage{{UnitID: unitID, Version: version, Digest: digest}}
			}
			return draft
		}
		first := serviceRun("run-before", found, service.ID, agentwire.KindDockerUpdate, at)
		if _, err := db.InsertServiceRun(ctx, first, draftOf("29.0.4", oldDigest)); err != nil {
			t.Fatal(err)
		}
		if err := db.SetRunState(ctx, first.ID, action.StateSucceeded, "", at); err != nil {
			t.Fatal(err)
		}
		return db, service, draftOf
	}
	send := func(t *testing.T, db *DB, service directory.Service, draft action.ReleaseDraft) {
		t.Helper()
		found, err := db.GetMachine(ctx, service.MachineID)
		if err != nil {
			t.Fatal(err)
		}
		run := serviceRun("run-tried", found, service.ID, agentwire.KindDockerUpdate, at.Add(time.Minute))
		if _, err := db.InsertServiceRun(ctx, run, draft); err != nil {
			t.Fatal(err)
		}
		if err := db.SetRunState(ctx, run.ID, action.StateSent, "", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	unitOf := func(t *testing.T, db *DB, service directory.Service) directory.Unit {
		t.Helper()
		read, err := db.GetDeclaredService(ctx, service.ID)
		if err != nil {
			t.Fatal(err)
		}
		return read.Units[0]
	}
	releaseState := func(t *testing.T, db *DB, service directory.Service) deploy.ReleaseState {
		t.Helper()
		release, err := db.GetServiceRelease(ctx, service.ID, 2)
		if err != nil {
			t.Fatal(err)
		}
		return release.State
	}

	t.Run("an order left sent that expires", func(t *testing.T) {
		db, service, draftOf := setup(t)
		send(t, db, service, draftOf("29.0.5", newDigest))
		if unit := unitOf(t, db, service); unit.Version != "29.0.5" || unit.Digest != newDigest {
			t.Fatalf("the order did not write its image: %q %q", unit.Version, unit.Digest)
		}
		if _, err := db.ExpireRuns(ctx, at.Add(2*action.OrderLifetime)); err != nil {
			t.Fatal(err)
		}
		if releaseState(t, db, service) != deploy.ReleaseFailed {
			t.Fatal("the release is not failed")
		}
		if unit := unitOf(t, db, service); unit.Version != "29.0.4" || unit.Digest != oldDigest {
			t.Fatalf("unit %q %q: the images of before did not come back", unit.Version, unit.Digest)
		}
	})

	t.Run("a new digest under the same tag goes back too", func(t *testing.T) {
		db, service, draftOf := setup(t)
		send(t, db, service, draftOf("29.0.4", newDigest))
		if _, err := db.ExpireRuns(ctx, at.Add(2*action.OrderLifetime)); err != nil {
			t.Fatal(err)
		}
		if unit := unitOf(t, db, service); unit.Version != "29.0.4" || unit.Digest != oldDigest {
			t.Fatalf("unit %q %q", unit.Version, unit.Digest)
		}
	})

	t.Run("an order that is never delivered", func(t *testing.T) {
		db, service, draftOf := setup(t)
		send(t, db, service, draftOf("29.0.5", newDigest))
		if err := db.SetRunState(ctx, "run-tried", action.StateFailed, action.ReasonUndelivered, at.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if unit := unitOf(t, db, service); unit.Version != "29.0.4" || unit.Digest != oldDigest {
			t.Fatalf("unit %q %q", unit.Version, unit.Digest)
		}
	})

	t.Run("an order the agent finished is not put back", func(t *testing.T) {
		db, service, draftOf := setup(t)
		send(t, db, service, draftOf("29.0.5", newDigest))
		if err := db.SetRunState(ctx, "run-tried", action.StateSucceeded, "", at.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if unit := unitOf(t, db, service); unit.Version != "29.0.5" || unit.Digest != newDigest {
			t.Fatalf("unit %q %q: a good run was undone", unit.Version, unit.Digest)
		}
	})
}
