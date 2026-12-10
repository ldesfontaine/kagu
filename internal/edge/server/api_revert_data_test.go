package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// « Revenir aussi aux données d'avant » (R-VIE-10, R-D2-14, T09-15), joué sur le
// banc de la restauration en place : la version 1 de « cloud » est déployée
// avec ses empreintes, une sauvegarde de son dossier a réussi, puis la
// version 2 l'a remplacée.

const (
	laterSnapshot = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	oldDigest     = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newDigest     = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// readyRevertDataBench : la version 1 tourne, sa sauvegarde a réussi (la
// partie « dossier », l'instantané folderSnapshot), puis la version 2 la
// remplace. Les deux demandes ont l'heure du banc. Les variables déclarées
// entrent dans l'instantané de la version 1.
func readyRevertDataBench(t *testing.T, variables ...directory.Variable) *restoreServiceBench {
	t.Helper()
	bench := deployedRevertDataBench(t, variables...)
	backupID := bench.createServiceBackup(t)
	bench.backUpService(t, backupID, folderSnapshot, func() agentwire.OrderBody { return nextOrder(t, bench.source) })
	ready := &restoreServiceBench{resticBench: bench, backupID: backupID, source: tapOrders(t, bench.source)}
	ready.replaceVersion(t)
	return ready
}

// deployedRevertDataBench : la version 1 de « cloud » tourne, sans aucune
// sauvegarde de son dossier.
func deployedRevertDataBench(t *testing.T, variables ...directory.Variable) *resticBench {
	t.Helper()
	ctx := context.Background()
	bench := readyResticBench(t)
	bench.reconnectSource(t, restoreRights)
	if err := bench.machines.NoteRootDir(ctx, bench.source.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
	// Un agent d'aujourd'hui sait revenir seul : un retour part avec son filet.
	if err := bench.machines.NoteServiceRollbackVersion(ctx, bench.source.AgentID, "1"); err != nil {
		t.Fatal(err)
	}
	bench.serviceID = e2eDeployedServiceWith(t, bench.testServer, bench.source, resticSourceID, "cloud", "29.0.4", agentwire.ImageDigests{"app": oldDigest}, variables...)
	return bench
}

// replaceVersion déploie la version 2 par-dessus la 1 et fait rapporter son
// empreinte : la 1 devient une ancienne version.
func (b *restoreServiceBench) replaceVersion(t *testing.T) {
	t.Helper()
	service, err := b.db.GetDeclaredService(context.Background(), b.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	// Comme e2eDeployedServiceWith : le .env joint pose les variables
	// déclarées (R-D3-8), l'agent n'en rapporte pas les noms.
	body := map[string]any{}
	if len(service.Variables) > 0 {
		env := ""
		for _, variable := range service.Variables {
			env += variable.Name + "=x\n"
		}
		body["env"] = env
	}
	got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/redeploy", body)
	if got.Code != http.StatusCreated {
		t.Fatalf("redeploy: %d %s", got.Code, got.Body.String())
	}
	update := b.source.next(t, agentwire.KindDockerUpdate)
	b.reportRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionSucceeded, Deploy: &agentwire.DeployReport{ImageDigests: agentwire.ImageDigests{"app": newDigest}}})
	waittest.Until(t, "the first release to be superseded", func() bool {
		for _, release := range b.releases(t) {
			if release.Number == 1 && release.State == "superseded" {
				return true
			}
		}
		return false
	})
}

func (b *restoreServiceBench) releases(t *testing.T) []releaseJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID+"/releases", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("releases: %d %s", got.Code, got.Body.String())
	}
	var listed releasesJSON
	decodeAPI(t, got, &listed)
	return listed.Releases
}

