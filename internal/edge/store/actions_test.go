package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func pendingRun(id string, found machine.Machine, at time.Time) action.Run {
	return action.Run{
		ID: id, Kind: agentwire.KindAgentPing, MachineID: found.ID, MachineName: found.Name, AgentID: found.Agent.ID,
		State: action.StateQueued, NotAfter: at.Add(action.OrderLifetime), RequestedBy: "operator:lucas", RequestedAt: at,
	}
}

// Le rang croît par agent et ne recule pas quand les runs sont purgés ; un
// agent révoqué n'en reçoit plus.
func TestInsertRun_TakesTheNextSeqOfTheAgentEvenAfterAPurge(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	first, err := db.InsertRun(ctx, pendingRun("r1", found, at))
	if err != nil || first.Seq != 1 {
		t.Fatalf("first %+v %v", first, err)
	}
	if err := db.PurgeRuns(ctx, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	second, err := db.InsertRun(ctx, pendingRun("r2", found, at.Add(2*time.Hour)))
	if err != nil || second.Seq != 2 {
		t.Fatalf("after the purge %+v %v", second, err)
	}
	if _, err := db.RevokeAgent(ctx, found.ID, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, pendingRun("r3", found, at)); !errors.Is(err, machine.ErrNoAgent) {
		t.Fatalf("revoked agent: %v", err)
	}
}

// La sortie s'ajoute à la suite, bornée par run, et part avec lui ; le run
// survit à sa machine, détaché.
func TestRunLogs_AreBoundedAndFollowTheirRun(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	if _, err := db.InsertRun(ctx, pendingRun("r1", found, at)); err != nil {
		t.Fatal(err)
	}
	lines := make([]action.LogLine, agentwire.MaxOutputLines-1)
	for index := range lines {
		lines[index] = action.LogLine{Stream: "stdout", Line: "x"}
	}
	accepted := action.Result{RunID: "r1", State: action.StateAccepted, Output: lines}
	if _, changed, err := db.ApplyRunResult(ctx, found.ID, accepted, at); err != nil || !changed {
		t.Fatalf("accepted: %v %v", changed, err)
	}
	done := action.Result{RunID: "r1", State: action.StateSucceeded, Output: lines[:3]}
	if _, changed, err := db.ApplyRunResult(ctx, found.ID, done, at); err != nil || !changed {
		t.Fatalf("succeeded: %v %v", changed, err)
	}
	runs, err := db.ListActionRuns(ctx, action.Query{Limit: 10})
	if err != nil || len(runs) != 1 || len(runs[0].Output) != agentwire.MaxOutputLines || runs[0].FinishedAt.IsZero() {
		t.Fatalf("runs %+v %v", runs, err)
	}
	// Un autre rapport de l'autre machine ne touche pas ce run.
	if _, changed, err := db.ApplyRunResult(ctx, "autre", action.Result{RunID: "r1", State: action.StateFailed}, at); err != nil || changed {
		t.Fatalf("another machine: %v %v", changed, err)
	}

	if err := db.DeleteMachine(ctx, found.ID); err != nil {
		t.Fatal(err)
	}
	runs, err = db.ListActionRuns(ctx, action.Query{Limit: 10})
	if err != nil || len(runs) != 1 || runs[0].MachineID != "" || runs[0].AgentID != "" || runs[0].MachineName != found.Name {
		t.Fatalf("after the machine left %+v %v", runs, err)
	}
	if err := db.PurgeRuns(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if left := count(t, db, `SELECT COUNT(*) FROM run_logs`); left != 0 {
		t.Fatalf("%d run logs left after the purge", left)
	}
}

// Les étapes d'un run vivent sous run:<id> sans clé étrangère : un run fini
// n'en reçoit plus, et la purge des runs efface les siennes, pas celles d'un
// autre sujet ni d'un run gardé.
func TestGestureSteps_FollowTheirRunAndNothingElse(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	for _, run := range []action.Run{pendingRun("old", found, at), pendingRun("kept", found, at.Add(time.Hour))} {
		if _, err := db.InsertRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	done := []step.Step{{Key: "step.a", State: step.StateDone, At: at}}
	for _, id := range []string{"old", "kept"} {
		if _, changed, err := db.ApplyRunResult(ctx, found.ID, action.Result{RunID: id, State: action.StateSucceeded, Steps: done}, at); err != nil || !changed {
			t.Fatalf("%s: %v %v", id, changed, err)
		}
	}
	late := action.Result{RunID: "old", State: action.StateSucceeded, Steps: []step.Step{{Key: "step.late", State: step.StateDone, At: at}}}
	if _, changed, err := db.ApplyRunResult(ctx, found.ID, late, at); err != nil || changed {
		t.Fatalf("a finished run took steps: %v %v", changed, err)
	}
	if _, err := db.sql.ExecContext(ctx, `
		INSERT INTO gesture_steps (subject, position, key, state, at) VALUES ('enrollment:old', 0, 'step.enroll.system', 'done', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.PurgeRuns(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT subject || '/' || key FROM gesture_steps ORDER BY subject`)
	if err != nil {
		t.Fatal(err)
	}
	subjects, err := collect(rows, scanString)
	if err != nil || !slices.Equal(subjects, []string{"enrollment:old/step.enroll.system", "run:kept/step.a"}) {
		t.Fatalf("after the purge %v %v", subjects, err)
	}
}

// L'étape d'un maillon remplace celle de même clé, à sa place, avec son run
// dans run_id et un détail vide ; un sujet d'enchaînement qui ressemble à
// celui d'un run n'écrit pas dans son parcours.
func TestChainSteps_ReplaceByKeyUnderTheirOwnSubject(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	for _, link := range []action.LinkStep{
		{Key: "step.a", State: step.StateRunning, At: at},
		{Key: "step.b", State: step.StateRunning, RunID: "run-b", At: at},
		{Key: "step.a", State: step.StateDone, RunID: "run-a", At: at.Add(time.Minute)},
	} {
		if err := db.SetChainStep(ctx, "run:x", link); err != nil {
			t.Fatal(err)
		}
	}
	written, err := db.ChainSteps(ctx, "run:x")
	if err != nil || len(written) != 2 || written[0].Key != "step.a" || written[0].State != step.StateDone || written[0].RunID != "run-a" || written[1].RunID != "run-b" {
		t.Fatalf("chain steps: %+v %v", written, err)
	}
	if got, err := readSteps(ctx, db.sql, runSubject("x")); err != nil || len(got) != 0 {
		t.Fatalf("the run took the chain steps: %+v %v", got, err)
	}
	if got, err := readSteps(ctx, db.sql, chainSubject("run:x")); err != nil || len(got) != 2 || got[0].Detail != "" {
		t.Fatalf("the run went into the detail: %+v %v", got, err)
	}
	if err := db.SetChainStep(ctx, "fresh", action.LinkStep{Key: "step.a", State: step.StateRunning, At: at}); err != nil {
		t.Fatal(err)
	}
	var unsent int
	if err := db.sql.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM gesture_steps WHERE subject = 'chain:fresh' AND run_id IS NULL`).Scan(&unsent); err != nil || unsent != 1 {
		t.Fatalf("an unknown run is not NULL: %d %v", unsent, err)
	}
}

// Un enchaînement part entier avec la purge des runs quand sa dernière étape
// est d'avant la borne ; un plus récent reste entier, même avec une étape
// ancienne ; les étapes d'un run gardé ne bougent pas.
func TestPurgeRuns_TakesWholeChainsPastTheRetention(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	day := 24 * time.Hour
	writes := map[string][]action.LinkStep{
		"old": {
			{Key: "step.a", State: step.StateDone, RunID: "r1", At: now.Add(-95 * day)},
			{Key: "step.b", State: step.StateDone, RunID: "r2", At: now.Add(-91 * day)},
		},
		"recent": {
			{Key: "step.a", State: step.StateDone, RunID: "r3", At: now.Add(-95 * day)},
			{Key: "step.b", State: step.StateDone, RunID: "r4", At: now.Add(-89 * day)},
		},
	}
	for subject, links := range writes {
		for _, link := range links {
			if err := db.SetChainStep(ctx, subject, link); err != nil {
				t.Fatal(err)
			}
		}
	}
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRun(ctx, pendingRun("kept", found, now)); err != nil {
		t.Fatal(err)
	}
	done := action.Result{RunID: "kept", State: action.StateSucceeded, Steps: []step.Step{{Key: "step.a", State: step.StateDone, At: now.Add(-95 * day)}}}
	if _, changed, err := db.ApplyRunResult(ctx, found.ID, done, now); err != nil || !changed {
		t.Fatalf("kept: %v %v", changed, err)
	}
	if err := db.PurgeRuns(ctx, now.Add(-90*day)); err != nil {
		t.Fatal(err)
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT subject || '/' || key FROM gesture_steps ORDER BY subject, position`)
	if err != nil {
		t.Fatal(err)
	}
	subjects, err := collect(rows, scanString)
	if err != nil || !slices.Equal(subjects, []string{"chain:recent/step.a", "chain:recent/step.b", "run:kept/step.a"}) {
		t.Fatalf("after the purge %v %v", subjects, err)
	}
}

// Seul un ordre accepté depuis longtemps échoue en timeout ; un ordre
// récent, un ordre qui attend encore son agent et un ordre fini ne bougent
// pas, et la machine touchée est rendue.
func TestTimeoutRuns_OnlyAcceptedAndOld(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	for index, id := range []string{"old-accepted", "recent-accepted", "old-sent", "old-done"} {
		requested := at
		if id == "recent-accepted" {
			requested = at.Add(2 * time.Hour)
		}
		if _, err := db.InsertRun(ctx, pendingRun(id, found, requested)); err != nil {
			t.Fatalf("%d: %v", index, err)
		}
	}
	for id, state := range map[string]action.State{
		"old-accepted": action.StateAccepted, "recent-accepted": action.StateAccepted,
		"old-sent": action.StateSent, "old-done": action.StateSucceeded,
	} {
		if err := db.SetRunState(ctx, id, state, "", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	now := at.Add(3 * time.Hour)
	timedOut, err := db.TimeoutRuns(ctx, now.Add(-time.Hour), now)
	if err != nil || len(timedOut) != 1 || timedOut[0].ID != "old-accepted" || timedOut[0].MachineID != found.ID ||
		timedOut[0].State != action.StateFailed || timedOut[0].Reason != action.ReasonTimeout {
		t.Fatalf("timed out %+v %v", timedOut, err)
	}
	want := map[string]action.State{
		"old-accepted": action.StateFailed, "recent-accepted": action.StateAccepted,
		"old-sent": action.StateSent, "old-done": action.StateSucceeded,
	}
	for id, state := range want {
		run, err := db.GetActionRun(ctx, id)
		if err != nil || run.State != state {
			t.Errorf("%s: %+v %v, want %s", id, run, err, state)
		}
	}
	if run, _ := db.GetActionRun(ctx, "old-accepted"); run.Reason != action.ReasonTimeout || !run.FinishedAt.Equal(now) {
		t.Errorf("timed out run %+v", run)
	}
	if _, err := db.GetActionRun(ctx, "absent"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("absent run: %v", err)
	}
}

// Seule la mise à jour de cet agent, vers la version qu'il annonce, et qui
// attend encore, devient faite ; sa sortie dit pourquoi.
func TestCompleteAgentUpdates_OnlyThisAgentAndVersion(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.GetMachine(ctx, enrolledMachine(t, db, "autre"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	updateTo := func(id string, target machine.Machine, version string) {
		t.Helper()
		run := pendingRun(id, target, at)
		run.Kind = agentwire.KindAgentUpdate
		run.Params = []byte(`{"version":"` + version + `"}`)
		if _, err := db.InsertRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	updateTo("sent", found, "v0.0.2")
	updateTo("accepted", found, "v0.0.2")
	updateTo("other-version", found, "v0.0.3")
	updateTo("other-agent", other, "v0.0.2")
	updateTo("refused", found, "v0.0.2")
	updateTo("queued", found, "v0.0.2")
	if _, err := db.InsertRun(ctx, pendingRun("ping", found, at)); err != nil {
		t.Fatal(err)
	}
	for id, state := range map[string]action.State{
		"sent": action.StateSent, "accepted": action.StateAccepted, "other-version": action.StateAccepted,
		"other-agent": action.StateAccepted, "refused": action.StateRefused, "ping": action.StateAccepted,
	} {
		if err := db.SetRunState(ctx, id, state, "", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}

	back := at.Add(time.Minute)
	completed, err := db.CompleteAgentUpdates(ctx, found.Agent.ID, "v0.0.2", back)
	if err != nil || len(completed) != 2 {
		t.Fatalf("completed %+v %v", completed, err)
	}
	want := map[string]action.State{
		"sent": action.StateSucceeded, "accepted": action.StateSucceeded, "other-version": action.StateAccepted,
		"other-agent": action.StateAccepted, "refused": action.StateRefused, "queued": action.StateQueued, "ping": action.StateAccepted,
	}
	for id, state := range want {
		run, err := db.GetActionRun(ctx, id)
		if err != nil || run.State != state {
			t.Errorf("%s: %+v %v, want %s", id, run.State, err, state)
		}
	}
	done, err := db.GetActionRun(ctx, "accepted")
	if err != nil || !done.FinishedAt.Equal(back) || len(done.Output) != 1 || done.Output[0].Line != "reconnected as v0.0.2" {
		t.Fatalf("completed run %+v %v", done, err)
	}
	again, err := db.CompleteAgentUpdates(ctx, found.Agent.ID, "v0.0.2", back)
	if err != nil || len(again) != 0 {
		t.Fatalf("a second reconnection completes nothing: %+v %v", again, err)
	}
}

// Des ordres demandés à la même seconde se listent du dernier au premier,
// dans l'ordre où ils ont été écrits : le tri ne se fait pas sur leur
// identifiant, tiré au hasard. Sinon le dernier ordre d'une rafale tombait
// hors d'une liste bornée, au gré de son identifiant (et la page d'une
// restauration le lisait « Envoyé » à jamais).
func TestListActionRuns_SameSecondRunsComeNewestFirstWhateverTheirIDs(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	found, err := db.GetMachine(ctx, enrolledMachine(t, db, "vps"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	// Des identifiants à contre-sens de l'ordre d'écriture : le dernier écrit a le plus petit.
	ids := []string{"f", "e", "d", "c", "b", "a"}
	for _, id := range ids {
		if _, err := db.InsertRun(ctx, pendingRun(id, found, at)); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := db.ListActionRuns(ctx, action.Query{MachineID: found.ID, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, run := range listed {
		got = append(got, run.ID)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("listed %v, want the three last written, newest first", got)
	}
}
