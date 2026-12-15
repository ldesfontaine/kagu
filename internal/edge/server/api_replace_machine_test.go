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
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// « Remplacer par cette machine » (R-E3-11, R-OBJ-12, critères 9, 10 et 18
// d'E3), joué sur le banc des destinations externes : la source « vps » a
// sauvegardé son service chez la destination, puis se tait ; la cible « nas »
// prend sa place.

const replaceTargetRights = "observe,restic.produce,restic.restore,docker.deploy,docker.update,files.write=/srv/workspace"

// replaceBench : la sauvegarde externe du service a un passage restaurable
// (l'instantané de son dossier rapporté), puis la source se déconnecte.
type replaceBench struct {
	*externalBench
	target *orderTap
}

func newReplaceBench(t *testing.T) *replaceBench {
	t.Helper()
	return newReplaceBenchRights(t, replaceTargetRights)
}

// newReplaceBenchRights : le même banc, la cible aux droits donnés.
func newReplaceBenchRights(t *testing.T, targetRights string) *replaceBench {
	t.Helper()
	bench := newExternalBenchRights(t, "observe,restic.produce,docker.deploy,docker.update", targetRights)
	ctx := context.Background()
	for _, session := range []*machine.Session{bench.resticBench.source, bench.resticBench.target} {
		if err := bench.machines.NoteRootDir(ctx, session.AgentID, "/srv/workspace"); err != nil {
			t.Fatal(err)
		}
	}
	if err := bench.directory.SetServiceLife(ctx, bench.serviceID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
	bench.readyDestination(t)
	passed := bench.night(t)
	backup := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: backup.RunID, State: agentwire.ActionSucceeded, Restic: backupReport(folderSnapshot)})
	retain := bench.source.next(t, agentwire.KindResticRetain)
	bench.reportRun(t, agentwire.ActionResult{RunID: retain.RunID, State: agentwire.ActionSucceeded})
	bench.verified(t)
	passed()
	bench.restic.WaitBackground()
	bench.machines.Disconnect(bench.resticBench.source)
	return &replaceBench{externalBench: bench, target: tapOrders(t, bench.resticBench.target)}
}

func (b *replaceBench) replace(t *testing.T, name string) replacementJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/actions/replace", map[string]any{"by": resticTargetID, "name": name})
	if got.Code != http.StatusAccepted {
		t.Fatalf("remplacer : %d %s", got.Code, got.Body.String())
	}
	var replaced replacementJSON
	decodeAPI(t, got, &replaced)
	return replaced
}

// provisioned joue le premier maillon : le dépôt de la machine perdue ouvert à
// la cible.
func (b *replaceBench) provisioned(t *testing.T) {
	t.Helper()
	provision := b.target.next(t, agentwire.KindResticExternalProvision)
	b.reportTargetRun(t, agentwire.ActionResult{RunID: provision.RunID, State: agentwire.ActionSucceeded})
}

// R-E3-11, critères 9 et 10 : le service passe sur la cible avec son
// identifiant et son dossier ; data/ et .env reviennent du dépôt de la machine
// perdue (l'instantané rapporté, jamais « latest »), et seulement ensuite part
// docker.update, sans .env ni secret : aucun secret n'est tiré
// (secret_would_orphan_data ne peut pas apparaître).
func TestR_E3_11_ReplaceRestoresTheDataThenUpdatesWithoutASecret(t *testing.T) {
	bench := newReplaceBench(t)
	before, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	replaced := bench.replace(t, "vps")
	if replaced.Subjects[bench.serviceID] == "" || len(replaced.NotRestored) != 0 {
		t.Fatalf("le service sauvegardé doit être restauré : %+v", replaced)
	}

	bench.provisioned(t)
	restore := bench.target.next(t, agentwire.KindResticRestore)
	var params agentwire.ResticRestoreParams
	if json.Unmarshal(restore.Params, &params) != nil || params.Mode != agentwire.RestoreModeReplace ||
		len(params.Parts) != 1 || params.Parts[0].Snapshot != folderSnapshot || params.Service != before.Folder {
		t.Fatalf("restauration : %s", restore.Params)
	}
	bench.target.none(t, "docker.update avant la fin de la restauration")
	bench.reportTargetRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})

	update := bench.target.next(t, agentwire.KindDockerUpdate)
	var docker agentwire.DockerParams
	if json.Unmarshal(update.Params, &docker) != nil || docker.EnvChange != nil || len(update.Secret) != 0 {
		t.Fatalf("docker.update porte un .env ou un secret : %s (secret %d octets)", update.Params, len(update.Secret))
	}
	if strings.Contains(string(update.Params), "secret_would_orphan_data") {
		t.Fatalf("un secret tiré : %s", update.Params)
	}
	bench.reportTargetRun(t, agentwire.ActionResult{RunID: update.RunID, State: agentwire.ActionSucceeded})

	after, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID || after.MachineID != resticTargetID || after.Folder != before.Folder {
		t.Fatalf("après le remplacement : %+v, avant : %+v", after, before)
	}
}