// dataRefusalOf : la clé qui grise le second choix de « Revenir » pour la version 1.
func (b *restoreServiceBench) dataRefusalOf(t *testing.T) string {
	t.Helper()
	for _, release := range b.releases(t) {
		if release.Number == 1 {
			if !release.Revertible {
				t.Fatalf("the first release must be revertible: %+v", release)
			}
			return release.RevertDataRefusal
		}
	}
	t.Fatal("no first release")
	return ""
}

// execute écrit dans la base du banc : l'horloge du banc est figée, les heures
// des sauvegardes et des demandes se posent à la main.
func (b *restoreServiceBench) execute(t *testing.T, query string, args ...any) {
	t.Helper()
	writer, err := sql.Open("sqlite", "file:"+filepath.Join(b.state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// countRuns compte les passages de l'historique dont les parties disent ce texte.
func (b *restoreServiceBench) countRuns(t *testing.T, like string) int {
	t.Helper()
	reader, err := sql.Open("sqlite", "file:"+filepath.Join(b.state.Name(), brand.DatabaseFile)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var count int
	if err := reader.QueryRow(`SELECT COUNT(*) FROM restic_runs WHERE parts LIKE ?`, like).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (b *restoreServiceBench) revertWithData(body map[string]any) (code int, text string) {
	got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/revert-with-data", body)
	return got.Code, got.Body.String()
}

// startRevertWithData lance le retour aux données d'avant et rend le sujet de ses
// étapes, celui d'une restauration en place de la sauvegarde du banc.
func (b *restoreServiceBench) startRevertWithData(t *testing.T) string {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.serviceID+"/actions/revert-with-data", map[string]any{"number": 1, "name": "cloud"})
	if got.Code != http.StatusAccepted {
		t.Fatalf("revert with data: %d %s", got.Code, got.Body.String())
	}
	var started revertStartedJSON
	decodeAPI(t, got, &started)
	if started.MachineID != resticSourceID || started.BackupID != b.backupID {
		t.Fatalf("the revert is an in-place restore of the backup of the bench: %+v", started)
	}
	return started.Subject
}

func (b *restoreServiceBench) revertSteps(t *testing.T, subject string) restoreStepsJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, b.restorationsPath(subject), nil)
	if got.Code != http.StatusOK {
		t.Fatalf("revert steps: %d %s", got.Code, got.Body.String())
	}
	var steps restoreStepsJSON
	decodeAPI(t, got, &steps)
	return steps
}

// restorationsPath : les étapes d'un retour se lisent comme celles d'une
// restauration en place, par la route des restaurations de sa sauvegarde.
func (b *restoreServiceBench) restorationsPath(subject string) string {
	return "/api/machines/" + resticSourceID + "/restic-backups/" + b.backupID + "/restorations/" + subject
}

func (b *restoreServiceBench) waitRevertSteps(t *testing.T, subject string, count int) {
	t.Helper()
	waittest.Until(t, "the revert chain to write its steps", func() bool {
		steps := b.revertSteps(t, subject).Steps
		return len(steps) == count && steps[count-1].State != string(step.StateRunning)
	})
}

// R-VIE-10, R-D2-14, critère de T09-15 : revenir aussi aux données d'avant est
// une chaîne dans cet ordre, lu dans gesture_steps : arrêter le service,
// l'instantané de sûreté, restaurer en place les données de la sauvegarde
// d'AVANT le déploiement qui a remplacé la version (ni la plus récente, ni
// l'instantané de sûreté), puis docker.update vers la version, puis la santé.
// Jamais des données restaurées sous un service qui tourne, jamais la version
// déployée avant les données (18-a-la-place-de-raph.md §1.6).
func TestR_VIE_10_RevertWithDataRestoresTheDataOfBeforeThenDeploysTheVersion(t *testing.T) {
	bench := readyRevertDataBench(t)
	// Une sauvegarde plus récente que le déploiement qui a remplacé la version 1
	// n'est pas « d'avant » : le retour ne la restaure pas.
	bench.backUpService(t, bench.backupID, laterSnapshot, func() agentwire.OrderBody { return bench.source.next(t, agentwire.KindResticBackup) })
	bench.execute(t, `UPDATE restic_runs SET finished_at = finished_at - 3600 WHERE id = (SELECT MIN(id) FROM restic_runs)`)
	bench.execute(t, `UPDATE restic_runs SET finished_at = finished_at + 3600 WHERE id = (SELECT MAX(id) FROM restic_runs)`)
	if key := bench.dataRefusalOf(t); key != "" {
		t.Fatalf("a successful backup finished before the deployment that replaced the version: the second choice is open, not %q", key)
	}

	subject := bench.startRevertWithData(t)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.source.none(t, "the safety snapshot before the service is stopped")
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.source.none(t, "the restore before the safety snapshot is taken")
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	var params agentwire.ResticRestoreParams
	if json.Unmarshal(restore.Params, &params) != nil || params.Mode != agentwire.RestoreModeInPlace || params.Trial ||
		len(params.Parts) != 1 || params.Parts[0].Snapshot != folderSnapshot {
		t.Fatalf("the data of before is the pass of before the deployment, by its snapshot: %s", restore.Params)
	}
	if strings.Contains(string(restore.Params), "latest") || strings.Contains(string(restore.Params), safetySnapshot) || strings.Contains(string(restore.Params), laterSnapshot) {
		t.Fatalf("neither latest, nor the safety snapshot, nor a later backup: %s", restore.Params)
	}
	bench.source.none(t, "the version before the data are back")
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	update := bench.source.next(t, agentwire.KindDockerUpdate)
	if !strings.Contains(string(update.Params), oldDigest) {
		t.Fatalf("docker.update goes back to the image of the version, pinned by its digest: %s", update.Params)
	}
	bench.source.none(t, "the health before the version is deployed")
	bench.reportRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionSucceeded, Deploy: &agentwire.DeployReport{ImageDigests: agentwire.ImageDigests{"app": oldDigest}}})
	health := bench.source.next(t, agentwire.KindDockerHealth)
	bench.reportRun(t, agentwire.ActionResult{RunID: health.RunID, State: agentwire.ActionSucceeded})

	bench.waitRevertSteps(t, subject, 5)
	finished := bench.revertSteps(t, subject)
	want := []step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData, step.DeployFiles, step.RestoreHealth}
	for index, key := range want {
		got := finished.Steps[index]
		if got.Key != string(key) || got.State != string(step.StateDone) || got.RunID == nil {
			t.Fatalf("step %d: %+v, want %s done with its run", index, got, key)
		}
	}
	if !finished.Finished || finished.Note != "" {
		t.Fatalf("the chain did all its links: %+v", finished)
	}
	audit := callAPI(bench.Server, http.MethodGet, "/api/audit?limit=500", nil).Body.String()
	for _, want := range []string{"restic_backup.restore", `"mode":"in_place"`, "folder:" + folderSnapshot, `"backup_before":"skipped"`} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit must say %q: %s", want, audit)
		}
	}
}

