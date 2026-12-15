package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	folderSnapshot = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	safetySnapshot = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	restoreRights  = "observe,restic.produce,restic.restore,docker.deploy,docker.update,files.write=/srv/workspace"
)

// restoreServiceBench : la source tient restic.restore, files.write et de quoi
// arrêter un service ; son service est déployé (il tourne), sa sauvegarde a
// réussi une fois et rapporté l'instantané de son dossier.
type restoreServiceBench struct {
	*resticBench
	backupID string
	source   *orderTap
}

func readyRestoreServiceBench(t *testing.T) *restoreServiceBench {
	t.Helper()
	bench := readyResticBench(t)
	bench.reconnectSource(t, restoreRights)
	if err := bench.machines.NoteRootDir(context.Background(), bench.source.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
	bench.serviceID = e2eDeployedService(t, bench.testServer, bench.source, resticSourceID, "cloud", "29.0.4")
	backupID := bench.createServiceBackup(t)
	bench.backUpService(t, backupID, folderSnapshot, func() agentwire.OrderBody { return nextOrder(t, bench.source) })
	return &restoreServiceBench{resticBench: bench, backupID: backupID, source: tapOrders(t, bench.source)}
}

// backUpService lance la sauvegarde et fait rapporter à la source qu'elle a
// réussi, avec l'instantané de son dossier ; nextOrder lit l'ordre qui lui
// part (le flux de la source, ou son robinet).
func (b *resticBench) backUpService(t *testing.T, backupID, snapshot string, nextOrder func() agentwire.OrderBody) {
	t.Helper()
	run := callAPI(b.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+backupID+"/actions/run", map[string]any{})
	if run.Code != http.StatusCreated {
		t.Fatalf("run: %d %s", run.Code, run.Body.String())
	}
	order := nextOrder()
	b.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(snapshot)})
	// Le dépôt est libéré derrière le rapport, quand le suivi du passage finit :
	// sans cette attente, le premier geste d'un test peut prendre 409 sous charge.
	b.restic.WaitBackground()
}

// backupReport : ce que la source rapporte d'une sauvegarde de service réussie,
// l'instantané de chaque partie compris.
func backupReport(folder string) *agentwire.ResticRunReport {
	return &agentwire.ResticRunReport{
		Path: agentwire.ResticPathDirect, Reason: agentwire.ResticReachable, SnapshotID: folder, BytesAdded: 4096,
		Parts: []agentwire.ResticPartReport{{Kind: agentwire.ResticPartFolder, State: agentwire.ResticPartOK, BytesAdded: 4096, SnapshotID: folder}},
	}
}

func (b *restoreServiceBench) post(body map[string]any) *httptest.ResponseRecorder {
	return callAPI(b.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+b.backupID+"/actions/restore", body)
}

func (b *restoreServiceBench) postInPlace(body map[string]any) *httptest.ResponseRecorder {
	return callAPI(b.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+b.backupID+"/actions/restore-in-place", body)
}

func (b *restoreServiceBench) steps(t *testing.T, subject string) []restoreStepJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, "/api/machines/"+resticSourceID+"/restic-backups/"+b.backupID+"/restorations/"+subject, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("steps: %d %s", got.Code, got.Body.String())
	}
	var steps restoreStepsJSON
	decodeAPI(t, got, &steps)
	return steps.Steps
}

// R-E3-9 : restaurer en place demande le nom du service, jamais autre chose ;
// sans lui, rien ne part, et les données ne bougent pas.
func TestR_E3_9_WithoutTheNameNothingIsOverwritten(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	for _, body := range []map[string]any{
		{},
		{"name": ""},
		{"name": "Cloud"},
		{"name": "cloud "},
		{"name": "preprod"},
	} {
		got := bench.postInPlace(body)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "restic.restore_name_mismatch" {
			t.Fatalf("%v: %d %s", body, got.Code, got.Body.String())
		}
	}
	bench.source.none(t, "a restore in place without the typed name")
}

