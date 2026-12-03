package action_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func resticBackupOf(t *testing.T, scope string) json.RawMessage {
	t.Helper()
	params := agentwire.ResticBackupParams{Target: agentwire.ExternalRepoFor("0123456789abcdef"), Scope: scope}
	if scope == agentwire.ResticScopeService {
		params.Service = "ghost"
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// ARB-69, R-B2-8 : la portée « database » vaut restic.backup@3 ; un agent qui
// l'annonce au numéro 2 reçoit le refus « Mettre à jour l'agent » avant l'envoi,
// sans run, sans ordre signé, et non un bad_order de l'agent.
func TestR_B2_8_ADatabaseBackupIsRefusedBeforeSendingToAnAgentAtRevisionTwo(t *testing.T) {
	b := newBenchReporting(t, "observe,restic.produce")
	announced := "agent.ping@1,restic.backup@2"
	if err := b.machines.NoteOrderKinds(context.Background(), b.agentID, announced); err != nil {
		t.Fatal(err)
	}
	_, err := b.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeDatabase))
	if key, _ := refusal.KeyOf(err); !errors.Is(err, action.ErrAgentOutdated) || key != "action.agent_outdated" {
		t.Fatalf("restic.backup@2: %v (key %q)", err, key)
	}
	if runs := b.runs(t); len(runs) != 0 || len(b.pusher.sent) != 0 {
		t.Fatalf("a refused order left a trace: %d runs, %d sent", len(runs), len(b.pusher.sent))
	}
	if err := b.machines.NoteOrderKinds(context.Background(), b.agentID, "agent.ping@1,restic.backup@3"); err != nil {
		t.Fatal(err)
	}
	if run, err := b.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeDatabase)); err != nil || run.State != action.StateSent {
		t.Fatalf("restic.backup@3: %+v %v", run, err)
	}
}

// ARB-69, R-SAUV-2 : le serveur pré-juge la portée avec son droit. Un agent
// « Observer » de la machine Kagu (restic.database, sans restic.produce)
// reçoit la sauvegarde de la base et se la voit refuser pour un service ; sans
// l'un ni l'autre, rien ne part.
func TestR_SAUV_2_TheServerPrejudgesTheDatabaseScopeWithItsOwnRight(t *testing.T) {
	observe := newBenchReporting(t, "observe,restic.database")
	if _, err := observe.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeDatabase)); err != nil {
		t.Errorf("database scope with restic.database: %v", err)
	}
	if _, err := observe.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeService)); !errors.Is(err, action.ErrRightMissing) {
		t.Errorf("service scope with restic.database only: %v", err)
	}
	manage := newBenchReporting(t, "observe,restic.produce")
	if _, err := manage.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeDatabase)); err != nil {
		t.Errorf("database scope with restic.produce (covers restic.database): %v", err)
	}
	none := newBenchReporting(t, "observe")
	if _, err := none.service.Send(operator(), machineID, agentwire.KindResticBackup, resticBackupOf(t, agentwire.ResticScopeDatabase)); !errors.Is(err, action.ErrRightMissing) {
		t.Errorf("database scope with neither: %v", err)
	}
	if len(none.pusher.sent) != 0 {
		t.Errorf("%d orders left without the right", len(none.pusher.sent))
	}
}