// R-D2-14 : le second choix s'ouvre quand une sauvegarde réussie du service a
// fini avant la demande du déploiement qui a remplacé la version visée ; sinon il
// est grisé avec la raison, et le geste lui-même refuse sans rien arrêter.
func TestR_D2_14_TheSecondChoiceNeedsABackupFinishedBeforeTheReplacingDeployment(t *testing.T) {
	bench := readyRevertDataBench(t)
	if key := bench.dataRefusalOf(t); key != "" {
		t.Fatalf("a successful backup finished before the replacing deployment: open, not %q", key)
	}
	// La seule sauvegarde est maintenant plus récente que le déploiement.
	bench.execute(t, `UPDATE restic_runs SET finished_at = finished_at + 3600`)
	if key := bench.dataRefusalOf(t); key != "restic.restore_no_point" {
		t.Fatalf("no backup of that time: the choice is greyed with its reason, got %q", key)
	}
	code, text := bench.revertWithData(map[string]any{"number": 1, "name": "cloud"})
	if code != http.StatusConflict || !strings.Contains(text, "restic.restore_no_point") {
		t.Fatalf("revert with data without a backup of that time: %d %s", code, text)
	}
	bench.source.none(t, "a revert that has nothing to restore")
	service, err := bench.db.ResticService(context.Background(), bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("a refusal leaves the service running: %+v %v", service, err)
	}
	// Un rang inconnu n'est la version de personne.
	if code, _ := bench.revertWithData(map[string]any{"number": 9, "name": "cloud"}); code != http.StatusNotFound {
		t.Fatalf("an unknown release: %d", code)
	}
}

