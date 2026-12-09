package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func numbersOf(lines []releaseLine) []int {
	numbers := make([]int, 0, len(lines))
	for _, line := range lines {
		numbers = append(numbers, line.Number)
	}
	return numbers
}

func lineOf(t *testing.T, lines []releaseLine, number int) releaseLine {
	t.Helper()
	for _, line := range lines {
		if line.Number == number {
			return line
		}
	}
	t.Fatalf("no release %d in %v", number, numbersOf(lines))
	return releaseLine{}
}

// R-VIE-1, R-D2-2 : toute tentative envoyée est une version, qu'elle
// réussisse, échoue ou soit refusée par l'agent. Trois déploiements donnent
// les rangs 1, 2, 3, chacun avec son auteur, son run et l'empreinte du
// compose.yml envoyé ; la réussite passe l'active d'avant en superseded, un
// refus de l'agent laisse l'active où elle est.
func TestR_VIE_1_EverySentDeploymentIsARelease(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	firstCompose := b.composeNow(t)
	first := b.deployed(t)
	b.setVersion(t, "app", "29.0.5")
	secondCompose := b.composeNow(t)
	second := b.redeploy(t, agentwire.ActionSucceeded, "")
	third := b.redeploy(t, agentwire.ActionRefused, agentwire.ReasonServiceDirMissing)

	lines := releasesOf(t, b, b.service.ID)

	if got := numbersOf(lines); !slices.Equal(got, []int{3, 2, 1}) {
		t.Fatalf("numbers %v, want 3, 2, 1 (the newest first)", got)
	}
	want := []struct {
		number  int
		state   string
		run     string
		compose string
	}{
		{1, "superseded", first.ID, firstCompose},
		{2, "active", second.ID, secondCompose},
		{3, "refused", third.ID, secondCompose},
	}
	for _, w := range want {
		line := lineOf(t, lines, w.number)
		if line.State != w.state || line.RunID != w.run {
			t.Errorf("release %d: %+v, want %s on run %s", w.number, line, w.state, w.run)
		}
		if line.ActorKind != "operator" || line.ActorName != "lucas" {
			t.Errorf("release %d: author %s:%s, want operator:lucas", w.number, line.ActorKind, line.ActorName)
		}
		if strings.TrimPrefix(line.ComposeSHA256, "sha256:") != testkit.SHA256Hex([]byte(w.compose)) {
			t.Errorf("release %d: compose_sha256 %q is not the file sent", w.number, line.ComposeSHA256)
		}
	}
	if reason := lineOf(t, lines, 3).Reason; reason != agentwire.ReasonServiceDirMissing {
		t.Errorf("refused release reason %q", reason)
	}
}

// R-VIE-1 : un ordre écrit puis jamais livré a son run, donc sa version, qui
// finit failed (D2 §6, « jamais arrivée »). Le verrou et l'index pending sont
// libres : le geste suivant passe.
func TestR_VIE_1_AnUndeliveredOrderIsAFailedRelease(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.deployed(t)
	b.pusher.refuse = errors.New("stream closed")

	run, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatalf("an undelivered order is a run, not a refusal: %v", err)
	}
	if run.State != action.StateFailed || run.Reason != action.ReasonUndelivered {
		t.Fatalf("run %+v", run)
	}
	b.pusher.refuse = nil
	if _, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false); err != nil {
		t.Fatalf("the next gesture is refused: %v", err)
	}

	lines := releasesOf(t, b, b.service.ID)
	if got := lineOf(t, lines, 2); got.State != "failed" || got.RunID != run.ID {
		t.Fatalf("undelivered release %+v", got)
	}
	if got := lineOf(t, lines, 1); got.State != "active" {
		t.Fatalf("the active release moved: %+v", got)
	}
	if got := lineOf(t, lines, 3); got.State != "pending" {
		t.Fatalf("the next release %+v", got)
	}
}

