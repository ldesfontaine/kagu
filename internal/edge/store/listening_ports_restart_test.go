package store_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Le relevé survit à un redémarrage du serveur : le compte des relevés de
// suite reprend où il en était (R-E2-3).
func TestListeningPorts_SurviveARestart(t *testing.T) {
	ctx := context.Background()
	root, db := storetest.OpenWithStateDir(t)
	machines := machine.New(db, machine.NewSessions(), slog.New(slog.DiscardHandler))
	enrolled, _ := storetest.EnrollMachineWithKey(t, machines, "11111111-2222-4333-8444-555555555555", "vps")
	ssh := []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}
	if err := db.RecordListening(ctx, enrolled.ID, ssh, time.Time{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecordListening(ctx, enrolled.ID, ssh, time.Time{}, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	held, err := reopened.MachineListening(ctx, enrolled.ID)
	if err != nil || len(held) != 1 || held[0].SeenCount != 2 {
		t.Fatalf("après le redémarrage : %+v, %v", held, err)
	}
}