// R-VIE-10 : le geste est de niveau 3, le nom du service retapé ; sans lui,
// rien ne part et rien n'est arrêté.
func TestR_VIE_10_WithoutTheNameNothingIsStoppedOrRestored(t *testing.T) {
	bench := readyRevertDataBench(t)
	for _, body := range []map[string]any{
		{"number": 1},
		{"number": 1, "name": ""},
		{"number": 1, "name": "Cloud"},
		{"number": 1, "name": "cloud "},
		{"number": 1, "name": "preprod"},
	} {
		code, text := bench.revertWithData(body)
		if code != http.StatusUnprocessableEntity || !strings.Contains(text, "deploy.revert_name_mismatch") {
			t.Fatalf("%v: %d %s", body, code, text)
		}
	}
	bench.source.none(t, "a revert with data without the typed name")
}

// R-VIE-10, R-A4-2 : un jeton ne revient jamais aux données d'avant : le verbe
// est de niveau 3 au registre, fermé aux jetons avec sa raison ; la route lui
// répond 403 avant le handler, aucune demande n'est déposée, rien ne part.
func TestR_VIE_10_NoTokenRevertsWithTheDataOfBefore(t *testing.T) {
	bench := readyRevertDataBench(t)
	token := bench.issueEveryVerbToken(t, "hostile")
	registered, found := verb.Default.Lookup("service.revert_with_data")
	if !found || registered.Level != 3 || registered.Token || registered.Reason == "" {
		t.Fatalf("service.revert_with_data : %+v (trouvé : %v)", registered, found)
	}
	path := "/api/directory/services/" + bench.serviceID + "/actions/revert-with-data"
	for _, body := range []string{`{"number":1,"name":"cloud"}`, `{}`} {
		if got := bench.bearerCall(http.MethodPost, path, body, token); got.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", body, got.Code, got.Body.String())
		}
	}
	if pending := callAPI(bench.Server, http.MethodGet, "/api/verb-requests", nil).Body.String(); strings.Contains(pending, "revert") {
		t.Fatalf("a request was filed: %s", pending)
	}
	// La lecture des étapes (celle des restaurations) n'est pas non plus ouverte aux jetons.
	if got := bench.bearerCall(http.MethodGet, bench.restorationsPath("restore:"+bench.backupID+":1"), "", token); got.Code != http.StatusForbidden {
		t.Fatalf("a token reads the steps: %d %s", got.Code, got.Body.String())
	}
	// Le premier choix reste ouvert au jeton : revenir à la version seule.
	bench.source.none(t, "a token asking to revert with the data")
}