// Critère 18 : serve s'arrête entre la restauration et docker.update. La
// chaîne s'arrête avec lui ; la restauration rapportée ensuite ne fait partir
// aucun ordre, et rien n'est renvoyé.
func TestR_E3_11_ServeStoppedBetweenTwoLinksSendsNothingAgain(t *testing.T) {
	bench := newReplaceBench(t)
	lifetime, stopServe := context.WithCancel(context.Background())
	bench.restic.SetLifetime(lifetime)
	bench.replace(t, "vps")
	bench.provisioned(t)
	restore := bench.target.next(t, agentwire.KindResticRestore)
	stopServe()
	bench.restic.WaitBackground()

	bench.reportTargetRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	bench.target.none(t, "serve arrêté entre deux maillons : ni restauration ni docker.update renvoyés")
}

// R-E3-11 : une restauration en échec arrête la chaîne : aucun docker.update ne
// part sur un dossier sans ses données.
func TestR_E3_11_AFailedRestoreSendsNoUpdate(t *testing.T) {
	bench := newReplaceBench(t)
	bench.replace(t, "vps")
	bench.provisioned(t)
	restore := bench.target.next(t, agentwire.KindResticRestore)
	bench.reportTargetRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonPathExists})
	bench.target.none(t, "une restauration en échec")
}

// R-E3-11 : rien ne part ni ne change de machine sans le nom exact de la
// machine perdue, ni tant qu'elle répond.
func TestR_E3_11_ReplaceAsksTheExactNameOfAnOfflineMachine(t *testing.T) {
	bench := newReplaceBench(t)
	for _, name := range []string{"", "VPS", "nas"} {
		got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/actions/replace", map[string]any{"by": resticTargetID, "name": name})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "restic.replace_name_mismatch" {
			t.Fatalf("%q : %d %s", name, got.Code, got.Body.String())
		}
	}
	bench.target.none(t, "un nom faux")
	service, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil || service.MachineID != resticSourceID {
		t.Fatalf("le service a changé de machine sans geste : %+v %v", service, err)
	}
	if _, err := bench.machines.Connect(context.Background(), mustMachine(t, bench.externalBench, resticSourceID), "192.0.2.21", "v0.0.1", "observe", "", "", ""); err != nil {
		t.Fatal(err)
	}
	got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/actions/replace", map[string]any{"by": resticTargetID, "name": "vps"})
	if got.Code != http.StatusConflict || errorCode(t, got) != "restic.replace_lost_online" {
		t.Fatalf("une machine qui répond : %d %s", got.Code, got.Body.String())
	}
}

func mustMachine(t *testing.T, bench *externalBench, id string) machine.Machine {
	t.Helper()
	status, err := bench.machines.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return status.Machine
}