// R-VIE-1 : chaque fin d'un run clôt sa version, par le même juge. Un ordre
// jamais pris (expiré) ou coupé en route (timeout) finit failed ; aucune
// version ne reste pending derrière un run fini, sinon l'index pending
// refuserait le geste suivant avec une erreur de base.
func TestR_VIE_1_EveryEndOfARunSettlesItsRelease(t *testing.T) {
	t.Run("expired before the agent took it", func(t *testing.T) {
		b := newReleaseBench(t, releaseOptions{})
		b.deployed(t)
		if _, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false); err != nil {
			t.Fatal(err)
		}
		b.now = b.now.Add(action.OrderLifetime + time.Minute)
		if err := b.actions.Expire(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := lineOf(t, releasesOf(t, b, b.service.ID), 2); got.State != "failed" {
			t.Fatalf("expired release %+v", got)
		}
	})

	t.Run("cut after the agent accepted it", func(t *testing.T) {
		b := newReleaseBench(t, releaseOptions{})
		b.deployed(t)
		run, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		b.report(t, run.ID, agentwire.ActionAccepted, "")
		b.now = b.now.Add(action.MaxRunDuration + time.Minute)
		if err := b.actions.Timeout(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := lineOf(t, releasesOf(t, b, b.service.ID), 2); got.State != "failed" || got.Reason != action.ReasonTimeout {
			t.Fatalf("timed-out release %+v", got)
		}
	})

	t.Run("failed on the machine", func(t *testing.T) {
		b := newReleaseBench(t, releaseOptions{})
		b.deployed(t)
		b.redeploy(t, agentwire.ActionFailed, agentwire.ReasonComposeFailed)
		lines := releasesOf(t, b, b.service.ID)
		if got := lineOf(t, lines, 2); got.State != "failed" || got.Reason != agentwire.ReasonComposeFailed {
			t.Fatalf("failed release %+v", got)
		}
		if got := lineOf(t, lines, 1); got.State != "active" {
			t.Fatalf("a failed redeploy moved the active release: %+v", got)
		}
	})
}

// R-D2-2 : machine hors ligne, 409, rien n'est écrit : ni run, ni version,
// ni prise en main au premier geste.
func TestR_D2_2_AnOfflineMachineWritesNoRelease(t *testing.T) {
	t.Run("first deploy", func(t *testing.T) {
		b := newReleaseBench(t, releaseOptions{})
		b.offline()
		_, err := b.deployer.Deploy(operator(), b.service.ID, nil, "", false)
		if !errors.Is(err, action.ErrMachineOffline) || !refusal.IsConflict(err) {
			t.Fatalf("got %v, want the 409 %v", err, action.ErrMachineOffline)
		}
		if lines := releasesOf(t, b, b.service.ID); len(lines) != 0 {
			t.Fatalf("releases %v", numbersOf(lines))
		}
	})

	t.Run("redeploy", func(t *testing.T) {
		b := newReleaseBench(t, releaseOptions{})
		b.deployed(t)
		b.offline()
		_, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)
		if !errors.Is(err, action.ErrMachineOffline) || !refusal.IsConflict(err) {
			t.Fatalf("got %v, want the 409 %v", err, action.ErrMachineOffline)
		}
		lines := releasesOf(t, b, b.service.ID)
		if got := numbersOf(lines); !slices.Equal(got, []int{1}) {
			t.Fatalf("releases %v, want the first only", got)
		}
	})
}

