package deploy_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var install = []string{"php", "occ", "maintenance:install", "--admin-user", "admin"}

// withFirstStart rend la déclaration avec cette commande de premier
// démarrage.
func withFirstStart(definition directory.ServiceDefinition, unit string, command ...string) directory.ServiceDefinition {
	definition.FirstStart = &agentwire.UnitCommand{Unit: unit, Command: command}
	return definition
}

// withUnit rend la déclaration avec l'unité de ce nom changée.
func withUnit(definition directory.ServiceDefinition, name string, change func(*directory.UnitDefinition)) directory.ServiceDefinition {
	definition.Units = slices.Clone(definition.Units)
	for index := range definition.Units {
		if definition.Units[index].Name == name {
			change(&definition.Units[index])
		}
	}
	return definition
}

func migrating(unit *directory.UnitDefinition) { unit.MigratesOnStart = true }

// wantCommand : la commande d'une unité telle que l'ordre la porte.
func wantCommand(unit string, command []string) any {
	values := make([]any, 0, len(command))
	for _, argument := range command {
		values = append(values, argument)
	}
	return map[string]any{"unit": unit, "command": values}
}

// R-D2-15 (ferme le ticket) : la commande de premier démarrage part avec le
// premier déploiement ; sa réussite pose first_start_done ; ni un
// redéploiement, ni un retour ne la portent plus.
func TestR_D2_15_FirstStartRunsOnceAfterTheFirstHealthyStart(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withFirstStart(b.nextcloudDefinition(t), "app", install...))
	if b.service(t, service.ID).FirstStartDone {
		t.Fatal("first_start_done before any deployment")
	}

	first := b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	if got, found := orderField(t, first, "first_start"); !found || !reflect.DeepEqual(got, wantCommand("app", install)) {
		t.Fatalf("the first deployment carries first_start %v (%v)", got, found)
	}
	if !b.service(t, service.ID).FirstStartDone {
		t.Fatal("first_start_done not set after a healthy first start")
	}

	again := b.redeployed(t, service.ID, agentwire.ActionSucceeded, "")
	if got, found := orderField(t, again, "first_start"); found {
		t.Fatalf("a redeployment carries first_start again: %v", got)
	}

	back := b.revert(t, service.ID, 1)
	if got, found := orderField(t, back, "first_start"); found {
		t.Fatalf("a revert carries first_start again: %v", got)
	}
	if !b.service(t, service.ID).FirstStartDone {
		t.Fatal("first_start_done lost")
	}
}

// R-D2-15 : une commande de premier démarrage qui échoue laisse le service
// « en échec », first_start_done faux ; « Réessayer » (un redéploiement) la
// rejoue, et sa réussite la pose.
func TestR_D2_15_AFailedFirstStartIsReplayedByRetry(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withFirstStart(b.nextcloudDefinition(t), "app", install...))

	b.deployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonFirstStartFailed)
	after := b.service(t, service.ID)
	if after.Life != directory.LifeFailed || after.FirstStartDone {
		t.Fatalf("life %q, first_start_done %v after a failed first start", after.Life, after.FirstStartDone)
	}

	retry := b.redeployed(t, service.ID, agentwire.ActionSucceeded, "")
	if got, found := orderField(t, retry, "first_start"); !found || !reflect.DeepEqual(got, wantCommand("app", install)) {
		t.Fatalf("« Réessayer » does not replay first_start: %v (%v)", got, found)
	}
	if !b.service(t, service.ID).FirstStartDone {
		t.Fatal("first_start_done not set by the retry")
	}
}

// R-D2-5, R-D2-15 : la commande de premier démarrage seule ne déclare
// aucune migration. Un premier déploiement jamais sain est « en échec »,
// sans décision ; « Réessayer » (docker.update sans version active) part
// sans « ne pas revenir », et son échec ordinaire n'attend personne.
func TestR_D2_15_AFirstStartAloneNeverAwaitsADecision(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withFirstStart(b.nextcloudDefinition(t), "app", install...))

	b.deployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonFirstDeployUnhealthy)
	if life := b.service(t, service.ID).Life; life != directory.LifeFailed {
		t.Fatalf("life %q after an unhealthy first deployment, want failed", life)
	}
	if release := b.releasesOf(t, service.ID)[0]; release.State != deploy.ReleaseFailed {
		t.Fatalf("first release %q, want failed", release.State)
	}

	retry := b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonRollbackFailed)
	var params agentwire.DockerParams
	if err := json.Unmarshal(retry.Params, &params); err != nil {
		t.Fatal(err)
	}
	if retry.Kind != agentwire.KindDockerUpdate || params.FirstStart == nil || params.KeepsOnFailure() {
		t.Fatalf("« Réessayer » %s, first_start %v, keeps on failure %v", retry.Kind, params.FirstStart, params.KeepsOnFailure())
	}
	if life := b.service(t, service.ID).Life; life == directory.LifeAwaitingDecision {
		t.Fatal("« Réessayer » of a first_start alone awaits a decision")
	}
	if release := b.releasesOf(t, service.ID)[0]; release.State == deploy.ReleaseAwaitingDecision {
		t.Fatal("the retried release awaits a decision")
	}
}

