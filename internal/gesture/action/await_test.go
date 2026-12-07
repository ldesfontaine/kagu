package action_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// readNamesOrder est l'ordre de lecture que la page « Prendre en main »
// envoie : sans service, sous le droit de docker.deploy.
func readNamesOrder() action.ServiceOrder {
	return action.ServiceOrder{
		MachineID: machineID, Kind: agentwire.KindDockerEnvNames,
		Params: []byte(`{"container_id":"abc123"}`),
	}
}

// reportNames rapporte, au nom de l'agent, la fin d'un run avec les noms lus ;
// il sert aussi depuis une goroutine, d'où t.Error.
func reportNames(t *testing.T, b *bench, runID string, names ...string) {
	t.Helper()
	result := agentwire.ActionResult{RunID: runID, State: agentwire.ActionSucceeded, EnvNames: names}
	if err := b.service.Record(context.Background(), machineID, agentwire.ActionReport{Results: []agentwire.ActionResult{result}}); err != nil {
		t.Error(err)
	}
}

// pendingRunID rend le run envoyé qui attend son résultat.
func pendingRunID(t *testing.T, b *bench) string {
	t.Helper()
	for _, run := range b.runs(t) {
		if !run.State.IsFinished() {
			return run.ID
		}
	}
	t.Fatal("no pending run")
	return ""
}

type awaitOutcome struct {
	result action.Result
	err    error
}

// Le résultat que l'agent rapporte va à la requête qui attend, noms compris.
func TestSendAndAwait_TheAgentResultGoesToTheWaitingRequest(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy")
	sent := make(chan struct{})
	b.service.SetCommander(commanderFunc(func(string, agentwire.Command) error {
		close(sent)
		return nil
	}))
	done := make(chan awaitOutcome, 1)
	go func() {
		result, err := b.service.SendAndAwait(context.Background(), readNamesOrder(), waitBound)
		done <- awaitOutcome{result, err}
	}()
	select {
	case <-sent:
	case <-time.After(waitBound):
		t.Fatal("the order was never sent")
	}
	reportNames(t, b, pendingRunID(t, b), "DB_HOST", "DB_PASSWORD")
	got := <-done
	if got.err != nil || got.result.State != action.StateSucceeded {
		t.Fatalf("await: %+v %v", got.result, got.err)
	}
	if len(got.result.EnvNames) != 2 || got.result.EnvNames[0] != "DB_HOST" || got.result.EnvNames[1] != "DB_PASSWORD" {
		t.Fatalf("env names %v", got.result.EnvNames)
	}
	if got.result.RunID == "" {
		t.Fatal("the result carries no run id")
	}
}

// Un résultat plus rapide que la fin de l'envoi n'est pas perdu : le verrou
// tenu de l'envoi à l'ouverture du créneau le fait attendre.
func TestSendAndAwait_AResultFasterThanTheEndOfTheSendIsNotLost(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy")
	// L'agent répond depuis son propre flux, pendant que l'envoi se termine.
	b.service.SetCommander(commanderFunc(func(string, agentwire.Command) error {
		runID := pendingRunID(t, b)
		go reportNames(t, b, runID, "APP_KEY")
		return nil
	}))
	result, err := b.service.SendAndAwait(context.Background(), readNamesOrder(), waitBound)
	if err != nil || result.State != action.StateSucceeded || len(result.EnvNames) != 1 || result.EnvNames[0] != "APP_KEY" {
		t.Fatalf("await: %+v %v", result, err)
	}
}

// Sans résultat à temps, l'attente rend ErrAwaitTimeout ; le créneau est
// repris, un rapport tardif ne bloque ni ne panique.
func TestSendAndAwait_ATimeoutIsErrAwaitTimeoutAndALateResultIsHarmless(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy")
	_, err := b.service.SendAndAwait(context.Background(), readNamesOrder(), time.Millisecond)
	if !errors.Is(err, action.ErrAwaitTimeout) {
		t.Fatalf("err %v", err)
	}
	reportNames(t, b, pendingRunID(t, b), "LATE")
}

// Un contexte coupé coupe l'attente.
func TestSendAndAwait_TheContextStopsTheWait(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy")
	ctx, cancel := context.WithCancel(context.Background())
	b.service.SetCommander(commanderFunc(func(string, agentwire.Command) error {
		cancel()
		return nil
	}))
	if _, err := b.service.SendAndAwait(ctx, readNamesOrder(), waitBound); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

// Un run fini avant la fin de l'envoi (l'ordre n'a pas pu partir) se rend tel
// quel, sans attendre ni délai.
func TestSendAndAwait_ARunFinishedBeforeTheEndOfTheSendIsReturnedAsItIs(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy")
	b.service.SetCommander(commanderFunc(func(string, agentwire.Command) error { return errors.New("stream closed") }))
	started := time.Now()
	result, err := b.service.SendAndAwait(context.Background(), readNamesOrder(), waitBound)
	if err != nil {
		t.Fatalf("err %v", err)
	}
	if result.State != action.StateFailed || result.Reason != action.ReasonUndelivered || result.RunID == "" || len(result.EnvNames) != 0 {
		t.Fatalf("result %+v", result)
	}
	if time.Since(started) > waitBound/2 {
		t.Fatal("waited for a run that was already finished")
	}
}

// commanderFunc tient la place du flux : ce que l'agent reçoit, le test le voit.
type commanderFunc func(machineID string, command agentwire.Command) error

func (f commanderFunc) Command(machineID string, command agentwire.Command) error {
	return f(machineID, command)
}