// R-D2-2 : ce qui ne part pas n'écrit pas de version. Chaque refus d'avant
// l'envoi laisse la table vide, et le rang suivant reste 1.
func TestR_D2_2_ARefusalBeforeSendingWritesNoRelease(t *testing.T) {
	cases := []struct {
		name    string
		options releaseOptions
		send    func(*releaseBench) error
		want    error
	}{
		{"agent without docker.deploy@2", releaseOptions{tooOld: true}, deployOnce, deploy.ErrAgentTooOld},
		{"right missing", releaseOptions{rights: "observe"}, deployOnce, deploy.ErrRightMissing},
		{"unplaced service", releaseOptions{unplaced: true}, deployOnce, deploy.ErrUnplaced},
		{"redeploy before any deploy", releaseOptions{}, func(b *releaseBench) error {
			_, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)
			return err
		}, deploy.ErrNotDeployed},
		{"variable not writable", releaseOptions{}, func(b *releaseBench) error {
			_, err := b.deployer.Deploy(operator(), b.service.ID, map[string]string{"A": "a\x00b"}, "", false)
			return err
		}, deploy.ErrVariableInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newReleaseBench(t, c.options)
			if err := c.send(b); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if lines := releasesOf(t, b, b.service.ID); len(lines) != 0 {
				t.Fatalf("releases %v", numbersOf(lines))
			}
		})
	}
}

func deployOnce(b *releaseBench) error {
	_, err := b.deployer.Deploy(operator(), b.service.ID, nil, "", false)
	return err
}

// R-D2-2 avec T06-07 : le second geste sur un service occupé est refusé par
// le verrou, dans la transaction qui aurait écrit le run et la version :
// aucune seconde version, la première reste pending.
func TestR_D2_2_ABusyServiceWritesNoSecondRelease(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.deployed(t)
	if _, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false); err != nil {
		t.Fatal(err)
	}

	_, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false)

	if !errors.Is(err, deploy.ErrServiceBusy) {
		t.Fatalf("got %v, want %v", err, deploy.ErrServiceBusy)
	}
	lines := releasesOf(t, b, b.service.ID)
	if got := numbersOf(lines); !slices.Equal(got, []int{2, 1}) {
		t.Fatalf("releases %v, want 2, 1", got)
	}
	if got := lineOf(t, lines, 2); got.State != "pending" {
		t.Fatalf("the open release %+v", got)
	}
}

// R-D2-1 : une version fige la déclaration au moment de l'envoi, et ne se
// réécrit plus : changer l'annuaire, puis clore la version, puis en écrire
// une autre laisse son instantané octet pour octet.
func TestR_D2_1_AReleaseFreezesTheDeclarationAndIsNeverRewritten(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	if _, err := b.deployer.Deploy(operator(), b.service.ID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	b.setVersion(t, "app", "29.0.5")
	sent := lineOf(t, releasesOf(t, b, b.service.ID), 1)
	if !strings.Contains(sent.Snapshot, `"29.0.4"`) || strings.Contains(sent.Snapshot, `"29.0.5"`) {
		t.Fatalf("the snapshot is not the declaration at send time: %s", sent.Snapshot)
	}
	if !json.Valid([]byte(sent.Snapshot)) {
		t.Fatalf("snapshot is not JSON: %s", sent.Snapshot)
	}

	runs := b.runs(t)
	b.report(t, runs[0].ID, agentwire.ActionSucceeded, "")
	b.redeploy(t, agentwire.ActionSucceeded, "")

	lines := releasesOf(t, b, b.service.ID)
	if got := lineOf(t, lines, 1); got.Snapshot != sent.Snapshot || got.ComposeSHA256 != sent.ComposeSHA256 || got.RunID != sent.RunID {
		t.Fatalf("release 1 rewritten:\n%+v\nwas\n%+v", got, sent)
	}
	if second := lineOf(t, lines, 2); !strings.Contains(second.Snapshot, `"29.0.5"`) {
		t.Fatalf("release 2 snapshot %s", second.Snapshot)
	}
}

// R-D2-1, D2 §7 : aucune valeur de secret n'entre dans une version. Les valeurs
// partent scellées avec l'ordre ; la version n'en garde rien, pas même dans sa
// raison ou son instantané.
func TestR_D2_1_NoSecretValueEntersARelease(t *testing.T) {
	const secretValue = "cle-de-test-release-0001" // gitleaks:allow
	b := newReleaseBench(t, releaseOptions{})
	variables := map[string]string{"POSTGRES_PASSWORD": secretValue}
	if _, err := b.deployer.Deploy(operator(), b.service.ID, variables, "", false); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(releasesOf(t, b, b.service.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), secretValue) {
		t.Fatalf("a release carries the secret: %s", encoded)
	}
}

// R-D2-8 : « déployé » et la version active se lisent dans les versions,
// jamais dans les runs. Cent jours sans run : la version active est là, son
// run parti (run_id vide), et le geste offert reste « Redéployer ».
func TestR_D2_8_TheActiveReleaseOutlivesTheRunPurge(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.deployed(t)
	b.now = b.now.Add(100 * 24 * time.Hour)
	if err := b.db.PurgeRuns(context.Background(), b.now.Add(-action.Retention)); err != nil {
		t.Fatal(err)
	}
	if runs := b.runs(t); len(runs) != 0 {
		t.Fatalf("%d runs left after the purge", len(runs))
	}

	lines := releasesOf(t, b, b.service.ID)
	if len(lines) != 1 || lines[0].Number != 1 || lines[0].State != "active" || lines[0].RunID != "" {
		t.Fatalf("releases after the purge %+v", lines)
	}
	plan, err := b.deployer.Plan(context.Background(), b.service.ID)
	if err != nil || !plan.Deployed {
		t.Fatalf("plan %+v %v", plan, err)
	}
}

// Sécurité : le rapport d'une autre machine ne clôt pas la version (Record
// l'ignore, la version reste pending) ; un rapport rejoué ne la clôt pas deux
// fois.
func TestR_VIE_1_OnlyTheMachineOfTheRunSettlesItsRelease(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	run, err := b.deployer.Deploy(operator(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	stranger := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded}}}
	if err := b.actions.Record(context.Background(), "99999999-2222-4333-8444-555555555555", stranger); err != nil {
		t.Fatal(err)
	}
	if got := lineOf(t, releasesOf(t, b, b.service.ID), 1); got.State != "pending" {
		t.Fatalf("another machine settled the release: %+v", got)
	}

	b.report(t, run.ID, agentwire.ActionSucceeded, "")
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonComposeFailed)
	if got := lineOf(t, releasesOf(t, b, b.service.ID), 1); got.State != "active" {
		t.Fatalf("a replayed report changed the release: %+v", got)
	}
}

