package deploy_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// reportRun fait parler l'agent : le résultat d'un run, comme le signal le
// porte, et pour un déploiement l'empreinte tirée de chaque unité (nil :
// aucune).
func reportRun(t *testing.T, actions *action.Service, machineID, runID string, state agentwire.ActionState, reason string, digests agentwire.ImageDigests) {
	t.Helper()
	result := agentwire.ActionResult{RunID: runID, State: state, Reason: reason}
	if digests != nil {
		result.Deploy = &agentwire.DeployReport{ImageDigests: digests}
	}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{result}}
	if err := actions.Record(context.Background(), machineID, report); err != nil {
		t.Fatal(err)
	}
}
