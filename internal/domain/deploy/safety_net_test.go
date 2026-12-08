package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les états d'une version (D2 §5) et ce qui l'a jugée.
const (
	releaseActive  = deploy.ReleaseActive
	releaseFailed  = deploy.ReleaseFailed
	releasePending = deploy.ReleasePending
	judgedByProbes = deploy.JudgedByProbes
)

// lastUpdate relit le dernier docker.update du service, ses paramètres compris.
func (b *netBench) lastUpdate(t *testing.T) action.Run {
	t.Helper()
	updates := b.runsOfKind(t, agentwire.KindDockerUpdate)
	if len(updates) == 0 {
		t.Fatal("no docker.update was sent")
	}
	return updates[0]
}

// R-D2-4 : un redéploiement qui a une version active part avec le filet ;
// santé mauvaise, l'agent revient, et la déclaration reprend l'instantané de
// la version active entier (version, ports, unités), pas la seule version
// d'une unité. La vie dit « revenu à la version d'avant ».
func TestR_D2_4_AnUnhealthyRedeployGoesBackAndTheDeclarationTakesTheActiveSnapshot(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	active := definitionText(t, b.declaration(t))
	b.changeDeclaration(t)
	changed := definitionText(t, b.declaration(t))
	if changed == active {
		t.Fatal("the bench did not change the declaration")
	}

	b.redeploying(t)
	update := b.lastUpdate(t)
	if safety := safetyOf(t, update); safety == nil || *safety != agentwire.DefaultServiceRollback() {
		t.Fatalf("a redeploy with an active release carries the default net, got %+v", safety)
	}
	b.report(t, update.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	got := b.declaration(t)
	if text := definitionText(t, got); text != active {
		t.Errorf("the declaration should be the active snapshot\n got %s\nwant %s", text, active)
	}
	if got.Life != directory.LifeRolledBack {
		t.Errorf("life = %q, want %q", got.Life, directory.LifeRolledBack)
	}
	if t.Failed() {
		return
	}

	releases := netReleases(t, b)
	if len(releases) != 2 || releases[0].State != releaseFailed || releases[1].State != releaseActive {
		t.Fatalf("releases = %+v, want the second failed and the first still active", releases)
	}
	if pending := netPendingChanges(t, b); len(pending) != 0 {
		t.Errorf("the banner should be off, it counts %v", pending)
	}
}

// R-D2-4 : un retour qui échoue aussi (rollback_failed) remet tout de même la
// déclaration à l'instantané actif ; la vie dit « en échec ».
func TestR_D2_4_AFailedRollbackAlsoTakesTheActiveSnapshot(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	active := definitionText(t, b.declaration(t))
	b.changeDeclaration(t)
	b.redeploying(t)
	b.report(t, b.lastUpdate(t).ID, agentwire.ActionFailed, agentwire.ReasonRollbackFailed)

	got := b.declaration(t)
	if text := definitionText(t, got); text != active {
		t.Errorf("the declaration should be the active snapshot\n got %s\nwant %s", text, active)
	}
	if got.Life != directory.LifeFailed {
		t.Errorf("life = %q, want %q", got.Life, directory.LifeFailed)
	}
	if t.Failed() {
		return
	}
	releases := netReleases(t, b)
	if len(releases) != 2 || releases[0].State != releaseFailed {
		t.Fatalf("releases = %+v, want the second failed", releases)
	}
}

// R-D2-4 : la version ratée se clôt et la déclaration reprend l'instantané
// actif dans une seule transaction. Une réécriture de la déclaration qui
// échoue (ici injectée) annule aussi la clôture : la version reste en
// attente, la déclaration nouvelle, le run ouvert, et le rapport est refusé
// (l'agent le renverra).
func TestR_D2_4_TheFailedReleaseAndTheRestoredDeclarationAreOneTransaction(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	b.changeDeclaration(t)
	changed := definitionText(t, b.declaration(t))
	b.redeploying(t)
	update := b.lastUpdate(t)
	storetest.FailDeclarationWrites(t, b.state)

	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: update.ID, State: agentwire.ActionFailed, Reason: agentwire.ReasonRolledBackVersion}}}
	if err := b.actions.Record(context.Background(), netMachineID, report); err == nil {
		t.Fatal("the report should be refused when the declaration cannot be written")
	}

	if text := definitionText(t, b.declaration(t)); text != changed {
		t.Errorf("the declaration moved without its release\n got %s\nwant %s", text, changed)
	}
	if releases := netReleases(t, b); len(releases) != 2 || releases[0].State != releasePending {
		t.Errorf("releases = %+v, want the second still pending", releases)
	}
	if run := b.lastUpdate(t); run.State != action.StateAccepted {
		t.Errorf("run state = %q, want it still accepted", run.State)
	}
}