// R-D2-9 : la liste des états est la seule, dans l'ordre de D2 §5.
func TestR_D2_9_AReleaseHasOneOfTheSixStates(t *testing.T) {
	want := []string{"pending", "active", "superseded", "failed", "awaiting_decision", "refused"}
	if got := releaseStates(t); !slices.Equal(got, want) {
		t.Fatalf("states %v, want %v", got, want)
	}
}

// R-D2-9 : une seule table de traduction run -> version (l'extension de
// stateOf). La réussite rend active ; un refus de l'agent, refused ; toute
// autre fin, failed ; un run ouvert ne clôt rien ; un ordre qui n'écrit pas le
// dossier (le veto, un ping) n'a pas de version.
func TestR_D2_9_TheRunSaysTheStateOfItsRelease(t *testing.T) {
	cases := []struct {
		name  string
		run   action.Run
		state string
	}{
		{"deploy succeeded", action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateSucceeded}, "active"},
		{"update succeeded", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateSucceeded}, "active"},
		{"refused by the agent", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateRefused, Reason: agentwire.ReasonServiceDirMissing}, "refused"},
		{"refused, right missing", action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateRefused, Reason: agentwire.ReasonRightMissing}, "refused"},
		{"compose failed", action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateFailed, Reason: agentwire.ReasonComposeFailed}, "failed"},
		{"rolled back", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: agentwire.ReasonRolledBackVersion}, "failed"},
		{"rollback failed", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: agentwire.ReasonRollbackFailed}, "failed"},
		{"undelivered", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: action.ReasonUndelivered}, "failed"},
		{"timed out", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: action.ReasonTimeout}, "failed"},
		{"expired", action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateExpired}, "failed"},
		{"queued", action.Run{Kind: agentwire.KindDockerDeploy, State: action.StateQueued}, ""},
		{"sent", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateSent}, ""},
		{"accepted", action.Run{Kind: agentwire.KindDockerUpdate, State: action.StateAccepted}, ""},
		{"the veto", action.Run{Kind: agentwire.KindDockerRollback, State: action.StateSucceeded}, ""},
		{"a ping", action.Run{Kind: agentwire.KindAgentPing, State: action.StateSucceeded}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, settles := releaseStateOf(t, c.run)
			if settles != (c.state != "") || state != c.state {
				t.Fatalf("got %q %v, want %q", state, settles, c.state)
			}
		})
	}
}

