package server

import (
	"context"
	"database/sql"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La sauvegarde d'avant un déploiement (R-SAUV-7, R-E3-13, R-D2-10, critères
// 12 et 18 d'E3), jouée sur le banc des destinations externes : la source
// peut aussi déployer, son service tourne et l'inventaire lui connaît une
// base postgres.

// newBackupBeforeBench : le service est en marche, sa base dans l'inventaire.
func newBackupBeforeBench(t *testing.T) *externalBench {
	t.Helper()
	bench := newExternalBenchRights(t, "observe,restic.produce,restic.docker,docker.deploy,docker.update", "observe")
	ctx := context.Background()
	// Un agent d'aujourd'hui sait revenir seul : un redéploiement qui a une
	// version active part avec son filet (R-D2-4).
	if err := bench.machines.NoteServiceRollbackVersion(ctx, bench.resticBench.source.AgentID, "1"); err != nil {
		t.Fatal(err)
	}
	if err := bench.directory.SetServiceLife(ctx, bench.serviceID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	service, err := bench.db.GetDeclaredService(ctx, bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	// Les conteneurs du projet Compose du service, rapprochés de ses unités :
	// l'application et sa base postgres.
	report := container.Report{Complete: true}
	for index, unit := range service.Units {
		digit := strings.Repeat(string(rune('a'+index)), 64)
		report.Inventory = append(report.Inventory, container.Observed{
			ContainerID: digit, Name: service.ComposeProject + "-" + unit.Name + "-1", Group: service.ComposeProject, ComposeService: unit.Name,
			Image: unit.Image + ":" + unit.Version, ImageID: "sha256:" + digit, State: container.StateRunning, CreatedAt: testNow.Add(-time.Hour),
		})
	}
	if err := bench.containers.Record(ctx, resticSourceID, report); err != nil {
		t.Fatal(err)
	}
	return bench
}

// readyDestination crée la destination et joue « Tester » : la sauvegarde
// d'office du service est au plan.
func (b *externalBench) readyDestination(t *testing.T) externalDestination {
	t.Helper()
	destination := b.createDestination(t)
	b.testDestination(t, destination)
	return destination
}

// redeploy demande « Redéployer » par la route ; withoutBackup : « Déployer
// sans sauvegarde ».
func (b *externalBench) redeploy(t *testing.T, withoutBackup bool) actionRunJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/redeploy", map[string]any{"without_backup": withoutBackup})
	if got.Code != http.StatusCreated {
		t.Fatalf("redéployer : %d %s", got.Code, got.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, got, &run)
	return run
}

func (b *externalBench) deployPlan(t *testing.T) deployPlanJSON {
	t.Helper()
	var plan deployPlanJSON
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID+"/deploy-plan", nil), &plan)
	return plan
}

// deploymentSteps lit dans gesture_steps les étapes du geste de déploiement
// du service, dans leur ordre : « clé=état ».
func (b *externalBench) deploymentSteps(t *testing.T) []string {
	t.Helper()
	reader, err := sql.Open("sqlite", "file:"+filepath.Join(b.state.Name(), brand.DatabaseFile)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rows, err := reader.Query(`SELECT key, state FROM gesture_steps WHERE subject LIKE ? ORDER BY position`, "chain:deploy:"+b.serviceID+":%")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var steps []string
	for rows.Next() {
		var key, state string
		if err := rows.Scan(&key, &state); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, key+"="+state)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return steps
}

func (b *externalBench) waitSteps(t *testing.T, want string) {
	t.Helper()
	waittest.Until(t, "the deployment steps "+want, func() bool {
		return strings.Join(b.deploymentSteps(t), " ") == want
	})
}

// R-E3-13, R-SAUV-7, critère 12 : une destination existe, redéployer un
// service qui a une base lance d'abord restic.backup de ce service ; c'est la
// première étape du geste (step.backup_before), et l'ordre de déploiement ne
// part qu'après sa réussite. Pendant la sauvegarde, le verrou du service tient
// (ARB-93).
func TestR_E3_13_ADeploymentWithADestinationBacksUpTheServiceFirst(t *testing.T) {
	bench := newBackupBeforeBench(t)
	bench.readyDestination(t)
	if plan := bench.deployPlan(t); plan.BackupBefore != "backup" {
		t.Fatalf("backup_before = %q, il faut « backup » : le service a une base et une destination existe", plan.BackupBefore)
	}

	run := bench.redeploy(t, false)
	if run.Kind != string(agentwire.KindResticBackup) {
		t.Fatalf("la réponse est un %s, il faut la sauvegarde d'avant", run.Kind)
	}
	backup := bench.source.next(t, agentwire.KindResticBackup)
	if !strings.Contains(string(backup.Params), `"scope":"service"`) {
		t.Errorf("la sauvegarde d'avant vise le service : %s", backup.Params)
	}
	bench.source.none(t, "la sauvegarde d'avant n'a pas fini : aucun ordre de déploiement")
	bench.waitSteps(t, "step.backup_before=running")
	if plan := bench.deployPlan(t); !plan.ServiceBusy {
		t.Error("pendant la sauvegarde d'avant, le verrou du service doit être pris (ARB-93)")
	}
	bench.succeed(t, backup)
	update := bench.source.next(t, agentwire.KindDockerUpdate)
	bench.waitSteps(t, "step.backup_before=done step.files=running")
	bench.reportRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionSucceeded})
	bench.waitSteps(t, "step.backup_before=done step.files=done")
	bench.source.none(t, "le geste fini : rien d'autre ne part")
}