// R-VIE-10 : un maillon en échec arrête la chaîne. Les données n'ont pas pu
// être restaurées : le service reste arrêté, aucune version n'est déployée par-
// dessus, l'instantané de sûreté est gardé, et l'écran le dit.
func TestR_VIE_10_AFailedRestoreLeavesTheServiceStoppedAndTheSafetySnapshotKept(t *testing.T) {
	bench := readyRevertDataBench(t)
	subject := bench.startRevertWithData(t)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.noted(t, safety)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonRestoreFailed})

	bench.waitRevertSteps(t, subject, 3)
	bench.source.none(t, "a version deployed over data that did not come back")
	steps := bench.revertSteps(t, subject)
	want := []struct {
		key   step.Key
		state step.State
	}{{step.RestoreStop, step.StateDone}, {step.RestoreSafety, step.StateDone}, {step.RestoreData, step.StateFailed}}
	for index, expected := range want {
		if steps.Steps[index].Key != string(expected.key) || steps.Steps[index].State != string(expected.state) {
			t.Fatalf("step %d: %+v, want %s %s", index, steps.Steps[index], expected.key, expected.state)
		}
	}
	if !steps.Finished || steps.Note != "backup.restore_in_place_safety_kept" {
		t.Fatalf("the screen must be told the chain is over, the service stopped and the snapshot kept: %+v", steps)
	}
	service, err := bench.db.ResticService(context.Background(), bench.serviceID)
	if err != nil || service.Life != string(directory.LifeStopped) {
		t.Fatalf("the service must stay stopped: %+v %v", service, err)
	}
	if kept := bench.countRuns(t, "%"+safetySnapshot+"%"); kept != 1 {
		t.Fatalf("the safety snapshot is kept in the history of the backup: %d", kept)
	}
	// Le dépôt est rendu : une sauvegarde peut repartir.
	bench.restic.WaitBackground()
	run := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/actions/run", map[string]any{})
	if run.Code != http.StatusCreated {
		t.Fatalf("the repository must be free after the chain: %d %s", run.Code, run.Body.String())
	}
}

// R-VIE-10, R-VIE-3 : la version a échoué sur les données d'avant. Le filet de
// toute montée l'a ramenée à la version quittée : le service tourne, l'écran ne
// dit pas qu'il reste arrêté, l'instantané de sûreté est gardé.
func TestR_VIE_10_AFailedVersionSaysWhatTheDeploymentLeft(t *testing.T) {
	bench := readyRevertDataBench(t)
	subject := bench.startRevertWithData(t)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.noted(t, safety)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	update := bench.source.next(t, agentwire.KindDockerUpdate)
	bench.reportRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonRolledBackVersion})

	bench.waitRevertSteps(t, subject, 4)
	bench.source.none(t, "a health check after a version that did not start")
	steps := bench.revertSteps(t, subject)
	if !steps.Finished || steps.Note != "backup.restore_in_place_version_failed" {
		t.Fatalf("the screen must say the service is as the deployment left it, not stopped: %+v", steps)
	}
	service, err := bench.db.ResticService(context.Background(), bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRolledBack) {
		t.Fatalf("the safety net took the service back to the version it left: %+v %v", service, err)
	}
	if kept := bench.countRuns(t, "%"+safetySnapshot+"%"); kept != 1 {
		t.Fatalf("the safety snapshot is kept in the history of the backup: %d", kept)
	}
	bench.restic.WaitBackground()
	run := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/actions/run", map[string]any{})
	if run.Code != http.StatusCreated {
		t.Fatalf("the repository must be free after the chain: %d %s", run.Code, run.Body.String())
	}
}

// R-B2-8 (ARB-107) : une source qui n'annonce pas restic.restore au numéro
// courant est refusée avant le premier maillon : le service n'est pas arrêté.
func TestR_B2_8_ARevertWithDataOnAnOldSourceStopsNothing(t *testing.T) {
	bench := readyRevertDataBench(t)
	ctx := context.Background()
	kinds := agentwire.AnnouncedKinds()
	kinds[string(agentwire.KindResticRestore)] = agentwire.ResticRestoreRevision - 1
	if err := bench.machines.NoteOrderKinds(ctx, bench.resticBench.source.AgentID, kinds.Format()); err != nil {
		t.Fatal(err)
	}
	code, text := bench.revertWithData(map[string]any{"number": 1, "name": "cloud"})
	if code != http.StatusConflict || !strings.Contains(text, "action.agent_outdated") {
		t.Fatalf("revert with data: %d %s", code, text)
	}
	bench.source.none(t, "a revert with data on an agent that does not know restic.restore")
	service, err := bench.db.ResticService(ctx, bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("the service must still run: %+v %v", service, err)
	}
}