// R-D2-7 en règle pure : sur 50 versions, la suivante efface la plus vieille
// qui n'est ni l'active, ni celle vers laquelle elle reviendrait (la dernière
// superseded avant elle), ni une pending ou une awaiting_decision. Sous 50,
// rien ne part.
func TestR_D2_7_TheFiftyFirstDropsTheOldestNeverTheActive(t *testing.T) {
	history := func(states map[int]string, size int) []releaseLine {
		lines := make([]releaseLine, 0, size)
		for number := size; number >= 1; number-- {
			state, set := states[number]
			if !set {
				state = "failed"
			}
			lines = append(lines, releaseLine{Number: number, State: state})
		}
		return lines
	}
	cases := []struct {
		name   string
		lines  []releaseLine
		itDrop []int
	}{
		{"under fifty nothing goes", history(map[int]string{49: "active"}, 49), nil},
		{"the oldest goes", history(map[int]string{49: "superseded", 50: "active"}, 50), []int{1}},
		{"never the active", history(map[int]string{1: "active"}, 50), []int{2}},
		{"never the one it would return to", history(map[int]string{1: "superseded", 2: "active"}, 50), []int{3}},
		{"an older superseded goes", history(map[int]string{1: "superseded", 2: "superseded", 3: "active"}, 50), []int{1}},
		{"never awaiting_decision", history(map[int]string{1: "awaiting_decision", 2: "active"}, 50), []int{3}},
		{"never pending", history(map[int]string{1: "pending", 2: "active"}, 50), []int{3}},
		// Une base qui en garde trop (une borne changée) revient à 50 d'un coup.
		{"back to fifty at once", history(map[int]string{52: "active"}, 52), []int{1, 2, 3}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := dropOnWrite(t, c.lines)
			slices.Sort(got)
			if !slices.Equal(got, c.itDrop) {
				t.Fatalf("dropped %v, want %v", got, c.itDrop)
			}
		})
	}
}

// Le bandeau « N modifications attendent le prochain déploiement » : la
// déclaration comparée à l'instantané actif, champ par champ, par la même
// différence que service.declare (directory.Classify). Rien ne change : zéro.
// Une version changée : un champ. Une unité retirée : au moins un champ.
func TestPendingChanges_ComparesTheDeclarationToTheActiveSnapshot(t *testing.T) {
	deployed := nextcloud()

	if got := pendingFields(t, deployed, deployed); len(got) != 0 {
		t.Fatalf("an unchanged declaration has pending changes: %v", got)
	}

	upgraded := nextcloud()
	upgraded.Units[1].Version = "16.5"
	if got := pendingFields(t, deployed, upgraded); len(got) != 1 || !strings.Contains(got[0], "version") {
		t.Fatalf("one version changed: %v", got)
	}

	shrunk := nextcloud()
	shrunk.Units = shrunk.Units[:1]
	if got := pendingFields(t, deployed, shrunk); len(got) == 0 {
		t.Fatal("a unit removed is not a pending change")
	}

	// Le rendu ne compte pas : un service dont rien de déclaré ne change n'a
	// rien en attente, même relu de la base (unités dans le même ordre).
	reread := deployed
	reread.Units = slices.Clone(deployed.Units)
	if got := pendingFields(t, deployed, reread); len(got) != 0 {
		t.Fatalf("a reread declaration has pending changes: %v", got)
	}
}