// R-E3-3, R-A3-14 : la réponse du remplacement donne, par machine dont l'agent
// n'a pas épinglé la clé qui signe, la ligne « trust set server-key » de la clé
// du serveur (jamais « trust add ») ; une machine qui l'a n'en reçoit pas.
func TestR_E3_3_ReplaceGivesATrustSetLineOnlyToMachinesWithoutTheKey(t *testing.T) {
	bench := newReplaceBench(t)
	replaced := bench.replace(t, "vps")
	public, _, err := bench.actions.ServerKey()
	if err != nil {
		t.Fatal(err)
	}
	line := ""
	for _, trust := range replaced.TrustLines {
		if trust.MachineID == resticTargetID {
			line = trust.Line
		}
	}
	if line != agentpolicy.ServerKeyLine(public) || !strings.Contains(line, " trust set server-key ") || strings.Contains(line, " add ") {
		t.Fatalf("ligne de la cible %q : « trust set server-key <clé> », jamais un ajout (%+v)", line, replaced.TrustLines)
	}

	_, fingerprint, err := bench.actions.ServerKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := bench.machines.NoteServerKey(context.Background(), bench.resticBench.target.AgentID, fingerprint); err != nil {
		t.Fatal(err)
	}
	lines, err := bench.trustLines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, trust := range lines {
		if trust.MachineID == resticTargetID {
			t.Fatalf("la cible a épinglé la clé, elle n'a plus de ligne : %+v", lines)
		}
	}
}

// R-OBJ-12 : le geste garde l'identifiant, le dossier et les versions du
// service ; la route PUT de l'annuaire, elle, refuse de changer sa machine.
func TestR_OBJ_12_OnlyReplaceMovesAServiceToAnotherMachine(t *testing.T) {
	bench := newReplaceBench(t)
	before, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	request := nextcloudRequest(resticTargetID)
	got := callAPI(bench.Server, http.MethodPut, "/api/directory/services/"+bench.serviceID, request)
	if got.Code != http.StatusConflict || errorCode(t, got) != "directory.machine_fixed" {
		t.Fatalf("PUT qui change la machine : %d %s", got.Code, got.Body.String())
	}
	if after, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID); err != nil || after.MachineID != before.MachineID {
		t.Fatalf("PUT a changé la machine : %+v %v", after, err)
	}
}

// R-B2-8 (décision du 8 décembre) : la chaîne se juge entière avant son
// premier maillon. Une cible qui ne pourrait pas ouvrir le dépôt (sans
// restic.produce), ni redéployer (sans docker.update), ni lire les ordres
// docker du jour est refusée avant que le service change de machine : rien
// n'est envoyé, rien n'est audité, aucune étape n'est ouverte.
func TestR_B2_8_AMachineWithoutTheRightsOfTheChainIsRefusedBeforeAnyServiceMoves(t *testing.T) {
	oldDocker := func(t *testing.T, bench *replaceBench) {
		kinds := agentwire.AnnouncedKinds()
		kinds[string(agentwire.KindDockerDeploy)] = agentwire.DockerDeployRevision - 1
		kinds[string(agentwire.KindDockerUpdate)] = agentwire.DockerDeployRevision - 1
		if err := bench.machines.NoteOrderKinds(context.Background(), bench.resticBench.target.AgentID, kinds.Format()); err != nil {
			t.Fatal(err)
		}
	}
	for _, refused := range []struct {
		name   string
		rights string
		adjust func(*testing.T, *replaceBench)
		key    string
	}{
		{"sans restic.produce", "observe,restic.restore,docker.deploy,docker.update,files.write=/srv/workspace", nil, "restic.source_right_missing"},
		{"sans docker.update", "observe,restic.produce,restic.restore,docker.deploy,files.write=/srv/workspace", nil, "deploy.right_missing"},
		{"ordres docker anciens", replaceTargetRights, oldDocker, "deploy.agent_too_old"},
	} {
		t.Run(refused.name, func(t *testing.T) {
			bench := newReplaceBenchRights(t, refused.rights)
			if refused.adjust != nil {
				refused.adjust(t, bench)
			}
			got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+resticSourceID+"/actions/replace", map[string]any{"by": resticTargetID, "name": "vps"})
			if got.Code != http.StatusConflict || errorCode(t, got) != refused.key {
				t.Fatalf("remplacer : %d %s, il faut 409 %s", got.Code, got.Body.String(), refused.key)
			}
			service, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
			if err != nil || service.MachineID != resticSourceID {
				t.Fatalf("le service a changé de machine malgré le refus : %+v %v", service.MachineID, err)
			}
			bench.target.none(t, "une chaîne refusée")
			for query, what := range map[string]string{
				`SELECT COUNT(*) FROM audit_events WHERE action = 'machine.replace'`: "une ligne d'audit machine.replace",
				`SELECT COUNT(*) FROM gesture_steps WHERE subject LIKE 'replace:%'`:  "une étape replace:",
			} {
				if count := bench.countRows(t, query); count != 0 {
					t.Errorf("%s après un refus : %d", what, count)
				}
			}
		})
	}
}