// R-D8-5 : rejouer les mêmes images pendant que la sauvegarde d'avant tourne
// rend le run de la sauvegarde, sans seconde chaîne ni refus ; d'autres
// images restent refusées (deploy.service_busy). Aucune version n'est écrite
// avant l'envoi de l'ordre (R-D2-2).
func TestR_D8_5_AReplayDuringTheBackupBeforeReturnsTheSameRun(t *testing.T) {
	bench := newBackupBeforeBench(t)
	bench.readyDestination(t)
	ctx := context.Background()
	service, err := bench.db.GetDeclaredService(ctx, bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	unit := service.Units[0]
	images := map[string]deploy.Image{unit.ID: {Version: "99.1"}}
	deployer := bench.deploy.(*deploy.Service)
	operator := audit.Operator("lucas")

	first, err := deployer.DeployImages(ctx, bench.serviceID, images, "", operator)
	if err != nil || first.Kind != agentwire.KindResticBackup {
		t.Fatalf("premier appel : %+v, %v : il faut la sauvegarde d'avant", first, err)
	}
	backup := bench.source.next(t, agentwire.KindResticBackup)
	bench.waitSteps(t, "step.backup_before=running")

	again, err := deployer.DeployImages(ctx, bench.serviceID, images, "", operator)
	if err != nil || again.ID != first.ID {
		t.Fatalf("rejeu : run %q, %v ; il faut le run de la sauvegarde %q", again.ID, err, first.ID)
	}
	bench.source.none(t, "un rejeu ne lance ni seconde sauvegarde ni ordre")
	bench.waitSteps(t, "step.backup_before=running")

	other := map[string]deploy.Image{unit.ID: {Version: "99.2"}}
	// Le premier maillon se heurte au dépôt tenu par la sauvegarde en cours
	// avant que le verrou du service ne parle : un 409 dans les deux cas.
	if _, err := deployer.DeployImages(ctx, bench.serviceID, other, "", operator); !refusal.IsConflict(err) {
		t.Fatalf("d'autres images pendant la chaîne : %v, il faut un 409", err)
	}

	bench.succeed(t, backup)
	update := bench.source.next(t, agentwire.KindDockerUpdate)
	// Le refus d'autres images a laissé sa propre chaîne, échouée au premier
	// maillon : on attend l'ordre de la chaîne menée à bien.
	waittest.Until(t, "the order link of the first chain", func() bool {
		return slices.Contains(bench.deploymentSteps(t), "step.files=running")
	})
	// La version pending est écrite avec l'ordre : le rejeu rend son run, celui
	// de l'ordre, dès que la chaîne a oublié la sauvegarde.
	waittest.Until(t, "the replay returns the run of the order", func() bool {
		again, err := deployer.DeployImages(ctx, bench.serviceID, images, "", operator)
		if err != nil {
			t.Fatalf("rejeu après l'envoi de l'ordre : %v", err)
		}
		return again.ID == update.RunID
	})
	bench.source.none(t, "le rejeu n'envoie rien de plus")
}

// R-D2-10 : une sauvegarde d'avant ratée arrête le déploiement avant tout
// ordre ; le plan rend sa raison, et « Déployer sans sauvegarde » envoie
// l'ordre sans elle, ce que son audit garde.
func TestR_D2_10_AFailedBackupBeforeSendsNoOrderAndSaysWhy(t *testing.T) {
	bench := newBackupBeforeBench(t)
	bench.readyDestination(t)

	bench.redeploy(t, false)
	backup := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: backup.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonResticFailed})
	bench.waitSteps(t, "step.backup_before=failed")
	bench.source.none(t, "la sauvegarde d'avant a échoué : aucun ordre de déploiement")
	plan := bench.deployPlan(t)
	if plan.BackupBeforeFailed == nil || plan.BackupBeforeFailed.Reason != agentwire.ReasonResticFailed {
		t.Fatalf("le plan doit rendre la sauvegarde ratée et sa raison : %+v", plan.BackupBeforeFailed)
	}

	run := bench.redeploy(t, true)
	if run.Kind != string(agentwire.KindDockerUpdate) {
		t.Fatalf("« Déployer sans sauvegarde » rend un %s, il faut l'ordre de déploiement", run.Kind)
	}
	bench.source.next(t, agentwire.KindDockerUpdate)
	bench.source.none(t, "sans sauvegarde : aucune sauvegarde ne part")
	if plan := bench.deployPlan(t); plan.BackupBeforeFailed != nil {
		t.Errorf("un ordre est parti depuis : le plan ne dit plus la sauvegarde ratée (%+v)", plan.BackupBeforeFailed)
	}
	audit := callAPI(bench.Server, http.MethodGet, "/api/audit", nil).Body.String()
	if !strings.Contains(audit, `"backup_before":"skipped"`) {
		t.Errorf("l'audit de l'ordre ne garde pas « sans sauvegarde » : %s", audit)
	}
}

