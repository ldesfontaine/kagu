package agent

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Une unité d'un service déployé qui tombe hors d'un ordre (sortie non nulle,
// relance en boucle, santé passée à mauvaise) : l'agent prend sa capture par
// captureOf, masquée comme celle d'un ordre, et l'envoie par la section
// log_captures du signal (R-G1-3).
const (
	// Une capture par conteneur et par raison dans ce délai : une boucle de
	// relances en donne une, pas une par tour.
	captureQuiet = 10 * time.Minute
	// Les unités tombées en attente de capture ; au-delà, la suivante attend
	// sa prochaine chute.
	maxQueuedFailures = 16
)

// failedUnit est un conteneur tombé, et pourquoi.
type failedUnit struct {
	containerID string
	serviceID   string
	reason      string
}

// failureCaptures relève les chutes dans les événements du veilleur Docker,
// prend leurs captures à part du veilleur, et les garde jusqu'au signal.
type failureCaptures struct {
	mu      sync.Mutex
	pending []agentwire.LogCaptureOf
	last    map[failedUnit]time.Time
	queue   chan failedUnit
	now     func() time.Time
}

func newFailureCaptures() *failureCaptures {
	return &failureCaptures{last: map[failedUnit]time.Time{}, queue: make(chan failedUnit, maxQueuedFailures), now: time.Now}
}

// failureOf dit si l'événement est la chute d'une unité portant le label d'un
// service déployé, et pourquoi. Un arrêt demandé ou propre n'en est pas une.
func failureOf(event container.Event) (failedUnit, bool) {
	observed := event.Container
	if observed == nil || observed.Labels[container.LabelService] == "" {
		return failedUnit{}, false
	}
	failed := failedUnit{containerID: event.ContainerID, serviceID: observed.Labels[container.LabelService]}
	switch {
	case event.Action == "health_status" && event.Health == container.HealthUnhealthy:
		failed.reason = agentwire.CaptureUnhealthy
	case event.Action == "die" && event.ExitCode != nil && !container.IsCleanStop(*event.ExitCode, observed.OOMKilled, event.Killed, event.StopRequested):
		failed.reason = agentwire.CaptureExited
		if observed.State == container.StateRestarting {
			failed.reason = agentwire.CaptureRestarting
		}
	default:
		return failedUnit{}, false
	}
	return failed, true
}

// note met en file les chutes des événements, sans bloquer le veilleur.
func (f *failureCaptures) note(events []container.Event) {
	for _, event := range events {
		failed, ok := failureOf(event)
		if !ok || !f.isDue(failed) {
			continue
		}
		select {
		case f.queue <- failed:
		default:
		}
	}
}

// isDue dit si la chute n'a pas déjà été capturée dans captureQuiet, et la
// retient.
func (f *failureCaptures) isDue(failed failedUnit) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if last, seen := f.last[failed]; seen && now.Sub(last) < captureQuiet {
		return false
	}
	for known, at := range f.last {
		if now.Sub(at) >= captureQuiet {
			delete(f.last, known)
		}
	}
	f.last[failed] = now
	return true
}

// run prend la capture de chaque chute en file, tant que l'agent vit.
func (f *failureCaptures) run(ctx context.Context, capture func(context.Context, failedUnit) []agentwire.LogCapture) {
	for {
		select {
		case <-ctx.Done():
			return
		case failed := <-f.queue:
			f.keep(failed.serviceID, capture(ctx, failed))
		}
	}
}

func (f *failureCaptures) keep(serviceID string, captures []agentwire.LogCapture) {
	kept := make([]agentwire.LogCaptureOf, 0, len(captures))
	for _, capture := range captures {
		kept = append(kept, agentwire.LogCaptureOf{ServiceID: serviceID, LogCapture: capture})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = appendBounded(f.pending, kept, agentwire.MaxCapturesPerReport)
}

// take vide le tampon ; nil s'il n'y a rien à dire, ou sans relevé.
func (f *failureCaptures) take() []agentwire.LogCaptureOf {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	taken := f.pending
	f.pending = nil
	return taken
}

// restore remet devant ce qu'un signal n'a pas pu livrer.
func (f *failureCaptures) restore(captures []agentwire.LogCaptureOf) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = appendBounded(captures, f.pending, agentwire.MaxCapturesPerReport)
}

// watchedContainers donne au veilleur Docker ses deux lecteurs : le rapport
// du signal et le relevé des chutes.
type watchedContainers struct {
	reports  *reports
	failures *failureCaptures
}

func (w watchedContainers) Deliver(report container.Report) {
	w.reports.Deliver(report)
	w.failures.note(report.Events)
}

// captureFailure prend la capture d'une unité tombée hors d'un ordre. Rien
// pendant la fenêtre d'une montée : son ordre la prend. Rien non plus hors
// d'un dossier de service sous root : sans son .env, rien ne se masque.
func (t dockerTools) captureFailure(ctx context.Context, root string, failed failedUnit) []agentwire.LogCapture {
	inspected, err := t.engine.Inspect(ctx, failed.containerID)
	if err != nil {
		return nil
	}
	project := inspected.Config.Labels[dockerapi.LabelComposeProject]
	if t.watches.judging(project) {
		return nil
	}
	dir := serviceDirAt(root, inspected.Config.Labels[dockerapi.LabelComposeWorkingDir])
	if dir == nil {
		return nil
	}
	defer dir.Close()
	return t.captureOf(ctx, project, []dockerapi.Container{inspected}, dir, failed.reason)
}

// serviceDirAt ouvre le dossier de service où Compose a tourné, jugé étage
// par étage sous root par serviceDir ; nil s'il n'est pas sous root. La
// racine seule peut être un lien : Compose a pu noter l'un ou l'autre chemin.
func serviceDirAt(root, workingDir string) *os.Root {
	if root == "" || workingDir == "" {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	folder, err := filepath.Rel(root, workingDir)
	if err != nil || !filepath.IsLocal(folder) {
		folder, err = filepath.Rel(resolved, workingDir)
	}
	if err != nil || !filepath.IsLocal(folder) {
		return nil
	}
	base, err := os.OpenRoot(resolved)
	if err != nil {
		return nil
	}
	defer base.Close()
	dir, err := serviceDir(base, filepath.ToSlash(folder), openStages)
	if err != nil {
		return nil
	}
	return dir
}
