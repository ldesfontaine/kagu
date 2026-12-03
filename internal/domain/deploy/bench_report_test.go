package deploy_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// reportRun fait parler l'agent : le résultat d'un run, comme le signal le porte.
func reportRun(t *testing.T, actions *action.Service, machineID, runID string, state agentwire.ActionState, reason string) {
	t.Helper()
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: runID, State: state, Reason: reason}}}
	if err := actions.Record(context.Background(), machineID, report); err != nil {
		t.Fatal(err)
	}
}