// countRows lit un compte dans la base du banc, en lecture seule.
func (b *replaceBench) countRows(t *testing.T, query string) int {
	t.Helper()
	reader, err := sql.Open("sqlite", "file:"+filepath.Join(b.state.Name(), brand.DatabaseFile)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var count int
	if err := reader.QueryRow(query).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// R-OBJ-12 : un maillon en échec arrête la chaîne, et le service, passé sur la
// cible, ne tourne nulle part : sa vie ne dit plus « running » (elle dit
// « failed », à traiter sur sa fiche).
func TestR_OBJ_12_AFailedLinkLeavesTheServiceNotRunning(t *testing.T) {
	bench := newReplaceBench(t)
	bench.replace(t, "vps")
	bench.provisioned(t)
	restore := bench.target.next(t, agentwire.KindResticRestore)
	bench.reportTargetRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonPathExists})
	bench.restic.WaitBackground()

	service, err := bench.db.GetDeclaredService(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if service.Life == directory.LifeRunning || service.Life != directory.LifeFailed {
		t.Fatalf("après un maillon en échec, la vie du service est %q, attendu %q", service.Life, directory.LifeFailed)
	}
}

// R-D3-8 (FIX-T0912-VARIABLE-MISSING, décision de Lucas, option b) : la
// machine perdue portait un service dont une variable obligatoire n'a jamais
// été posée. La chaîne garde son ordre : la restauration se fait, puis le
// redéploiement est refusé avant tout envoi, et son étape dit pourquoi : la
// clé du refus et le nom de la variable, jamais une valeur.
func TestR_D3_8_ReplaceStepSaysTheMissingVariableOfTheRedeploy(t *testing.T) {
	bench := newReplaceBench(t)
	ctx := context.Background()
	service, err := bench.db.GetDeclaredService(ctx, bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	definition := service.Definition()
	definition.Variables = []directory.Variable{typedSecret("SMTP_PASSWORD", true)}
	if _, err := bench.directory.UpdateService(ctx, bench.serviceID, definition); err != nil {
		t.Fatal(err)
	}

	replaced := bench.replace(t, "vps")
	bench.provisioned(t)
	restore := bench.target.next(t, agentwire.KindResticRestore)
	bench.reportTargetRun(t, agentwire.ActionResult{RunID: restore.RunID, State: agentwire.ActionSucceeded})
	bench.restic.WaitBackground()
	bench.target.none(t, "docker.update malgré la variable manquante")

	steps, err := bench.db.ChainSteps(ctx, replaced.Subjects[bench.serviceID])
	if err != nil {
		t.Fatal(err)
	}
	failed := steps[len(steps)-1]
	if failed.Key != step.ReplaceDeploy || failed.State != step.StateFailed ||
		failed.Refusal != "deploy.variable_missing" || !slices.Equal(failed.Names, []string{"SMTP_PASSWORD"}) {
		t.Fatalf("dernière étape %+v, attendu %s en échec, refus deploy.variable_missing, variable SMTP_PASSWORD", failed, step.ReplaceDeploy)
	}
	if steps[len(steps)-2].State != step.StateDone {
		t.Fatalf("la restauration doit rester faite : %+v", steps)
	}
}