// Garde : un service sans commande de premier démarrage n'en envoie aucune.
func TestR_D2_15_NoFirstStartIsSentWhenNoneIsDeclared(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, b.nextcloudDefinition(t))
	run := b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	if got, found := orderField(t, run, "first_start"); found {
		t.Fatalf("first_start sent without a declaration: %v", got)
	}
}

// R-D2-5 côté serveur : après une commande d'avant, une santé mauvaise
// rapportée unhealthy_kept met la version en awaiting_decision et le service
// en « attend ta décision ». La déclaration n'est PAS réécrite depuis
// l'instantané actif (c'est ce que fait un retour, T06-18) : la nouvelle
// version tourne. L'ordre portait pre_deploy et le filet ; la version note
// pre_deploy_ran.
func TestR_D2_5_UnhealthyKeptAwaitsADecisionAndKeepsTheDeclaration(t *testing.T) {
	b := newDecisionBench(t)
	migrate := [][]string{{"php", "occ", "upgrade"}}
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", func(unit *directory.UnitDefinition) { unit.PreDeploy = migrate }))
	first := b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	if _, found := orderField(t, first, "pre_deploy"); !found {
		t.Fatal("the first deployment does not carry pre_deploy")
	}
	b.setAppVersion(t, service.ID, "30.0.1")

	run := b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)

	if got, found := orderField(t, run, "pre_deploy"); !found || !reflect.DeepEqual(got, []any{wantCommand("app", migrate[0])}) {
		t.Fatalf("pre_deploy in the order %v (%v)", got, found)
	}
	if _, found := orderField(t, run, "rollback"); !found {
		t.Fatal("the redeployment left without its safety net: the agent would not judge")
	}
	after := b.service(t, service.ID)
	if after.Life != directory.LifeAwaitingDecision {
		t.Fatalf("life %q, want %q", after.Life, directory.LifeAwaitingDecision)
	}
	if got := appVersionOf(after); got != "30.0.1" {
		t.Fatalf("the declaration went back to %s: nothing went back on the machine", got)
	}
	releases := b.releasesOf(t, service.ID)
	if releases[0].State != deploy.ReleaseAwaitingDecision || !releases[0].PreDeployRan || releases[1].State != deploy.ReleaseActive {
		t.Fatalf("releases %+v", releases)
	}
}