// R-D2-4 : un refus de l'annuaire au rejugement de l'instantané actif ne
// refuse pas le rapport : la version ratée et le run se closent, la
// déclaration reste telle quelle, et le refus se dit à l'audit (rule/deploy)
// à la place du service.update d'une remise qui n'a pas eu lieu.
func TestR_D2_4_ARefusedSnapshotKeepsTheDeclarationAndClosesTheRelease(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	b.changeDeclaration(t)
	b.redeploying(t)
	update := b.lastUpdate(t)

	// Pendant la fenêtre : S change de nom, T prend le sien ; remettre
	// l'instantané lui rendrait un nom pris.
	moved := b.declaration(t).Definition()
	moved.Name = "files"
	if _, err := b.directory.UpdateService(asLucas(), b.service.ID, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := b.directory.CreateService(asLucas(), directory.ServiceDefinition{
		MachineID: netMachineID, Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "intranet", EnvironmentID: b.service.EnvironmentID,
		Units: []directory.UnitDefinition{{Name: "app", Image: "nextcloud", Version: "29.0.4"}},
	}); err != nil {
		t.Fatal(err)
	}
	kept := definitionText(t, b.declaration(t))

	b.report(t, update.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	if text := definitionText(t, b.declaration(t)); text != kept {
		t.Errorf("a refused snapshot moved the declaration\n got %s\nwant %s", text, kept)
	}
	if releases := netReleases(t, b); len(releases) != 2 || releases[0].State != releaseFailed {
		t.Errorf("releases = %+v, want the second failed", releases)
	}
	if run := b.lastUpdate(t); !run.State.IsFinished() {
		t.Errorf("run state = %q, want it finished", run.State)
	}
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{ObjectKind: audit.ObjectService, ObjectID: b.service.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, event := range events {
		if event.Action == audit.ServiceUpdate && event.Actor.Name == "deploy" {
			t.Errorf("a restore that did not happen was announced: %+v", event)
		}
		if event.Action == audit.ServiceRestoreRefused {
			refused++
			if event.Actor.Kind != audit.ActorRule || event.Actor.Name != "deploy" ||
				event.Details["key"] == "" ||
				event.Details["service_id"] != b.service.ID || event.Details["run_id"] != update.ID {
				t.Errorf("refusal line = %+v", event)
			}
		}
	}
	if refused != 1 {
		t.Errorf("refusal lines = %d, want 1", refused)
	}
}

// R-D2-4, ARB-18 : la vie d'un service revenu se lit dans le résultat du run,
// par le seul juge de la vie (LifeAfter).
func TestR_D2_4_TheRunSaysTheLifeOfARollback(t *testing.T) {
	cases := []struct {
		reason string
		life   directory.Life
	}{
		{agentwire.ReasonRolledBackVersion, directory.LifeRolledBack},
		{agentwire.ReasonRollbackFailed, directory.LifeFailed},
	}
	for _, c := range cases {
		run := action.Run{ID: "run", Kind: agentwire.KindDockerUpdate, ServiceID: "svc", State: action.StateFailed, Reason: c.reason}
		if life, settles := deploy.LifeAfter(run); life != c.life || !settles {
			t.Errorf("%s: %q %v, want %q true", c.reason, life, settles, c.life)
		}
	}
}

// R-D2-4 : le filet part sur tout docker.update d'un service qui a une
// version active, même sans rien de changé ; jamais sur un premier
// déploiement, ni sur un redéploiement sans version active à retrouver.
func TestR_D2_4_EveryRedeployWithAnActiveReleaseCarriesTheNet(t *testing.T) {
	t.Run("redéployer sans rien changer", func(t *testing.T) {
		b := newNetBench(t)
		b.deployed(t)
		if first := b.runsOfKind(t, agentwire.KindDockerDeploy); len(first) != 1 || safetyOf(t, first[0]) != nil {
			t.Fatalf("a first deployment has nothing to go back to: %+v", first)
		}
		b.redeploying(t)
		if safety := safetyOf(t, b.lastUpdate(t)); safety == nil || *safety != agentwire.DefaultServiceRollback() {
			t.Fatalf("net = %+v, want the default net", safety)
		}
	})
	t.Run("redéployer après un premier déploiement raté", func(t *testing.T) {
		b := newNetBench(t)
		run, err := b.deployer.Deploy(asLucas(), b.service.ID, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonComposeFailed)
		b.redeploying(t)
		if safety := safetyOf(t, b.lastUpdate(t)); safety != nil {
			t.Fatalf("no active release, no net: got %+v", safety)
		}
	})
}

// R-D2-4 : une santé bonne garde la déclaration nouvelle ; rien ne revient.
func TestR_D2_4_AHealthyRedeployKeepsTheNewDeclaration(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	b.changeDeclaration(t)
	changed := definitionText(t, b.declaration(t))
	b.redeploying(t)
	b.report(t, b.lastUpdate(t).ID, agentwire.ActionSucceeded, "")

	got := b.declaration(t)
	if text := definitionText(t, got); text != changed {
		t.Errorf("a healthy redeploy keeps the new declaration\n got %s\nwant %s", text, changed)
	}
	if got.Life != directory.LifeRunning {
		t.Errorf("life = %q, want %q", got.Life, directory.LifeRunning)
	}
}

// D2 §6 : le rapport d'un retour qui arrive après la fin du run clôt sans
// réécrire la déclaration (SettleLateUpdate) : le serveur ne sait plus si elle
// a été retouchée entre-temps.
func TestR_D2_4_ALateReportDoesNotRewriteTheDeclaration(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	b.changeDeclaration(t)
	changed := definitionText(t, b.declaration(t))
	b.redeploying(t)
	update := b.lastUpdate(t)

	b.now = b.now.Add(action.MaxRunDuration + time.Minute)
	if err := b.actions.Timeout(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.report(t, update.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	if text := definitionText(t, b.declaration(t)); text != changed {
		t.Errorf("a late report rewrote the declaration\n got %s\nwant %s", text, changed)
	}
}

// R-VIE-3 : une sonde liée au service qui passe en échec pendant la fenêtre
// fait partir le veto (docker.rollback, par RollBack) ; la version ne devient
// jamais active, elle est jugée par les sondes ; la déclaration revient à
// l'instantané actif ; le bandeau s'éteint.
func TestR_VIE_3_AReleaseBecomesActiveOnlyWhenHealthy(t *testing.T) {
	b := newNetBench(t)
	watching := b.linkedProbe(t, "site", b.service.ID)
	b.deployed(t)
	active := definitionText(t, b.declaration(t))
	b.changeDeclaration(t)
	b.redeploying(t)
	update := b.lastUpdate(t)
	if safetyOf(t, update) == nil {
		t.Fatal("the redeploy should carry the net: without it the agent has no window to veto")
	}
	netWireVeto(t, b)

	b.probeFails(t, watching.ID)
	vetoes := b.runsOfKind(t, agentwire.KindDockerRollback)
	if len(vetoes) != 1 {
		t.Fatalf("docker.rollback sent %d times, want once", len(vetoes))
	}
	var params agentwire.DockerRollbackParams
	if err := json.Unmarshal(vetoes[0].Params, &params); err != nil || params.Project != b.declaration(t).ComposeProject {
		t.Fatalf("the veto names the project only: %+v %v", params, err)
	}
	assertVetoAuditNamesTheProbe(t, b, vetoes[0].ID, watching)
	b.report(t, vetoes[0].ID, agentwire.ActionSucceeded, "")
	if releases := netReleases(t, b); releases[0].State != releasePending {
		t.Fatalf("the agent goes back, the release waits for its report: %+v", releases[0])
	}

	b.report(t, update.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)
	releases := netReleases(t, b)
	if len(releases) != 2 || releases[0].RunID != update.ID || releases[0].State != releaseFailed || releases[0].JudgedBy != judgedByProbes {
		t.Fatalf("the release of the redeploy should be failed, judged by probes: %+v", releases)
	}
	if releases[1].State != releaseActive || releases[1].Number != 1 {
		t.Fatalf("the first release stays active: %+v", releases[1])
	}
	got := b.declaration(t)
	if text := definitionText(t, got); text != active {
		t.Errorf("the declaration should be the active snapshot\n got %s\nwant %s", text, active)
	}
	if got.Life != directory.LifeRolledBack {
		t.Errorf("life = %q, want %q", got.Life, directory.LifeRolledBack)
	}
	if pending := netPendingChanges(t, b); len(pending) != 0 {
		t.Errorf("the banner should be off, it counts %v", pending)
	}
}

// R-VIE-3, sécurité : seul l'échec d'une sonde liée à CE service, pendant SA
// fenêtre, envoie le veto. Une sonde libre, celle d'un autre service, une
// fenêtre fermée ou un premier déploiement (sans filet) n'envoient rien.
func TestR_VIE_3_OnlyALinkedProbeInItsWindowVetoes(t *testing.T) {
	t.Run("sonde sans service", func(t *testing.T) {
		b := newNetBench(t)
		free := b.linkedProbe(t, "libre", "")
		b.deployed(t)
		b.redeploying(t)
		netWireVeto(t, b)
		b.probeFails(t, free.ID)
		b.expectNoVeto(t)
	})
	t.Run("sonde d'un autre service", func(t *testing.T) {
		b := newNetBench(t)
		other, err := b.directory.CreateService(asLucas(), directory.ServiceDefinition{
			MachineID: netMachineID, Name: "wiki", Nature: directory.NatureApplication,
			Origin: directory.OriginCompose, ComposeProject: "wiki", EnvironmentID: b.service.EnvironmentID,
			Units: []directory.UnitDefinition{{Name: "app", Image: "dokuwiki", Version: "2024.02"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		elsewhere := b.linkedProbe(t, "wiki", other.ID)
		b.deployed(t)
		b.redeploying(t)
		netWireVeto(t, b)
		b.probeFails(t, elsewhere.ID)
		b.expectNoVeto(t)
	})
	t.Run("fenêtre fermée", func(t *testing.T) {
		b := newNetBench(t)
		watching := b.linkedProbe(t, "site", b.service.ID)
		b.deployed(t)
		b.redeploying(t)
		b.report(t, b.lastUpdate(t).ID, agentwire.ActionSucceeded, "")
		netWireVeto(t, b)
		b.probeFails(t, watching.ID)
		b.expectNoVeto(t)
	})
	t.Run("premier déploiement", func(t *testing.T) {
		b := newNetBench(t)
		watching := b.linkedProbe(t, "site", b.service.ID)
		run, err := b.deployer.Deploy(asLucas(), b.service.ID, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		b.report(t, run.ID, agentwire.ActionAccepted, "")
		netWireVeto(t, b)
		b.probeFails(t, watching.ID)
		b.expectNoVeto(t)
	})
}

// expectNoVeto : aucun docker.rollback n'est parti, pour aucun service.
func (b *netBench) expectNoVeto(t *testing.T) {
	t.Helper()
	runs, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.Kind == agentwire.KindDockerRollback {
			t.Fatalf("a veto was sent: %+v", run)
		}
	}
}

// R-VIE-3 : deux sondes liées qui tombent, ou une qui retombe, n'envoient
// qu'un veto par fenêtre : RollBack existe une fois, il ne se rejoue pas.
func TestR_VIE_3_OneVetoPerWindow(t *testing.T) {
	b := newNetBench(t)
	site := b.linkedProbe(t, "site", b.service.ID)
	api := b.linkedProbe(t, "api", b.service.ID)
	b.deployed(t)
	b.redeploying(t)
	netWireVeto(t, b)

	b.probeFails(t, site.ID)
	b.probeFails(t, api.ID)
	b.probeSays(t, site.ID, probe.OutcomeDown, 3)
	if vetoes := b.runsOfKind(t, agentwire.KindDockerRollback); len(vetoes) != 1 {
		t.Fatalf("docker.rollback sent %d times, want once", len(vetoes))
	}
}

// R-VIE-3 : le veto n'est qu'une demande. Refusé par l'agent (la fenêtre
// venait de se fermer, no_pending_update), il ne touche ni la déclaration ni
// la vie ; la montée qui a tenu est active, et ce ne sont pas les sondes qui
// l'ont jugée.
func TestR_VIE_3_ARefusedVetoChangesNothing(t *testing.T) {
	b := newNetBench(t)
	watching := b.linkedProbe(t, "site", b.service.ID)
	b.deployed(t)
	b.changeDeclaration(t)
	changed := definitionText(t, b.declaration(t))
	b.redeploying(t)
	update := b.lastUpdate(t)
	netWireVeto(t, b)

	b.probeFails(t, watching.ID)
	vetoes := b.runsOfKind(t, agentwire.KindDockerRollback)
	if len(vetoes) != 1 {
		t.Fatalf("docker.rollback sent %d times, want once", len(vetoes))
	}
	b.report(t, vetoes[0].ID, agentwire.ActionRefused, agentwire.ReasonNoPendingUpdate)
	b.report(t, update.ID, agentwire.ActionSucceeded, "")

	got := b.declaration(t)
	if text := definitionText(t, got); text != changed {
		t.Errorf("a refused veto rewrote the declaration\n got %s\nwant %s", text, changed)
	}
	if got.Life != directory.LifeRunning {
		t.Errorf("life = %q, want %q", got.Life, directory.LifeRunning)
	}
	releases := netReleases(t, b)
	if releases[0].State != releaseActive || releases[0].JudgedBy == judgedByProbes {
		t.Fatalf("the release that held is active and not judged by probes: %+v", releases[0])
	}
}

// R-VIE-3 : un agent qui revient seul (sa propre veille) n'écrit pas
// « jugée par les sondes » : seul le veto du serveur le dit.
func TestR_VIE_3_AnAgentRollbackIsNotJudgedByProbes(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	b.redeploying(t)
	b.report(t, b.lastUpdate(t).ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	releases := netReleases(t, b)
	if releases[0].State != releaseFailed || releases[0].JudgedBy == judgedByProbes {
		t.Fatalf("the release went back on the agent's own verdict: %+v", releases[0])
	}
}

// R-D2-4, sécurité : un agent qui ne sait pas revenir seul ne reçoit pas un
// redéploiement d'un service qui a une version active ; la version partirait
// active sans jugement (R-VIE-3). Le refus n'écrit ni run ni version.
func TestR_D2_4_AnAgentThatCannotGoBackIsRefusedTheRedeploy(t *testing.T) {
	b := newNetBench(t)
	b.deployed(t)
	if err := b.machines.NoteServiceRollbackVersion(context.Background(), b.session.AgentID, ""); err != nil {
		t.Fatal(err)
	}
	before := len(netReleases(t, b))

	if _, err := b.deployer.Redeploy(asLucas(), b.service.ID, nil, "", false); !errors.Is(err, deploy.ErrRollbackUnavailable) {
		t.Fatalf("redeploy: %v, want %v", err, deploy.ErrRollbackUnavailable)
	}
	if updates := b.runsOfKind(t, agentwire.KindDockerUpdate); len(updates) != 0 {
		t.Fatalf("a refused redeploy wrote a run: %+v", updates)
	}
	if after := len(netReleases(t, b)); after != before {
		t.Fatalf("a refused redeploy wrote a release: %d, want %d", after, before)
	}
}

// assertVetoAuditNamesTheProbe : l'ordre du veto dit à l'audit quelle sonde
// l'a causé (probe_id, probe_machine_id).
func assertVetoAuditNamesTheProbe(t *testing.T, b *netBench, runID string, failed probe.Probe) {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{ObjectID: runID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Action != audit.ActionOrder {
			continue
		}
		if event.Details["probe_id"] != failed.ID || event.Details["probe_machine_id"] != failed.MachineID {
			t.Errorf("veto audit details = %v, want probe %q on machine %q", event.Details, failed.ID, failed.MachineID)
		}
		return
	}
	t.Error("no action.order line for the veto")
}

// R-D2-4 : la remise relit le texte de chaque fichier déclaré par son
// empreinte (l'instantané ne le porte pas) : un fichier de la version active
// revient avec son contenu, jamais vide.
func TestR_D2_4_TheRestoredDeclarationKeepsTheTextOfItsFiles(t *testing.T) {
	b := newNetBench(t)
	withFile := b.declaration(t).Definition()
	for index := range withFile.Units {
		if withFile.Units[index].Name == "app" {
			withFile.Units[index].Files = []directory.FileDefinition{{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "worker_processes 1;\n"}}
		}
	}
	if _, err := b.directory.UpdateService(asLucas(), b.service.ID, withFile); err != nil {
		t.Fatal(err)
	}
	b.deployed(t)
	active := definitionText(t, b.declaration(t))
	b.changeDeclaration(t)
	b.redeploying(t)
	b.report(t, b.lastUpdate(t).ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	got := b.declaration(t)
	if text := definitionText(t, got); text != active {
		t.Errorf("the declaration should be the active snapshot\n got %s\nwant %s", text, active)
	}
	for _, unit := range got.Units {
		for _, file := range unit.Files {
			if file.Content != "worker_processes 1;\n" || file.Size != len(file.Content) {
				t.Errorf("%s holds %q (%d bytes)", file.Name, file.Content, file.Size)
			}
		}
	}
	if len(got.Units[0].Files)+len(got.Units[1].Files) != 1 {
		t.Errorf("the restored declaration lost its file: %+v", got.Units)
	}
}

// R-VIE-3, ARB-85 : une sonde qui vise un port que la version active publie et
// que la nouvelle ne publie plus ne fait pas revenir cette version : elle est
// mise en pause, avec le motif, par l'acteur « probes ».
func TestR_VIE_3_AProbeOfAPortTheReleaseDropsIsPausedNotVetoed(t *testing.T) {
	b := newNetBench(t)
	watching := b.tcpProbe(t, "web", "192.0.2.10:8080")
	b.deployed(t)
	b.republishApp(t, "9090:80")
	b.redeploying(t)
	netWireVeto(t, b)

	b.probeSays(t, watching.ID, probe.OutcomeDown, probe.DefaultFailureThreshold)
	b.expectNoVeto(t)
	found, err := b.db.GetProbe(context.Background(), watching.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found.Status != probe.StatusPaused || found.LastReason != probe.ReasonTargetChanged {
		t.Fatalf("the probe should be paused for target_changed: %q %q", found.Status, found.LastReason)
	}
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{ObjectID: watching.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	paused := 0
	for _, event := range events {
		if event.Action == audit.ProbePause && event.Details["reason"] == string(probe.ReasonTargetChanged) && event.Actor == audit.Rule("probes") {
			paused++
		}
	}
	if paused != 1 {
		t.Fatalf("one probe.pause by probes with the reason expected, got %d in %+v", paused, events)
	}
}

// R-VIE-3, ARB-85, sécurité : seule la cible que la version abandonne se met en
// pause. Un port que la nouvelle version publie encore, ou que l'ancienne ne
// publiait pas, est une vraie panne : le veto part. Une sonde déjà en pause
// ne repart pas, et la reprise efface le motif.
func TestR_VIE_3_OnlyATargetTheReleaseDropsSkipsTheVeto(t *testing.T) {
	cases := []struct {
		name   string
		target string
		ports  []string
	}{
		{"port gardé par la version", "192.0.2.10:8080", []string{"8080:80", "8443:443"}},
		{"port que l'ancienne version ne publiait pas", "192.0.2.10:5432", []string{"9090:80"}},
		{"port nouveau de la version", "192.0.2.10:9090", []string{"9090:80"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newNetBench(t)
			watching := b.tcpProbe(t, "web", c.target)
			b.deployed(t)
			b.republishApp(t, c.ports...)
			b.redeploying(t)
			netWireVeto(t, b)

			b.probeSays(t, watching.ID, probe.OutcomeDown, probe.DefaultFailureThreshold)
			if vetoes := b.runsOfKind(t, agentwire.KindDockerRollback); len(vetoes) != 1 {
				t.Fatalf("docker.rollback sent %d times, want once", len(vetoes))
			}
			found, err := b.db.GetProbe(context.Background(), watching.ID)
			if err != nil {
				t.Fatal(err)
			}
			if found.Status == probe.StatusPaused {
				t.Fatal("a real failure must not pause the probe")
			}
		})
	}
	t.Run("reprise", func(t *testing.T) {
		b := newNetBench(t)
		watching := b.tcpProbe(t, "web", "192.0.2.10:8080")
		b.deployed(t)
		b.republishApp(t, "9090:80")
		b.redeploying(t)
		netWireVeto(t, b)
		b.probeSays(t, watching.ID, probe.OutcomeDown, probe.DefaultFailureThreshold)
		if err := b.probes.Resume(asLucas(), watching.ID); err != nil {
			t.Fatal(err)
		}
		found, err := b.db.GetProbe(context.Background(), watching.ID)
		if err != nil {
			t.Fatal(err)
		}
		if found.LastReason == probe.ReasonTargetChanged {
			t.Fatal("resuming should clear the pause reason")
		}
	})
}