// R-VIE-10 (ARB-177) : revenir aux données d'avant vers une version dont
// l'instantané nomme une variable obligatoire absente du relevé est refusé
// avant le premier maillon, avec le seul nom de la variable : aucun run
// (docker.stop, restic.restore, docker.update), aucune restauration en place
// ouverte, le service tourne toujours.
func TestR_VIE_10_ARevertWithDataThatNeedsAMissingVariableIsRefusedBeforeRestoring(t *testing.T) {
	bench := readyRevertDataBench(t, typedSecret("SMTP_PASSWORD", true))
	ctx := context.Background()
	runsBefore, err := bench.db.ListActionRuns(ctx, action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	restorationsBefore := bench.countRuns(t, "%")

	refused := callAPI(bench.Server, http.MethodPost, "/api/directory/services/"+bench.serviceID+"/actions/revert-with-data", map[string]any{"number": 1, "name": "cloud"})
	if refused.Code != http.StatusConflict || errorCode(t, refused) != "deploy.variable_missing" {
		t.Fatalf("revert with data: %d %s, want 409 deploy.variable_missing", refused.Code, refused.Body.String())
	}
	var body struct {
		Variables []string `json:"variables"`
	}
	decodeAPI(t, refused, &body)
	if !slices.Equal(body.Variables, []string{"SMTP_PASSWORD"}) {
		t.Errorf("named variables %v, want only the required one", body.Variables)
	}
	runsAfter, err := bench.db.ListActionRuns(ctx, action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(runsAfter) != len(runsBefore) {
		t.Errorf("a refused revert wrote %d runs", len(runsAfter)-len(runsBefore))
	}
	bench.source.none(t, "a revert with data that needs a missing variable")
	if got := bench.countRuns(t, "%"); got != restorationsBefore {
		t.Errorf("an in-place restoration was opened: %d runs of backups, %d before", got, restorationsBefore)
	}
	service, err := bench.db.ResticService(ctx, bench.serviceID)
	if err != nil || service.Life != string(directory.LifeRunning) {
		t.Fatalf("the service must still run: %+v %v", service, err)
	}
	// Le dépôt est libre : aucune restauration en place ne le tient.
	run := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/restic-backups/"+bench.backupID+"/actions/run", map[string]any{})
	if run.Code != http.StatusCreated {
		t.Fatalf("the repository must be free: %d %s", run.Code, run.Body.String())
	}
}

// R-VIE-10 : les étapes d'un retour ne se lisent que par la sauvegarde qu'il
// restaure ; le sujet d'une autre sauvegarde, ou celui d'un déploiement, n'est
// pas le sien.
func TestR_VIE_10_TheStepsOfAnotherSubjectAreNotThisBackups(t *testing.T) {
	bench := readyRevertDataBench(t)
	for _, subject := range []string{"restore:rb_other:1", "revert:" + bench.serviceID + ":1", "deploy:" + bench.serviceID + ":1"} {
		got := callAPI(bench.Server, http.MethodGet, bench.restorationsPath(subject), nil)
		if got.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", subject, got.Code, got.Body.String())
		}
	}
}

// R-SAUV-7, critère de T09-15 : quand le déploiement qui a remplacé la version
// a commencé par sa sauvegarde d'avant (T09-11), les données d'avant sont
// celles de ce passage, trouvé par le run du premier maillon de sa chaîne,
// même si l'horloge de l'agent a daté sa fin après la demande ; pas une
// sauvegarde plus ancienne trouvée par le temps.
func TestR_SAUV_7_TheDataOfBeforeAreThoseOfTheBackupBeforeTheDeployment(t *testing.T) {
	bench := readyRevertDataBench(t)
	bench.backUpService(t, bench.backupID, laterSnapshot, func() agentwire.OrderBody { return bench.source.next(t, agentwire.KindResticBackup) })
	bench.execute(t, `UPDATE restic_runs SET finished_at = finished_at - 3600 WHERE id = (SELECT MIN(id) FROM restic_runs)`)
	bench.execute(t, `UPDATE restic_runs SET finished_at = finished_at + 3600 WHERE id = (SELECT MAX(id) FROM restic_runs)`)
	// La chaîne du déploiement de la version 2 : la sauvegarde d'avant (le
	// dernier passage), puis l'ordre de la version.
	bench.execute(t, `
		INSERT INTO gesture_steps (subject, position, key, state, detail, at, source_addr, run_id)
		SELECT 'chain:deploy:' || ? || ':1', 0, ?, 'done', '', 0, NULL, run_id FROM restic_runs WHERE id = (SELECT MAX(id) FROM restic_runs)`,
		bench.serviceID, string(step.DeployBackupBefore))
	bench.execute(t, `
		INSERT INTO gesture_steps (subject, position, key, state, detail, at, source_addr, run_id)
		SELECT 'chain:deploy:' || ? || ':1', 1, ?, 'done', '', 0, NULL, run_id FROM service_releases WHERE service_id = ? AND number = 2`,
		bench.serviceID, string(step.DeployFiles), bench.serviceID)
	if key := bench.dataRefusalOf(t); key != "" {
		t.Fatalf("the backup before the replacing deployment opens the second choice, not %q", key)
	}

	bench.startRevertWithData(t)
	stop := bench.source.next(t, agentwire.KindDockerStop)
	bench.reportRun(t, agentwire.ActionResult{RunID: stop.RunID, State: agentwire.ActionSucceeded})
	safety := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: safety.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(safetySnapshot)})
	restore := bench.source.next(t, agentwire.KindResticRestore)
	var params agentwire.ResticRestoreParams
	if json.Unmarshal(restore.Params, &params) != nil || len(params.Parts) != 1 || params.Parts[0].Snapshot != laterSnapshot {
		t.Fatalf("the data of before are those of the backup before the deployment: %s", restore.Params)
	}
	bench.reportRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonRestoreFailed})
	bench.restic.WaitBackground()
}