// R-E3-9 : l'ordre de la restauration en place est celui de R-VIE-10 pour la
// restauration seule, et chaque maillon est une étape cochée : le service
// s'arrête, l'instantané de sûreté est pris, les données reviennent (par
// l'identifiant de l'instantané rapporté, jamais « latest »), le service
// repart. L'instantané de sûreté part AVANT l'ordre qui écrase.
func TestR_E3_9_TheSafetySnapshotIsTakenBeforeAnythingIsOverwritten(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)

	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	var backup agentwire.ResticBackupParams
	if json.Unmarshal(safety.Params, &backup) != nil || len(backup.Databases) != 0 || backup.Service == "" {
		t.Fatalf("the safety snapshot is of the folder, without the export of a stopped database: %s", safety.Params)
	}
	// Tant que l'instantané de sûreté n'a pas réussi, rien n'écrase.
	bench.source.none(t, "the restore before its safety snapshot")
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	var params agentwire.ResticRestoreParams
	if json.Unmarshal(restore.Params, &params) != nil || params.Mode != agentwire.RestoreModeInPlace || params.Trial ||
		len(params.Parts) != 1 || params.Parts[0].Snapshot != folderSnapshot || params.Service == "" {
		t.Fatalf("restore params %s", restore.Params)
	}
	if strings.Contains(string(restore.Params), "latest") || params.Parts[0].Snapshot == safetySnapshot {
		t.Fatalf("the restore must name the snapshot of the pass, not the safety one: %s", restore.Params)
	}
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	start := bench.source.next(t, agentwire.KindDockerStart)
	bench.reportRun(t, agentwire.ActionResult{RunID: start.RunID, State: agentwire.ActionSucceeded})
	health := bench.source.next(t, agentwire.KindDockerHealth)
	bench.reportRun(t, agentwire.ActionResult{RunID: health.RunID, State: agentwire.ActionSucceeded})

	bench.waitSteps(t, started.Subject, 5)
	got = callAPI(bench.Server, http.MethodGet, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/restorations/"+started.Subject, nil)
	var finished restoreStepsJSON
	decodeAPI(t, got, &finished)
	if !finished.Finished {
		t.Fatalf("the chain did all its links, the screen must be told it is finished: %+v", finished)
	}
	steps := finished.Steps
	want := []step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData, step.RestoreStart, step.RestoreHealth}
	for index, key := range want {
		if steps[index].Key != string(key) || steps[index].State != string(step.StateDone) || steps[index].RunID == nil {
			t.Fatalf("step %d: %+v, want %s done with its run", index, steps[index], key)
		}
	}
}