// R-D2-5 : pre_deploy_ran vient du rapport de l'agent, jamais de l'ordre.
// Un premier déploiement qui porte pre_deploy mais s'arrête avant les
// commandes (dossier non inscriptible) garde pre_deploy_ran faux ; celui
// suivant, où l'agent les a lancées, le pose.
func TestR_D2_5_PreDeployRanComesFromTheAgentReport(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", func(unit *directory.UnitDefinition) { unit.PreDeploy = [][]string{{"php", "occ", "upgrade"}} }))
	first, err := b.deployer.Deploy(asDecisionOperator(), service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := orderField(t, first, "pre_deploy"); !found {
		t.Fatal("the first deployment does not carry pre_deploy")
	}
	b.reportRan(t, first, agentwire.ActionFailed, agentwire.ReasonPathUnwritable, false)
	if releases := b.releasesOf(t, service.ID); releases[0].PreDeployRan {
		t.Fatalf("pre_deploy_ran set while no command ran (state %q, reason %q)", releases[0].State, releases[0].Reason)
	}

	again := b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	if _, found := orderField(t, again, "pre_deploy"); !found {
		t.Fatal("the second deployment does not carry pre_deploy")
	}
	if releases := b.releasesOf(t, service.ID); !releases[0].PreDeployRan {
		t.Fatalf("pre_deploy_ran not set by the agent report (state %q)", releases[0].State)
	}
}

// R-VIE-4 : rien ne tranche seul. Le rapport unhealthy_kept ne fait partir
// aucun ordre (ni docker.rollback, ni docker.update).
func TestR_VIE_4_NoOrderFollowsAnUnhealthyKeptReport(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", migrating))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	run, err := b.deployer.Redeploy(asDecisionOperator(), service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	sent := len(b.pusher.sent)
	b.report(t, run, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)
	if got := b.sentSince(sent); got != 0 {
		t.Fatalf("%d orders left after unhealthy_kept", got)
	}
	if life := b.service(t, service.ID).Life; life != directory.LifeAwaitingDecision {
		t.Fatalf("life %q", life)
	}
}

// D2 §5 : un nouveau déploiement clôt une version awaiting_decision dans sa
// transaction : failed, raison abandoned. Le redéploiement n'est pas refusé
// pour autant.
func TestR_D2_5_ANewDeploymentAbandonsTheDecision(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", migrating))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)

	if _, err := b.deployer.Redeploy(asDecisionOperator(), service.ID, nil, "", false); err != nil {
		t.Fatalf("a redeployment over a pending decision was refused: %v", err)
	}
	releases := b.releasesOf(t, service.ID)
	if releases[1].State != deploy.ReleaseFailed || releases[1].Reason != deploy.ReasonAbandoned {
		t.Fatalf("the release that awaited is %+v", releases[1])
	}
}

// R-D2-3 (PREP-T06-19 E8) : revenir à une version ne lance pas les commandes
// d'avant ; un redéploiement les lance.
func TestR_D2_3_ARevertNeverRunsPreDeploy(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", func(unit *directory.UnitDefinition) { unit.PreDeploy = [][]string{{"php", "occ", "upgrade"}} }))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	again := b.redeployed(t, service.ID, agentwire.ActionSucceeded, "")
	if _, found := orderField(t, again, "pre_deploy"); !found {
		t.Fatal("a redeployment does not carry pre_deploy")
	}
	back := b.revert(t, service.ID, 1)
	if got, found := orderField(t, back, "pre_deploy"); found {
		t.Fatalf("a revert carries pre_deploy: %v", got)
	}
}

// R-D1-12 : migrates_on_start se déclare par unité, se relit tel quel, et
// l'ordre ne nomme que les unités qui le portent.
func TestR_D1_12_MigratesOnStartIsDeclaredPerUnit(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", migrating))
	for _, unit := range b.service(t, service.ID).Definition().Units {
		if want := unit.Name == "app"; unit.MigratesOnStart != want {
			t.Fatalf("unit %s migrates_on_start %v", unit.Name, unit.MigratesOnStart)
		}
	}
	for _, run := range []action.Run{
		b.deployed(t, service.ID, agentwire.ActionSucceeded, ""),
		b.redeployed(t, service.ID, agentwire.ActionSucceeded, ""),
	} {
		if got, found := orderField(t, run, "migrates_on_start"); !found || !reflect.DeepEqual(got, []any{"app"}) {
			t.Fatalf("%s carries migrates_on_start %v (%v)", run.Kind, got, found)
		}
	}
}

// LifeAfter reste le seul juge de la vie (ARB-18) : unhealthy_kept →
// « attend ta décision » ; first_start_failed → « en échec », au premier
// déploiement comme à « Réessayer » ; une commande d'avant ratée sur un
// redéploiement ne change rien (l'ancienne version tourne toujours, R-D2-6).
func TestLifeAfter_ADecisionAwaitsAPerson(t *testing.T) {
	cases := []struct {
		kind   agentwire.Kind
		reason string
		life   directory.Life
		sets   bool
	}{
		{agentwire.KindDockerUpdate, agentwire.ReasonUnhealthyKept, directory.LifeAwaitingDecision, true},
		{agentwire.KindDockerDeploy, agentwire.ReasonFirstStartFailed, directory.LifeFailed, true},
		{agentwire.KindDockerUpdate, agentwire.ReasonFirstStartFailed, directory.LifeFailed, true},
		{agentwire.KindDockerDeploy, agentwire.ReasonFirstDeployUnhealthy, directory.LifeFailed, true},
		{agentwire.KindDockerUpdate, "pre_deploy_failed", "", false},
	}
	for _, c := range cases {
		life, sets := deploy.LifeAfter(action.Run{Kind: c.kind, State: action.StateFailed, Reason: c.reason})
		if life != c.life || sets != c.sets {
			t.Errorf("%s %s: life %q %v, want %q %v", c.kind, c.reason, life, sets, c.life, c.sets)
		}
	}
}

// R-D2-15 : la commande de premier démarrage ne part qu'avec la santé à
// juger, premier déploiement compris : l'agent ne la lance qu'après elle.
func TestR_D2_15_FirstStartTravelsWithItsHealthWindow(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withFirstStart(b.nextcloudDefinition(t), "app", install...))
	first := b.deployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonFirstStartFailed)
	if _, found := orderField(t, first, "rollback"); !found {
		t.Fatal("the first deployment carries first_start without its health window")
	}
	retry := b.redeployed(t, service.ID, agentwire.ActionSucceeded, "")
	if _, found := orderField(t, retry, "rollback"); !found {
		t.Fatal("« Réessayer » carries first_start without its health window")
	}
}

