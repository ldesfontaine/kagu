package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les tests de R-D1-6 (le jugement de santé ne tient pas la file) et de R-VIE-5
// (un ordre qui vise un projet jugé est refusé, les autres avancent).

// windowWait borne ce que les tests attendent d'un événement qui doit venir
// vite : une file bloquée se voit en quelques secondes, pas en dix.
const windowWait = 3 * time.Second

// healthGate tient la fenêtre de santé ouverte tant que le test ne la libère
// pas : la santé reste « starting » jusqu'à release. Chaque attente de la
// fenêtre dure 2 ms réelles (le veto se relit à chaque tour) et l'horloge du
// banc n'avance pas : l'échéance ne tombe jamais.
type healthGate struct {
	entered  chan struct{}
	once     sync.Once
	released atomic.Bool
}

func newHealthGate() *healthGate {
	return &healthGate{entered: make(chan struct{})}
}

func (g *healthGate) pause(ctx context.Context, _ time.Duration) error {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Millisecond):
		return nil
	}
}

func (g *healthGate) release() { g.released.Store(true) }

// states : le service est « starting » tant que la fenêtre est tenue ; la
// version d'avant, revenue (deuxième up), est saine tout de suite.
func (g *healthGate) states(b *safetyBench) func(int, time.Duration) []dockerapi.Container {
	return func(ups int, since time.Duration) []dockerapi.Container {
		health := "starting"
		if ups > 1 || g.released.Load() {
			health = "healthy"
		}
		return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
	}
}

// waitEntered rend faux si la fenêtre ne s'est jamais ouverte.
func (g *healthGate) waitEntered() bool {
	select {
	case <-g.entered:
		return true
	case <-time.After(windowWait):
		return false
	}
}

// resultBook garde tout ce que l'agent a rapporté, par run : until() jette les
// résultats des autres runs, ces tests en attendent plusieurs à la fois.
type resultBook struct {
	results *actionResults
	seen    map[string][]agentwire.ActionResult
}

func newResultBook(results *actionResults) *resultBook {
	return &resultBook{results: results, seen: map[string][]agentwire.ActionResult{}}
}

func (b *resultBook) collect() {
	if report := b.results.take(); report != nil {
		for _, result := range report.Results {
			b.seen[result.RunID] = append(b.seen[result.RunID], result)
		}
	}
}

// final rend le dernier résultat d'un run, hors « accepté » ; faux s'il n'y en a pas.
func (b *resultBook) final(runID string) (agentwire.ActionResult, bool) {
	b.collect()
	for _, result := range b.seen[runID] {
		if result.State != agentwire.ActionAccepted {
			return result, true
		}
	}
	return agentwire.ActionResult{}, false
}

