package action_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// declareService écrit un service Compose sur la machine du banc : le run
// d'un déploiement s'y rattache.
func (b *bench) declareService(t *testing.T) directory.Service {
	t.Helper()
	created, err := directory.New(b.db, slog.New(slog.DiscardHandler)).CreateService(operator(), directory.ServiceDefinition{
		MachineID: machineID, Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud",
		Units: []directory.UnitDefinition{{Name: "app", Image: "nextcloud", Version: "29.0.4"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

// Un ordre qui vise un service s'y rattache : le run le garde, l'audit le
// dit, et la liste des runs le relit. Le run survit au service.
func TestSendForService_TheRunKeepsItsServiceAndTheAuditSaysIt(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy,docker.update")
	service := b.declareService(t)

	run, err := b.service.SendForService(operator(), action.ServiceOrder{
		MachineID: machineID, ServiceID: service.ID, Kind: agentwire.KindDockerDeploy,
		Params: json.RawMessage(`{"project":"nextcloud"}`), Secret: json.RawMessage(`{"env":"A=b"}`), SecretLabel: "env",
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.ServiceID != service.ID {
		t.Fatalf("run %+v", run)
	}
	if stored := b.runs(t); len(stored) != 1 || stored[0].ServiceID != service.ID {
		t.Fatalf("stored runs %+v", stored)
	}
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 10, ObjectKind: audit.ObjectAction})
	if err != nil || len(events) != 1 {
		t.Fatalf("events %v %v", events, err)
	}
	if details := events[0].Details; details["service_id"] != service.ID || details["env"] != "sent" || details["kind"] != "docker.deploy" {
		t.Fatalf("audit details %v", details)
	}

	if err := b.db.DeleteDeclaredService(context.Background(), service.ID); err != nil {
		t.Fatal(err)
	}
	if stored := b.runs(t); len(stored) != 1 || stored[0].ServiceID != "" {
		t.Fatalf("the run must survive its service, unlinked: %+v", stored)
	}
}

// Send ne rattache à aucun service.
func TestSend_LinksNoService(t *testing.T) {
	b := newBench(t)
	if _, err := b.service.Ping(operator(), machineID); err != nil {
		t.Fatal(err)
	}
	if runs := b.runs(t); len(runs) != 1 || runs[0].ServiceID != "" {
		t.Fatalf("runs %+v", runs)
	}
}

// lifeSpy garde ce que le composant passe à celui qui tient la vie des
// services.
type lifeSpy struct{ settled []string }

func (l *lifeSpy) SettleServiceLife(_ context.Context, run action.Run) error {
	l.settled = append(l.settled, run.ID+" "+run.ServiceID+" "+string(run.State)+" "+run.Reason)
	return nil
}

// R-D1-1, ARB-18 : chaque run fini qui vise ce service, rapporté par l'agent
// ou coupé par la boucle de fond, passe à celui qui tient sa vie, quel que
// soit son genre ; un ordre encore accepté, ou qui ne vise aucun service,
// non. Le genre et le résultat se jugent dans deploy (LifeAfter), seul.
func TestSettleServiceLife_HandsEveryFinishedServiceRunOver(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy,docker.update")
	lives := &lifeSpy{}
	b.service.SetServiceLives(lives)
	service := b.declareService(t)
	ctx := operator()
	send := func(kind agentwire.Kind) action.Run {
		t.Helper()
		b.now = b.now.Add(time.Minute)
		run, err := b.service.SendForService(ctx, action.ServiceOrder{MachineID: machineID, ServiceID: service.ID, Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	answer := func(run action.Run, state agentwire.ActionState, reason string) {
		t.Helper()
		report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: state, Reason: reason}}}
		if err := b.service.Record(context.Background(), machineID, report); err != nil {
			t.Fatal(err)
		}
	}

	succeeded := send(agentwire.KindDockerDeploy)
	answer(succeeded, agentwire.ActionSucceeded, "")
	missing := send(agentwire.KindDockerUpdate)
	answer(missing, agentwire.ActionRefused, agentwire.ReasonServiceDirMissing)
	cut := send(agentwire.KindDockerUpdate)
	answer(cut, agentwire.ActionAccepted, "")
	rollback := send(agentwire.KindDockerRollback)
	answer(rollback, agentwire.ActionSucceeded, "")
	ping, err := b.service.Ping(ctx, machineID)
	if err != nil {
		t.Fatal(err)
	}
	answer(ping, agentwire.ActionSucceeded, "")
	b.now = b.now.Add(action.MaxRunDuration + time.Minute)
	if err := b.service.Timeout(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		succeeded.ID + " " + service.ID + " succeeded ",
		missing.ID + " " + service.ID + " refused " + agentwire.ReasonServiceDirMissing,
		rollback.ID + " " + service.ID + " succeeded ",
		cut.ID + " " + service.ID + " failed " + action.ReasonTimeout,
	}
	if !slices.Equal(lives.settled, want) {
		t.Fatalf("settled %v, want %v", lives.settled, want)
	}
}

func TestRegistryRight_TheDockerOrdersHaveTheirOwnRight(t *testing.T) {
	for kind, want := range map[agentwire.Kind]string{
		agentwire.KindDockerDeploy: "docker.deploy",
		agentwire.KindDockerUpdate: "docker.update",
	} {
		if spec, ok := agentwire.SpecOf(kind); !ok || spec.Right != want {
			t.Errorf("%s: %q %t", kind, spec.Right, ok)
		}
	}
}