// R-SAUV-7 : sans destination, rien ne part avant l'ordre et le plan le dit
// (l'écran prévient) ; une destination existe mais l'environnement est
// décoché (R-E3-18) : pas de sauvegarde d'avant non plus.
func TestR_SAUV_7_WithoutADestinationOrWithItsEnvironmentOffTheOrderLeavesAlone(t *testing.T) {
	bench := newBackupBeforeBench(t)
	if plan := bench.deployPlan(t); plan.BackupBefore != "no_destination" {
		t.Fatalf("sans destination : backup_before = %q, il faut « no_destination »", plan.BackupBefore)
	}
	first := bench.redeploy(t, false)
	if first.Kind != string(agentwire.KindDockerUpdate) {
		t.Fatalf("sans destination, la réponse est un %s : l'ordre part seul", first.Kind)
	}
	bench.source.next(t, agentwire.KindDockerUpdate)
	bench.reportRun(t, agentwire.ActionResult{RunID: first.ID, State: agentwire.ActionSucceeded})

	bench.readyDestination(t)
	bench.setEnvironmentBackup(t, false)
	if plan := bench.deployPlan(t); plan.BackupBefore != "" {
		t.Fatalf("environnement décoché : backup_before = %q, il faut rien", plan.BackupBefore)
	}
	if second := bench.redeploy(t, false); second.Kind != string(agentwire.KindDockerUpdate) {
		t.Fatalf("environnement décoché : la réponse est un %s, aucune sauvegarde d'avant", second.Kind)
	}
	bench.source.next(t, agentwire.KindDockerUpdate)
	if steps := bench.deploymentSteps(t); len(steps) != 0 {
		t.Errorf("aucun geste à maillons sans sauvegarde d'avant : %v", steps)
	}
}

// Critère 18 : serve s'arrête pendant la sauvegarde d'avant. La chaîne
// s'arrête avec lui ; la sauvegarde rapportée ensuite ne fait partir aucun
// ordre de déploiement, et rien n'est renvoyé.
func TestR_E3_13_ServeStoppedBetweenTheTwoLinksSendsNothingAgain(t *testing.T) {
	bench := newBackupBeforeBench(t)
	bench.readyDestination(t)
	lifetime, stopServe := context.WithCancel(context.Background())
	deployer := bench.deploy.(*deploy.Service)
	deployer.SetBackupBefore(bench.restic, bench.actions, lifetime)

	bench.redeploy(t, false)
	backup := bench.source.next(t, agentwire.KindResticBackup)
	bench.waitSteps(t, "step.backup_before=running")
	stopServe()
	deployer.WaitBackground()

	bench.succeed(t, backup)
	bench.source.none(t, "serve arrêté entre les deux maillons : ni sauvegarde ni déploiement renvoyés")
	if steps := strings.Join(bench.deploymentSteps(t), " "); steps != "step.backup_before=running" {
		t.Errorf("étapes après l'arrêt : %s, le maillon de l'ordre ne doit pas être parti", steps)
	}
}

// R-E3-12 : une destination dont le témoin a pu effacer sa version est dite
// non verrouillée (locked = 0) avec ce qui a manqué ; la page Sauvegardes en
// tire la bande orange (ExternalDestinations.tsx, LockBand).
func TestR_E3_12_AnUnlockedDestinationIsSaidUnlockedWithItsReason(t *testing.T) {
	bench := &witnessBench{externalBench: newExternalBench(t)}
	destination := bench.createDestination(t)
	if got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{}); got.Code != http.StatusNoContent {
		t.Fatalf("tester la destination : %d %s", got.Code, got.Body.String())
	}
	provision := bench.source.next(t, agentwire.KindResticExternalProvision)
	bench.reportRun(t, agentwire.ActionResult{RunID: provision.RunID, State: agentwire.ActionSucceeded})
	witness := bench.source.next(t, agentwire.KindResticExternalWitness)
	bench.reportRun(t, reportedResult(t, witness.RunID, "witness", agentwire.WitnessVersionDeletable))

	waittest.Until(t, "the verdict", func() bool {
		locked, _, _, _ := bench.verdictOf(t, destination)
		return locked != nil
	})
	locked, _, _, reason := bench.verdictOf(t, destination)
	if *locked || reason != agentwire.WitnessVersionDeletable {
		t.Errorf("locked = %s, raison %q : une version effaçable fait locked = 0 et le dit", flagText(locked), reason)
	}
}
