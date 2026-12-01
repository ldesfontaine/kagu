package deploy_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// lockingSender tient le verrou comme la base le tiendra (index
// action_runs_service_busy) : un run ouvert par service, docker.rollback
// jamais tenu. Il garde ce qui est parti, sous verrou : les gestes du banc
// partent en même temps.
type lockingSender struct {
	mutex sync.Mutex
	open  map[string]bool
	sent  []action.ServiceOrder
}

func (l *lockingSender) SendForService(_ context.Context, order action.ServiceOrder) (action.Run, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	held := order.Kind != agentwire.KindDockerRollback
	if held && l.open[order.ServiceID] {
		return action.Run{}, deploy.ErrServiceBusy
	}
	if l.open == nil {
		l.open = map[string]bool{}
	}
	if held {
		l.open[order.ServiceID] = true
	}
	l.sent = append(l.sent, order)
	return action.Run{ID: "run-" + order.ServiceID, Kind: order.Kind, ServiceID: order.ServiceID, MachineID: order.MachineID, State: action.StateSent}, nil
}

// deployedBench : nextcloud est déployé (sa vie est running), l'agent a ses
// droits et annonce docker.deploy@2 ; sender tient le verrou.
func deployedBench(service directory.Service, sender *lockingSender) *deploy.Service {
	service.Life = directory.LifeRunning
	machines := &fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	machines.status.Agent.ServiceRollbackVersion = 1
	return deploy.New(fakeServices{service: service}, &fakeDeclarations{}, machines, &fakeRuns{last: succeededRun()}, &world{}, sender, slog.New(slog.DiscardHandler))
}

// R-D1-6 : un seul geste à la fois par service, tenu par la base. Le
// composant ne juge pas le verrou lui-même : il passe le refus de la base,
// avec sa clé, et rien d'autre ne part.
func TestR_D1_6_OneGestureAtATimePerServiceHeldByTheDatabase(t *testing.T) {
	t.Run("the refusal carries its key and is a conflict", func(t *testing.T) {
		if key, ok := refusal.KeyOf(deploy.ErrServiceBusy); !ok || key != "deploy.service_busy" {
			t.Fatalf("key %q %v", key, ok)
		}
		if !refusal.IsConflict(deploy.ErrServiceBusy) {
			t.Fatal("deploy.service_busy is a conflict (409)")
		}
	})

	t.Run("two simultaneous redeploys send one order", func(t *testing.T) {
		sender := &lockingSender{}
		service := deployedBench(nextcloud(), sender)
		var start, done sync.WaitGroup
		start.Add(1)
		errs := make([]error, 2)
		for index := range errs {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				_, errs[index] = service.Redeploy(context.Background(), serviceID, nil)
			}()
		}
		start.Done()
		done.Wait()

		busy := 0
		for _, err := range errs {
			if errors.Is(err, deploy.ErrServiceBusy) {
				busy++
			} else if err != nil {
				t.Fatalf("got %v", err)
			}
		}
		if busy != 1 || len(sender.sent) != 1 {
			t.Fatalf("busy %d, sent %d: want one refusal and one order", busy, len(sender.sent))
		}
	})

	t.Run("a deploy while the first is in progress is refused", func(t *testing.T) {
		sender := &lockingSender{}
		service := deploy.New(fakeServices{service: wordpress()}, &fakeDeclarations{}, fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}, fakeRuns{}, nil, sender, slog.New(slog.DiscardHandler))

		if _, err := service.Deploy(context.Background(), serviceID, nil); err != nil {
			t.Fatal(err)
		}
		run, err := service.Deploy(context.Background(), serviceID, nil)
		if !errors.Is(err, deploy.ErrServiceBusy) || run.ID != "" {
			t.Fatalf("second deploy: %+v %v", run, err)
		}
		if len(sender.sent) != 1 {
			t.Fatalf("sent %d orders", len(sender.sent))
		}
	})

	// Le veto du serveur (une sonde liée échoue pendant la fenêtre) part même
	// quand la montée tient le verrou.
	t.Run("the veto is never held", func(t *testing.T) {
		sender := &lockingSender{}
		service := deployedBench(nextcloud(), sender)
		if _, err := service.Redeploy(context.Background(), serviceID, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := service.RollBack(context.Background(), serviceID); err != nil {
			t.Fatalf("docker.rollback held by the lock: %v", err)
		}
	})
}

// Une montée refusée par le verrou n'est pas gardée « en attente » : aucun
// ordre n'est parti, l'agent ne juge rien. La version écrite avant l'envoi
// reste, comme pour un envoi qui échoue (Upgrade).
func TestR_D1_6_ABusyUpgradeKeepsNoPendingUpdate(t *testing.T) {
	service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) { w.sendErr = deploy.ErrServiceBusy })

	run, err := service.Upgrade(context.Background(), dbUnitID, "16.5")

	if !errors.Is(err, deploy.ErrServiceBusy) || run.ID != "" {
		t.Fatalf("got %+v %v", run, err)
	}
	if len(w.updates) != 0 {
		t.Fatalf("a busy upgrade is kept as pending: %+v", w.updates)
	}
}

// R-VIE-5 : deux services différents d'une machine avancent en même temps.
// Le jugement de santé d'un service ne bloque pas la montée d'un autre : le
// verrou est par service, plus par machine.
func TestR_VIE_5_TwoServicesOfOneMachineMoveTogether(t *testing.T) {
	t.Run("two services each have their run", func(t *testing.T) {
		sender := &lockingSender{}
		other := nextcloud()
		other.ID, other.Name, other.ComposeProject, other.Folder = "svc_00000000000000b2", "wiki", "wiki", "wiki"
		for index := range other.Units {
			other.Units[index].ServiceID = other.ID
		}
		first, second := deployedBench(nextcloud(), sender), deployedBench(other, sender)

		if _, err := first.Redeploy(context.Background(), serviceID, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := second.Redeploy(context.Background(), other.ID, nil); err != nil {
			t.Fatalf("the second service waits for the first: %v", err)
		}
		if len(sender.sent) != 2 {
			t.Fatalf("sent %d orders", len(sender.sent))
		}
	})

	t.Run("an update judged on another service does not hold this one", func(t *testing.T) {
		service, _ := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) {
			w.updates = map[string]deploy.ServiceUpdate{"run0": {RunID: "run0", ServiceID: "svc_00000000000000b2", MachineID: "m1", State: deploy.UpdatePending}}
		})

		run, err := service.Upgrade(context.Background(), dbUnitID, "16.5")

		if err != nil || run.Kind != agentwire.KindDockerUpdate {
			t.Fatalf("got %+v %v: the machine lock still holds an agent that announces docker.deploy@2", run, err)
		}
	})
}