// R-E3-9 (T09-16) : la santé est jugée après « Service relancé », par l'ordre
// docker.health sur le service (donc sous le verrou du service, R-D1-6). Mauvaise :
// la chaîne s'arrête, l'étape est rouge, rien ne suit (le service n'est ni
// arrêté ni relancé de nouveau), l'écran le dit.
func TestR_E3_9_AnUnhealthyServiceStopsTheChainAndIsLeftAsItIs(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	start := bench.source.next(t, agentwire.KindDockerStart)
	bench.reportRun(t, agentwire.ActionResult{RunID: start.RunID, State: agentwire.ActionSucceeded})
	health := bench.source.next(t, agentwire.KindDockerHealth)
	var healthParams agentwire.ServiceParams
	if json.Unmarshal(health.Params, &healthParams) != nil || healthParams.ServiceID != bench.serviceID {
		t.Fatalf("the health order must carry the service, or the lock lets another gesture in: %s", health.Params)
	}
	bench.reportRun(t, agentwire.ActionResult{RunID: health.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonServiceUnhealthy})

	bench.waitSteps(t, started.Subject, 5)
	bench.source.none(t, "an order after an unhealthy service")
	steps := bench.steps(t, started.Subject)
	last := steps[len(steps)-1]
	if last.Key != string(step.RestoreHealth) || last.State != string(step.StateFailed) {
		t.Fatalf("steps %+v: the health step must be red", steps)
	}
	got = callAPI(bench.Server, http.MethodGet, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/restorations/"+started.Subject, nil)
	var finished restoreStepsJSON
	decodeAPI(t, got, &finished)
	if !finished.Finished || finished.Note != "backup.restore_in_place_unhealthy" {
		t.Fatalf("the screen must be told the chain is over and why: %+v", finished)
	}
	service, err := bench.db.ResticService(context.Background(), bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("the service is left as it is, running: %+v %v", service, err)
	}
}

// Un maillon en échec arrête la chaîne : l'instantané de sûreté a échoué, rien
// n'écrase, le service reste arrêté, aucun ordre ne suit.
func TestR_E3_9_AFailedLinkStopsTheChainAndTheServiceStaysStopped(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonResticFailed})

	bench.waitSteps(t, started.Subject, 2)
	bench.source.none(t, "a restore after a failed safety snapshot, or a restart")
	steps := bench.steps(t, started.Subject)
	if len(steps) != 2 || steps[0].State != string(step.StateDone) || steps[1].Key != string(step.RestoreSafety) || steps[1].State != string(step.StateFailed) {
		t.Fatalf("steps %+v", steps)
	}
}