// R-VIE-10 : le plan de déploiement porte la raison qui grise « Revenir aussi
// aux données » pour la version active, la même que la liste des versions.
func TestR_VIE_10_ThePlanCarriesTheDataRefusalOfTheActive(t *testing.T) {
	bench := &restoreServiceBench{resticBench: deployedRevertDataBench(t)}
	bench.source = tapOrders(t, bench.resticBench.source)
	got := callAPI(bench.Server, http.MethodPost, "/api/directory/services/"+bench.serviceID+"/actions/redeploy", map[string]any{})
	if got.Code != http.StatusCreated {
		t.Fatalf("redeploy: %d %s", got.Code, got.Body.String())
	}
	update := bench.source.next(t, agentwire.KindDockerUpdate)
	bench.reportRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonUnhealthyKept})

	plan := callAPI(bench.Server, http.MethodGet, "/api/directory/services/"+bench.serviceID+"/deploy-plan", nil)
	if plan.Code != http.StatusOK {
		t.Fatalf("deploy-plan: %d %s", plan.Code, plan.Body.String())
	}
	var planned deployPlanJSON
	decodeAPI(t, plan, &planned)
	active := planned.ActiveRelease
	if active == nil || active.Number != 1 || !active.Revertible {
		t.Fatalf("the first release must stay active and revertible: %+v", active)
	}
	if active.RevertDataRefusal != "restic.restore_no_point" {
		t.Fatalf("plan refusal = %q, want restic.restore_no_point", active.RevertDataRefusal)
	}
	if listed := bench.dataRefusalOf(t); active.RevertDataRefusal != listed {
		t.Fatalf("plan refusal %q differs from the list's %q", active.RevertDataRefusal, listed)
	}
}