// await attend le résultat final d'un run, rend tout ce que le run a dit.
func (b *resultBook) await(runID string, within time.Duration) ([]agentwire.ActionResult, bool) {
	deadline := time.After(within)
	for {
		if _, done := b.final(runID); done {
			return b.seen[runID], true
		}
		select {
		case <-b.results.ready:
		case <-deadline:
			return b.seen[runID], false
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// windowBench : un agent qui juge les ordres docker.* d'un service déjà
// déployé (nextcloud) et les sauvegardes restic d'un autre dossier, sous une
// seule file. La santé du service est tenue par gate.
type windowBench struct {
	*resticBench
	safety *safetyBench
	gate   *healthGate
	book   *resultBook
}

func newWindowBench(t *testing.T) *windowBench {
	t.Helper()
	safety := newSafetyBench(t)
	gate := newHealthGate()
	safety.tools.pause = gate.pause
	safety.engine.states = gate.states(safety)
	restic := newResticBench(t, "restic.produce", "docker.update", "docker.deploy", "agent.update")
	restic.runner.docker = safety.tools
	restic.runner.identity.RootDir = safety.root
	restic.root = safety.root
	port, certificatePEM := reachableTarget(t)
	restic.provision(t, "127.0.0.1", port, certificatePEM)
	// Un test qui échoue ne laisse pas une fenêtre tenue.
	t.Cleanup(gate.release)
	return &windowBench{resticBench: restic, safety: safety, gate: gate, book: newResultBook(restic.results)}
}

// send envoie un ordre signé, au rang suivant, et rend son run.
func (w *windowBench) send(t *testing.T, kind agentwire.Kind, params any) string {
	t.Helper()
	w.seq++
	body := longOrder(w.seq, kind, params)
	w.runner.receive(w.signed(t, body))
	return body.RunID
}

func (w *windowBench) updateParams(project string) agentwire.DockerParams {
	safety := agentwire.DefaultServiceRollback()
	return agentwire.DockerParams{
		ServiceID: "svc_1", Project: project, Folder: project, Compose: newerCompose,
		DataDirs: []string{"app"}, Rollback: &safety,
	}
}

// openWindow envoie la montée de nextcloud et attend que sa fenêtre soit ouverte.
func (w *windowBench) openWindow(t *testing.T) string {
	t.Helper()
	runID := w.send(t, agentwire.KindDockerUpdate, w.updateParams("nextcloud"))
	if !w.gate.waitEntered() {
		t.Fatal("the health window never opened")
	}
	return runID
}

// expectFinal attend le résultat final d'un run et vérifie son état et sa raison.
func (w *windowBench) expectFinal(t *testing.T, runID string, state agentwire.ActionState, reason string) agentwire.ActionResult {
	t.Helper()
	results, done := w.book.await(runID, windowWait)
	if !done {
		t.Fatalf("no final result for %s within %s, seen %+v", runID, windowWait, results)
	}
	final := results[len(results)-1]
	if final.State != state || final.Reason != reason {
		t.Fatalf("%s: %+v, want %s %q", runID, results, state, reason)
	}
	return final
}

// expectReasonNamesTheWindow : le texte affiché pour la raison d'un refus dit,
// dans chaque langue, qu'une montée de version est en cours de jugement.
func expectReasonNamesTheWindow(t *testing.T, reason string) {
	t.Helper()
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[lang.Code]string{lang.French: "en cours de jugement", lang.English: "being judged"}
	for _, code := range lang.Codes() {
		if text := catalogs.For(code).Get("action.reason_" + reason); !strings.Contains(text, wants[code]) {
			t.Errorf("%s: action.reason_%s = %q, want %q in it", code, reason, text, wants[code])
		}
	}
}

// R-D1-6 : le jugement de santé ne bloque pas les ordres des autres services de
// la machine, et la reprise après un redémarrage ne passe pas par la file.
func TestR_D1_6_TheHealthWindowDoesNotHoldTheQueue(t *testing.T) {
	t.Run("a backup of another service starts and ends during the window", func(t *testing.T) {
		w := newWindowBench(t)
		if err := os.Mkdir(filepath.Join(w.safety.root, "forgejo"), 0o700); err != nil {
			t.Fatal(err)
		}
		updateRun := w.openWindow(t)

		backupRun := w.send(t, agentwire.KindResticBackup, serviceBackup("forgejo"))
		results, done := w.book.await(backupRun, windowWait)
		if !done {
			t.Fatalf("the backup waited behind the health window: %+v", results)
		}
		w.expectFinal(t, backupRun, agentwire.ActionSucceeded, "")

		// Le run de la montée reste « accepté » jusqu'au verdict, la fenêtre reste ouverte.
		if final, finished := w.book.final(updateRun); finished {
			t.Fatalf("the update was settled before the verdict: %+v", final)
		}
		if !w.safety.tools.watches.judging("nextcloud") {
			t.Fatal("the window closed while the service was still being judged")
		}

		w.gate.release()
		w.expectFinal(t, updateRun, agentwire.ActionSucceeded, "")
		if w.safety.tools.watches.judging("nextcloud") || w.safety.markerExists() {
			t.Fatal("the verdict left a window or a marker")
		}
	})

	t.Run("a resume with a full queue still opens the window", func(t *testing.T) {
		safety := newSafetyBench(t)
		gate := newHealthGate()
		safety.tools.pause = gate.pause
		safety.engine.states = gate.states(safety)
		runner := &orderRunner{
			stateDir: safety.state, docker: safety.tools, worker: newOrderWorker(), results: newActionResults(),
			logger: slog.New(slog.DiscardHandler), identity: Identity{RootDir: safety.root},
		}
		runner.applied.Store(&AppliedPolicy{ServicesRoot: safety.root})
		// Aucun worker ne tourne et la file est pleine : seule une reprise hors de la file passe.
		for runner.worker.submit(func(context.Context) {}) {
		}
		if len(runner.worker.queue) != workerQueue {
			t.Fatalf("the queue holds %d, want %d", len(runner.worker.queue), workerQueue)
		}
		marker := updateMarker{
			RunID: "run_up", Project: "nextcloud", Folder: "nextcloud", Phase: phaseWatching,
			Safety: agentwire.DefaultServiceRollback(), Deadline: safety.now.Add(time.Minute),
		}
		if err := safety.tools.saveMarker(marker); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		t.Cleanup(gate.release)

		runner.resumeUpdates(ctx)
		if !gate.waitEntered() {
			t.Fatal("the resume was lost: the window did not open with a full queue")
		}
		if !safety.tools.watches.judging("nextcloud") {
			t.Fatal("the resumed window is not listed as open")
		}
		if len(runner.worker.queue) != workerQueue {
			t.Fatalf("the resume went through the queue (%d places taken)", len(runner.worker.queue))
		}

		gate.release()
		book := newResultBook(runner.results)
		results, done := book.await("run_up", windowWait)
		if !done || results[len(results)-1].State != agentwire.ActionSucceeded {
			t.Fatalf("the resumed update was not settled: %+v", results)
		}
		if safety.markerExists() {
			t.Fatal("the marker stayed after the verdict")
		}
	})
}

// R-D1-6 : la goroutine de la fenêtre vit avec l'agent. À l'arrêt de l'agent
// elle s'arrête sans verdict : le marqueur reste, le service n'est pas touché,
// la reprise jugera.
func TestR_D1_6_StoppingTheAgentEndsTheWindowWithoutAVerdict(t *testing.T) {
	safety := newSafetyBench(t)
	gate := newHealthGate()
	safety.tools.pause = gate.pause
	safety.engine.states = gate.states(safety)
	bench := newOrderBenchWithRights(t, []string{"observe", "docker.update"})
	bench.runner.docker = safety.tools
	bench.runner.identity.RootDir = safety.root
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { bench.runner.worker.run(ctx); close(stopped) }()
	t.Cleanup(func() { stop(); <-stopped })
	t.Cleanup(gate.release)

	params := agentwire.DockerParams{
		ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: newerCompose, DataDirs: []string{"app"},
	}
	rollback := agentwire.DefaultServiceRollback()
	params.Rollback = &rollback
	body := longOrder(1, agentwire.KindDockerUpdate, params)
	bench.runner.receive(bench.signed(t, body))
	if !gate.waitEntered() {
		t.Fatal("the health window never opened")
	}

	stop()
	waittest.Until(t, "the window goroutine stops with the agent", func() bool {
		return !safety.tools.watches.judging("nextcloud")
	})
	if !safety.markerExists() || len(safety.compose.upDirs) != 1 {
		t.Fatalf("marker %v, ups %d: the stop must keep the marker and not go back", safety.markerExists(), len(safety.compose.upDirs))
	}
	if safety.read(t, "compose.yml") != newerCompose {
		t.Fatal("the stop changed the compose")
	}
	book := newResultBook(bench.results)
	if final, finished := book.final(body.RunID); finished {
		t.Fatalf("a stopped agent reported a verdict: %+v", final)
	}
}

// R-VIE-5 : un ordre qui vise le projet jugé est refusé service_busy, agent.update
// est refusé busy, les autres ordres passent, docker.rollback (le veto) aussi.
func TestR_VIE_5_AnOrderOnAJudgedServiceIsRefusedOthersRun(t *testing.T) {
	w := newWindowBench(t)
	if err := os.Mkdir(filepath.Join(w.safety.root, "forgejo"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Le plan de l'agent pour agent.update : un lanceur qui sait se mettre à jour.
	update := newUpdateBench(t, "v0.0.1")
	w.runner.updater = update.updater
	agentUpdate := update.publish(t, "v0.0.2", "v0.0.2", update.private).params

	// Témoin : sans fenêtre ouverte, agent.update est accepté (l'ordre échoue ensuite
	// faute de colis à télécharger, ce qui n'a pas d'importance ici).
	control := w.send(t, agentwire.KindAgentUpdate, agentUpdate)
	results, done := w.book.await(control, windowWait)
	if !done || results[0].State != agentwire.ActionAccepted {
		t.Fatalf("agent.update with no window: %+v", results)
	}

	updateRun := w.openWindow(t)
	compose := w.safety.read(t, "compose.yml")
	stillUntouched := func(t *testing.T) {
		t.Helper()
		if w.safety.read(t, "compose.yml") != compose || len(w.safety.compose.upDirs) != 1 {
			t.Fatal("a refused order touched the judged service")
		}
		marker, found, err := w.safety.tools.loadMarker("nextcloud")
		if err != nil || !found || marker.RunID != updateRun {
			t.Fatalf("the marker of the judged update changed: %+v found %v err %v", marker, found, err)
		}
	}

	t.Run("docker.update on the judged project is refused service_busy", func(t *testing.T) {
		params := w.updateParams("nextcloud")
		params.Compose = testCompose
		runID := w.send(t, agentwire.KindDockerUpdate, params)
		w.expectFinal(t, runID, agentwire.ActionRefused, agentwire.ReasonServiceBusy)
		stillUntouched(t)
	})

	t.Run("docker.deploy on the judged project is refused service_busy", func(t *testing.T) {
		params := w.updateParams("nextcloud")
		params.Rollback = nil
		runID := w.send(t, agentwire.KindDockerDeploy, params)
		w.expectFinal(t, runID, agentwire.ActionRefused, agentwire.ReasonServiceBusy)
		stillUntouched(t)
	})

	// Tout ordre qui vise le projet est refusé : la sauvegarde du dossier du
	// service jugé en fait partie.
	t.Run("a backup of the judged service is refused service_busy", func(t *testing.T) {
		runID := w.send(t, agentwire.KindResticBackup, serviceBackup("nextcloud"))
		w.expectFinal(t, runID, agentwire.ActionRefused, agentwire.ReasonServiceBusy)
		if len(w.restic.callsMade()) != 0 {
			t.Fatal("restic ran for the judged service")
		}
	})

	t.Run("agent.update is refused busy", func(t *testing.T) {
		runID := w.send(t, agentwire.KindAgentUpdate, agentUpdate)
		refusal := w.expectFinal(t, runID, agentwire.ActionRefused, agentwire.ReasonBusy)
		if update.restarted != 0 {
			t.Fatal("the agent restarted during a health window")
		}
		expectReasonNamesTheWindow(t, refusal.Reason)
	})

	t.Run("an order on another service runs", func(t *testing.T) {
		runID := w.send(t, agentwire.KindResticBackup, serviceBackup("forgejo"))
		w.expectFinal(t, runID, agentwire.ActionSucceeded, "")
	})

	t.Run("an order that targets no project runs", func(t *testing.T) {
		w.seq++
		ping := order(w.seq)
		w.runner.receive(w.signed(t, ping))
		runID := ping.RunID
		w.expectFinal(t, runID, agentwire.ActionSucceeded, "")
	})

	// Négatif : un projet dont le nom commence comme celui jugé n'est pas jugé.
	t.Run("a project that only starts like the judged one is not refused service_busy", func(t *testing.T) {
		runID := w.send(t, agentwire.KindDockerUpdate, w.updateParams("nextcloud2"))
		results, done := w.book.await(runID, windowWait)
		if !done || results[len(results)-1].Reason == agentwire.ReasonServiceBusy {
			t.Fatalf("a neighbour project was taken for the judged one: %+v", results)
		}
		runID = w.send(t, agentwire.KindResticBackup, serviceBackup("nextcloud2"))
		results, done = w.book.await(runID, windowWait)
		if !done || results[len(results)-1].Reason == agentwire.ReasonServiceBusy {
			t.Fatalf("a neighbour folder was taken for the judged one: %+v", results)
		}
	})

	// Le veto passe toujours : il est la seule façon de défaire la montée jugée.
	t.Run("docker.rollback passes and the window goes back", func(t *testing.T) {
		runID := w.send(t, agentwire.KindDockerRollback, agentwire.DockerRollbackParams{Project: "nextcloud"})
		w.expectFinal(t, runID, agentwire.ActionSucceeded, "")
		w.expectFinal(t, updateRun, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)
		if w.safety.tools.watches.judging("nextcloud") {
			t.Fatal("the window stayed open after the return")
		}
	})

	// Le verdict rendu, le projet est libre : plus aucun service_busy.
	t.Run("after the verdict the project is free again", func(t *testing.T) {
		w.gate.release()
		runID := w.send(t, agentwire.KindDockerUpdate, w.updateParams("nextcloud"))
		w.expectFinal(t, runID, agentwire.ActionSucceeded, "")
	})
}

// R-VIE-5 : un ordre accepté pendant le compose up d'une montée, avant que sa
// fenêtre ne soit ouverte, est refusé quand son tour vient : il ne s'exécute pas
// pendant la fenêtre.
func TestR_VIE_5_AnOrderAcceptedBeforeTheWindowOpensIsRefusedWhenItsTurnComes(t *testing.T) {
	w := newWindowBench(t)
	update := newUpdateBench(t, "v0.0.1")
	w.runner.updater = update.updater
	agentUpdate := update.publish(t, "v0.0.2", "v0.0.2", update.private).params

	inUp, releaseUp := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseUp:
		default:
			close(releaseUp)
		}
	})
	w.safety.compose.onUp = func(rank int) error {
		if rank == 1 {
			close(inUp)
			<-releaseUp
		}
		return nil
	}

	updateRun := w.send(t, agentwire.KindDockerUpdate, w.updateParams("nextcloud"))
	select {
	case <-inUp:
	case <-time.After(windowWait):
		t.Fatal("the update never reached compose up")
	}
	backupRun := w.send(t, agentwire.KindResticBackup, serviceBackup("nextcloud"))
	agentRun := w.send(t, agentwire.KindAgentUpdate, agentUpdate)
	close(releaseUp)

	w.expectFinal(t, backupRun, agentwire.ActionRefused, agentwire.ReasonServiceBusy)
	w.expectFinal(t, agentRun, agentwire.ActionRefused, agentwire.ReasonBusy)
	if len(w.restic.callsMade()) != 0 {
		t.Fatal("restic ran for the judged service")
	}
	if update.restarted != 0 {
		t.Fatal("the agent restarted during a health window")
	}
	w.gate.release()
	w.expectFinal(t, updateRun, agentwire.ActionSucceeded, "")
}