// R-VIE-4 : garder la version qui attend la rend active, l'ancienne passe
// superseded, le service est en marche ; rien ne part. Une seconde fois,
// rien n'attend plus : refus.
func TestKeep_TheAwaitingReleaseBecomesActive(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", migrating))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)
	sent := len(b.pusher.sent)

	if err := b.deployer.Keep(asDecisionOperator(), service.ID); err != nil {
		t.Fatal(err)
	}
	releases := b.releasesOf(t, service.ID)
	if releases[0].State != deploy.ReleaseActive || releases[1].State != deploy.ReleaseSuperseded {
		t.Fatalf("releases %+v", releases)
	}
	if life := b.service(t, service.ID).Life; life != directory.LifeRunning {
		t.Fatalf("life %q", life)
	}
	if got := b.sentSince(sent); got != 0 {
		t.Fatalf("keep sent %d orders", got)
	}
	if err := b.deployer.Keep(asDecisionOperator(), service.ID); !errors.Is(err, deploy.ErrNoDecisionAwaits) {
		t.Fatalf("a second keep: %v", err)
	}
}

// R-VIE-4 : « Revenir à » l'active depuis une décision en attente est un
// retour comme un autre (R-D2-3) : il part avec le filet, sans les commandes
// d'avant, et clôt la décision (abandoned). Sans décision, l'active ne se
// vise pas.
func TestRevert_FromADecisionGoesBackToTheActive(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", func(unit *directory.UnitDefinition) {
		unit.PreDeploy = [][]string{{"php", "occ", "upgrade"}}
	}))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	if _, err := b.deployer.Revert(asDecisionOperator(), service.ID, 1); !errors.Is(err, deploy.ErrReleaseNotSuperseded) {
		t.Fatalf("revert to the active without a decision: %v", err)
	}
	b.setAppVersion(t, service.ID, "30.0.1")
	b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)

	back := b.revert(t, service.ID, 1)
	if _, found := orderField(t, back, "pre_deploy"); found {
		t.Fatal("a revert carries pre_deploy")
	}
	releases := b.releasesOf(t, service.ID)
	if releases[1].State != deploy.ReleaseFailed || releases[1].Reason != deploy.ReasonAbandoned || releases[0].RevertsNumber != 1 {
		t.Fatalf("releases %+v", releases[:2])
	}
	if got := appVersionOf(b.service(t, service.ID)); got != "29.0.4" {
		t.Fatalf("the declaration was not taken back: %s", got)
	}
}

// R-VIE-4 dans le plan : tant que la dernière version attend « Garder » ou
// « Revenir », le plan le dit (DecisionAwaits) et l'active redevient une
// cible du retour ; la version qui attend n'en est pas une. L'API lit ce
// champ pour « revertible » (deployPlanToJSON).
func TestR_VIE_4_ThePlanSaysADecisionAwaits(t *testing.T) {
	b := newDecisionBench(t)
	service := b.create(t, withUnit(b.nextcloudDefinition(t), "app", func(unit *directory.UnitDefinition) {
		unit.PreDeploy = [][]string{{"php", "occ", "upgrade"}}
	}))
	b.deployed(t, service.ID, agentwire.ActionSucceeded, "")
	before, err := b.deployer.Plan(asDecisionOperator(), service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.DecisionAwaits || deploy.CheckRevertible(*before.ActiveRelease, before.DecisionAwaits) == nil {
		t.Fatalf("no decision awaits, yet the plan offers a revert to the active (awaits %v)", before.DecisionAwaits)
	}

	b.setAppVersion(t, service.ID, "30.0.1")
	b.redeployed(t, service.ID, agentwire.ActionFailed, agentwire.ReasonUnhealthyKept)
	plan, err := b.deployer.Plan(asDecisionOperator(), service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.DecisionAwaits {
		t.Fatal("the latest release awaits a decision, the plan does not say it")
	}
	if err := deploy.CheckRevertible(*plan.ActiveRelease, plan.DecisionAwaits); err != nil {
		t.Fatalf("the active is not offered as « Revenir à » while a decision awaits: %v", err)
	}
	if deploy.CheckRevertible(*plan.LatestRelease, plan.DecisionAwaits) == nil {
		t.Fatal("the release that awaits is offered as a revert target")
	}
}