// laterThanTheOtherRuns : l'horloge du banc est figée, tous les ordres y ont
// la même seconde ; en marche, l'instantané de sûreté suit l'arrêt.
func (b *restoreServiceBench) laterThanTheOtherRuns(t *testing.T, runID string) {
	t.Helper()
	writer, err := sql.Open("sqlite", "file:"+filepath.Join(b.state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec(`UPDATE action_runs SET requested_at = requested_at + 60 WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}
}

// R-D2-10 : l'instantané de sûreté d'une restauration en place est aussi un
// restic.backup du service ; raté, il n'est pas la sauvegarde d'avant d'un
// déploiement : le plan ne la rend pas.
func TestR_D2_10_AFailedSafetySnapshotIsNotTheBackupBefore(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonResticFailed})
	bench.waitSteps(t, started.Subject, 2)
	bench.laterThanTheOtherRuns(t, safety.RunID)

	var plan deployPlanJSON
	decodeAPI(t, callAPI(bench.Server, http.MethodGet, "/api/directory/services/"+bench.serviceID+"/deploy-plan", nil), &plan)
	if plan.BackupBeforeFailed != nil {
		t.Errorf("l'instantané de sûreté raté n'est pas la sauvegarde d'avant : %+v", plan.BackupBeforeFailed)
	}
}

// R-VIE-10 : l'ordre des maillons se lit dans gesture_steps (arrêter, sûreté,
// données), et un échec des données arrête la chaîne : le service reste arrêté,
// aucune relance ne suit, l'instantané de sûreté est gardé.
func TestR_VIE_10_AFailedRestoreLeavesTheServiceStoppedWithoutRestart(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonRestoreFailed})

	bench.waitSteps(t, started.Subject, 3)
	bench.source.none(t, "a restart after a failed restore")
	want := []struct {
		key   step.Key
		state step.State
	}{{step.RestoreStop, step.StateDone}, {step.RestoreSafety, step.StateDone}, {step.RestoreData, step.StateFailed}}
	steps := bench.steps(t, started.Subject)
	for index, expected := range want {
		if steps[index].Key != string(expected.key) || steps[index].State != string(expected.state) {
			t.Fatalf("step %d: %+v, want %s %s", index, steps[index], expected.key, expected.state)
		}
	}
	service, err := bench.db.ResticService(context.Background(), bench.serviceID)
	if err != nil || service.Life != string(directory.LifeStopped) {
		t.Fatalf("the service must stay stopped: %+v %v", service, err)
	}
}

// R-SAUV-4 : restaurer en place est un geste de niveau 3, à la personne seule.
// Le registre le dit (niveau 3, fermé aux jetons, avec sa raison) ; un jeton
// qui appelle sa route reçoit 403 de la liste blanche, avant le handler, et
// rien ne part.
func TestR_SAUV_4_NoTokenRestoresInPlace(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	token := bench.issueEveryVerbToken(t, "hostile")
	inPlace, found := verb.Default.Lookup("restic.backup.restore_in_place")
	if !found || inPlace.Level != 3 || inPlace.Token || inPlace.Reason == "" {
		t.Fatalf("restic.backup.restore_in_place : %+v (trouvé : %v)", inPlace, found)
	}
	path := "/api/machines/" + resticSourceID + "/restic-backups/" + bench.backupID + "/actions/restore-in-place"
	for _, body := range []string{`{"name":"cloud"}`, `{}`} {
		got := bench.bearerCall(http.MethodPost, path, body, token)
		if got.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if pending := callAPI(bench.Server, http.MethodGet, "/api/verb-requests", nil).Body.String(); strings.Contains(pending, "name") {
		t.Fatalf("a request was filed: %s", pending)
	}
	bench.source.none(t, "a token asking to restore in place")
}

// Critère 7 : la demande d'un jeton pour restic.backup.restore qui porterait
// in_place est refusée au dépôt comme champ inconnu : le corps du verbe ne le
// compte pas, et readVerbBody est le seul chemin d'admission.
func TestR_SAUV_4_ARequestCarryingInPlaceIsRefusedAtFiling(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	token := bench.issueEveryVerbToken(t, "hostile")
	path := "/api/machines/" + resticSourceID + "/restic-backups/" + bench.backupID + "/actions/restore"
	for _, body := range []string{`{"in_place":true,"name":"cloud"}`, `{"trial":true,"in_place":true}`} {
		got := bench.bearerCall(http.MethodPost, path, body, token)
		if got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if pending := callAPI(bench.Server, http.MethodGet, "/api/verb-requests", nil).Body.String(); strings.Contains(pending, "in_place") {
		t.Fatalf("a request carrying in_place was filed: %s", pending)
	}
	bench.source.none(t, "a request carrying in_place")
}

// R-SAUV-4 : par défaut on restaure à côté ; le jeton peut demander l'essai
// (niveau 2 : une demande), jamais l'écrasement.
func TestR_SAUV_4_ATokenMayAskForTheTrialButTheOperatorConfirmsIt(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	token := bench.issueEveryVerbToken(t, "hostile")
	base := "/api/machines/" + resticSourceID + "/restic-backups/" + bench.backupID + "/actions/restore"
	got := bench.bearerCall(http.MethodPost, base, `{"trial":true}`, token)
	if got.Code != http.StatusAccepted {
		t.Fatalf("trial by token: %d %s", got.Code, got.Body.String())
	}
	bench.source.none(t, "a request that waits for the operator")
}

// waitSteps attend que la chaîne ait écrit ses étapes et que la dernière soit finie.
func (b *restoreServiceBench) waitSteps(t *testing.T, subject string, count int) {
	t.Helper()
	waittest.Until(t, "the chain to finish its steps", func() bool {
		steps := b.steps(t, subject)
		return len(steps) == count && steps[count-1].State != string(step.StateRunning)
	})
}

// R-E3-20 : l'essai envoie un seul ordre à la source, à côté, à l'essai, par
// l'instantané de chaque partie ; il n'arrête rien, ne prend aucun instantané
// de sûreté, et l'audit dit le mode et les instantanés.
func TestR_E3_20_TheTrialIsOneOrderBesideAndStopsNothing(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := bench.post(map[string]any{"trial": true})
	if got.Code != http.StatusCreated {
		t.Fatalf("trial: %d %s", got.Code, got.Body.String())
	}
	order := bench.source.next(t, agentwire.KindResticRestore)
	var params agentwire.ResticRestoreParams
	if json.Unmarshal(order.Params, &params) != nil || params.Mode != agentwire.RestoreModeBeside || !params.Trial ||
		len(params.Parts) != 1 || params.Parts[0].Snapshot != folderSnapshot || len(order.Secret) != 0 {
		t.Fatalf("trial params %s", order.Params)
	}
	bench.source.none(t, "anything else than the trial order")
	audit := callAPI(bench.Server, http.MethodGet, "/api/audit?limit=500", nil).Body.String()
	for _, want := range []string{"restic_backup.restore", `"mode":"trial"`, "folder:" + folderSnapshot} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit lacks %q", want)
		}
	}
}

// Un passage sans l'identifiant de ses parties (d'avant le champ) ne se
// restaure ni en place ni à l'essai : refusé avec sa raison, rien ne part, le
// service n'est pas arrêté.
func TestR_E3_9_APassWithoutPartSnapshotsIsNotRestored(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	// Un nouveau passage réussi, sans identifiant de partie.
	if got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/actions/run", map[string]any{}); got.Code != http.StatusCreated {
		t.Fatalf("run: %d %s", got.Code, got.Body.String())
	}
	run := bench.source.next(t, agentwire.KindResticBackup)
	old := backupReport(folderSnapshot)
	old.Parts[0].SnapshotID = ""
	bench.reportRun(t, agentwire.ActionResult{RunID: run.RunID, State: agentwire.ActionSucceeded, Restic: old})

	for name, got := range map[string]*httptest.ResponseRecorder{
		"in place": bench.postInPlace(map[string]any{"name": "cloud"}),
		"trial":    bench.post(map[string]any{"trial": true}),
	} {
		if got.Code != http.StatusConflict || errorCode(t, got) != "restic.restore_no_snapshot" {
			t.Fatalf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	bench.source.none(t, "a restore of a pass that did not say its snapshots")
}

// La sauvegarde doit exister et être celle de la source : une inconnue est un 404.
func TestR_E3_9_OnlyAKnownBackupRestoresInPlaceOrOnTrial(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/no-such-backup/actions/restore", map[string]any{"trial": true})
	if got.Code != http.StatusNotFound {
		t.Fatalf("unknown backup: %d %s", got.Code, got.Body.String())
	}
}

// Les étapes d'une restauration ne se lisent que par la sauvegarde qui les a
// lancées : le sujet d'une autre est un 404.
func TestR_E3_9_TheStepsOfAnotherBackupAreNotReadable(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	got := callAPI(bench.Server, http.MethodGet, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/restorations/restore:other:1", nil)
	if got.Code != http.StatusNotFound {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
}

// startRefused vérifie que le service, arrêté le temps d'une restauration en
// place, ne se relance ni par l'opérateur ni par un jeton qui porte service.start.
func (b *restoreServiceBench) startRefused(t *testing.T, token, when string) {
	t.Helper()
	path := "/api/directory/services/" + b.serviceID + "/actions/start"
	calls := map[string]*httptest.ResponseRecorder{
		"operator": callAPI(b.Server, http.MethodPost, path, map[string]any{}),
		"token":    b.bearerCall(http.MethodPost, path, `{}`, token),
	}
	for who, got := range calls {
		if got.Code != http.StatusConflict || errorCode(t, got) != "deploy.service_busy" {
			t.Fatalf("%s, %s: %d %s", who, when, got.Code, got.Body.String())
		}
	}
	b.source.none(t, "a docker.start while "+when)
}

// R-VIE-5, R-D1-6 : un seul geste à la fois par service, la chaîne entière
// comprise. Pendant l'instantané de sûreté et pendant la restauration, le
// service est arrêté mais tenu : aucun geste ne le relance sous un dossier que
// l'agent renomme puis efface (ARB-93).
func TestR_VIE_5_NoGestureStartsTheServiceWhileItIsRestoredInPlace(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	token, _, err := bench.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "relanceur", Scope: apitoken.ScopeWrite, Verbs: []string{verb.StartService}})
	if err != nil {
		t.Fatal(err)
	}
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	var started restoreSubjectJSON
	decodeAPI(t, got, &started)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})

	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.startRefused(t, token, "the safety snapshot is taken")
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})

	restore := bench.source.next(t, agentwire.KindResticRestore)
	bench.startRefused(t, token, "the data is restored")
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})

	start := bench.source.next(t, agentwire.KindDockerStart)
	bench.reportRun(t, agentwire.ActionResult{RunID: start.RunID, State: agentwire.ActionSucceeded})

	health := bench.source.next(t, agentwire.KindDockerHealth)
	// Relancé, le service tourne : c'est « arrêter » que le verrou doit refuser.
	stopped := callAPI(bench.Server, http.MethodPost, "/api/directory/services/"+bench.serviceID+"/actions/stop", map[string]any{})
	if stopped.Code != http.StatusConflict || errorCode(t, stopped) != "deploy.service_busy" {
		t.Fatalf("a stop while the health is judged: %d %s", stopped.Code, stopped.Body.String())
	}
	bench.source.none(t, "a docker.stop while the health is judged")
	bench.reportRun(t, agentwire.ActionResult{RunID: health.RunID, State: agentwire.ActionSucceeded})
	bench.waitSteps(t, started.Subject, 5)
}

// R-B2-8 (T09-16) : un agent qui n'annonce pas docker.health est refusé avant
// la chaîne : le service ne serait pas arrêté pour apprendre au dernier maillon
// que sa santé ne se juge pas. L'essai, qui ne juge pas la santé, passe.
func TestR_B2_8_AnAgentWithoutHealthIsRefusedBeforeTheServiceIsStopped(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	ctx := context.Background()
	kinds := agentwire.AnnouncedKinds()
	delete(kinds, string(agentwire.KindDockerHealth))
	if err := bench.machines.NoteOrderKinds(ctx, bench.resticBench.source.AgentID, kinds.Format()); err != nil {
		t.Fatal(err)
	}
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusConflict || errorCode(t, got) != "action.agent_outdated" {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	bench.source.none(t, "a stop on an agent that cannot judge the health afterwards")
	service, err := bench.db.ResticService(ctx, bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("the service must still run: %+v %v", service, err)
	}
	if trial := bench.post(map[string]any{"trial": true}); trial.Code != http.StatusCreated {
		t.Fatalf("trial: %d %s", trial.Code, trial.Body.String())
	}
}

// R-B2-8 : une source dont l'agent n'annonce pas restic.restore@2 est refusée
// avant la chaîne : ni arrêt ni instantané de sûreté, le service tourne encore.
// L'essai passe par le même juge.
func TestR_B2_8_AnOldSourceIsRefusedBeforeTheServiceIsStopped(t *testing.T) {
	bench := readyRestoreServiceBench(t)
	ctx := context.Background()
	kinds := agentwire.AnnouncedKinds()
	kinds[string(agentwire.KindResticRestore)] = agentwire.ResticRestoreRevision - 1
	if err := bench.machines.NoteOrderKinds(ctx, bench.resticBench.source.AgentID, kinds.Format()); err != nil {
		t.Fatal(err)
	}
	got := bench.postInPlace(map[string]any{"name": "cloud"})
	if got.Code != http.StatusConflict || errorCode(t, got) != "action.agent_outdated" {
		t.Fatalf("restore in place: %d %s", got.Code, got.Body.String())
	}
	bench.source.none(t, "a restore in place on an agent that does not know restic.restore@2")
	service, err := bench.db.ResticService(ctx, bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("the service must still run: %+v %v", service, err)
	}
	trial := bench.post(map[string]any{"trial": true})
	if trial.Code != http.StatusConflict || errorCode(t, trial) != "action.agent_outdated" {
		t.Fatalf("trial: %d %s", trial.Code, trial.Body.String())
	}
	bench.source.none(t, "a trial on an agent that does not know restic.restore@2")
}
