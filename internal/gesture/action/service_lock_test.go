package action_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// serviceBusyKey : la clé du refus du verrou par service (T06-07), lue par
// refusal.KeyOf ; la sentinelle vit dans deploy.
const serviceBusyKey = "deploy.service_busy"

func (b *bench) sendTo(serviceID string, kind agentwire.Kind) (action.Run, error) {
	return b.service.SendForService(operator(), action.ServiceOrder{
		MachineID: machineID, ServiceID: serviceID, Kind: kind, Params: json.RawMessage(`{"project":"nextcloud"}`),
	})
}

func (b *bench) declareNamed(t *testing.T, name string) directory.Service {
	t.Helper()
	created, err := directory.New(b.db, slog.New(slog.DiscardHandler)).CreateService(operator(), directory.ServiceDefinition{
		MachineID: machineID, Name: name, Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: name,
		Units: []directory.UnitDefinition{{Name: "app", Image: name, Version: "1.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func (b *bench) orderEvents(t *testing.T) int {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 10, ObjectKind: audit.ObjectAction})
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// R-D1-6 : le second geste sur un service reçoit deploy.service_busy, et
// rien ne part : aucun run écrit, aucun ordre poussé, aucun ordre journalisé.
// Le verrou est celui de la base, pris dans la transaction qui écrit le run.
func TestR_D1_6_OneGestureAtATimePerServiceHeldByTheDatabase(t *testing.T) {
	t.Run("the second gesture sends nothing", func(t *testing.T) {
		b := newBenchReporting(t, "docker.deploy,docker.update")
		service := b.declareService(t)
		if _, err := b.sendTo(service.ID, agentwire.KindDockerDeploy); err != nil {
			t.Fatal(err)
		}

		run, err := b.sendTo(service.ID, agentwire.KindDockerUpdate)

		if key, ok := refusal.KeyOf(err); !ok || key != serviceBusyKey || !refusal.IsConflict(err) {
			t.Fatalf("got %v, want the conflict %s", err, serviceBusyKey)
		}
		if run.ID != "" || len(b.runs(t)) != 1 || len(b.pusher.sent) != 1 || b.orderEvents(t) != 1 {
			t.Fatalf("run %+v, runs %d, sent %d, journal %d", run, len(b.runs(t)), len(b.pusher.sent), b.orderEvents(t))
		}
	})

	t.Run("an undelivered order frees the lock at once", func(t *testing.T) {
		b := newBenchReporting(t, "docker.deploy,docker.update")
		service := b.declareService(t)
		b.pusher.refuse = action.ErrMachineOffline
		if run, err := b.sendTo(service.ID, agentwire.KindDockerDeploy); err != nil || run.State != action.StateFailed {
			t.Fatalf("undelivered: %+v %v", run, err)
		}
		b.pusher.refuse = nil
		if _, err := b.sendTo(service.ID, agentwire.KindDockerDeploy); err != nil {
			t.Fatalf("after an undelivered order: %v", err)
		}
	})

	t.Run("an expired order frees the lock", func(t *testing.T) {
		b := newBenchReporting(t, "docker.deploy,docker.update")
		service := b.declareService(t)
		if _, err := b.sendTo(service.ID, agentwire.KindDockerDeploy); err != nil {
			t.Fatal(err)
		}
		b.now = b.now.Add(action.OrderLifetime + time.Second)
		if err := b.service.Expire(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := b.sendTo(service.ID, agentwire.KindDockerDeploy); err != nil {
			t.Fatalf("after the expiry: %v", err)
		}
	})

	t.Run("the veto and the orders for the machine are never held", func(t *testing.T) {
		b := newBenchReporting(t, "docker.deploy,docker.update")
		service := b.declareService(t)
		if _, err := b.sendTo(service.ID, agentwire.KindDockerUpdate); err != nil {
			t.Fatal(err)
		}
		if _, err := b.sendTo(service.ID, agentwire.KindDockerRollback); err != nil {
			t.Fatalf("docker.rollback held by the lock: %v", err)
		}
		if _, err := b.service.Ping(operator(), machineID); err != nil {
			t.Fatalf("agent.ping held by the lock: %v", err)
		}
	})
}

// R-VIE-5 : deux services d'une machine ont chacun leur run ouvert.
func TestR_VIE_5_TwoServicesOfOneMachineMoveTogether(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy,docker.update")
	blog, wiki := b.declareNamed(t, "blog"), b.declareNamed(t, "wiki")

	if _, err := b.sendTo(blog.ID, agentwire.KindDockerDeploy); err != nil {
		t.Fatal(err)
	}
	if _, err := b.sendTo(wiki.ID, agentwire.KindDockerDeploy); err != nil {
		t.Fatalf("the second service waits for the first: %v", err)
	}
	if states := b.states(t); len(states) != 2 {
		t.Fatalf("runs %v", states)
	}
}
