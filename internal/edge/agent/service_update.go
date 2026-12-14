package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	containerfact "github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/redact"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le filet d'une montée de version : l'agent note avant d'écrire, juge la
// santé du service lui-même, revient seul à la version d'avant si elle ne
// vient pas, et ne le tente qu'une fois. Le serveur n'est pas nécessaire pour
// revenir (comme le retour arrière de l'agent, internal/kit/rollback).

const (
	previousComposeName = "compose.previous.yml"
	previousEnvName     = ".env.previous"
	markerPrefix        = "service-update-"
	markerSuffix        = ".json"
	// Le marqueur porte aussi la route et ses adresses, échappées en JSON.
	maxMarkerBytes = 16<<10 + 3*agentwire.MaxRouteBytes
	markerMode     = 0o600
	// Le rythme auquel la santé se relit pendant la fenêtre.
	healthPollInterval = 5 * time.Second
)

// dockerEngine est ce que le filet et le rapport d'un déploiement lisent de
// Docker : les conteneurs d'un projet, leur journal, leurs images. Les tests
// le remplacent.
type dockerEngine interface {
	ListContainers(ctx context.Context) ([]dockerapi.Summary, error)
	Inspect(ctx context.Context, id string) (dockerapi.Container, error)
	// Tail rend les dernières lignes du journal d'un conteneur.
	Tail(ctx context.Context, id string, lines int) ([]string, error)
	InspectImage(ctx context.Context, reference string) (dockerapi.Image, error)
}

// engineClient donne à l'API Docker la lecture du journal que le filet veut.
type engineClient struct {
	*dockerapi.Client
}

func (e engineClient) Tail(ctx context.Context, id string, lines int) ([]string, error) {
	reader, err := e.Logs(ctx, id, dockerapi.LogsOptions{Tail: lines})
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var tail []string
	for {
		line, err := reader.Next()
		if line.Text != "" {
			tail = append(tail, line.Text)
		}
		if err != nil {
			// io.EOF ou une coupure du flux : ce qui a été lu suffit.
			return tail, nil
		}
	}
}

// updatePhase dit où en est la montée que le marqueur suit.
type updatePhase string

const (
	// La nouvelle version tourne, sa santé est jugée.
	phaseWatching updatePhase = "watching"
	// La version d'avant est remise, sa santé est jugée à son tour.
	phaseRestoring updatePhase = "restoring"
)

// Ce que le retour fait de l'.env : rien, le remettre depuis la copie, ou le
// retirer parce que la montée l'a créé.
const (
	envUntouched = ""
	envRestore   = "restore"
	envRemove    = "remove"
)

// updateMarker est écrit dans l'état de l'agent AVANT la première écriture du
// dossier du service.
type updateMarker struct {
	RunID   string `json:"run_id"`
	Project string `json:"project"`
	// Folder : le dossier du service sous la racine ; le projet Compose reste
	// Project (le nom du marqueur, la fenêtre, les conteneurs).
	Folder   string                    `json:"folder"`
	Phase    updatePhase               `json:"phase"`
	Deadline time.Time                 `json:"deadline"`
	Safety   agentwire.ServiceRollback `json:"safety"`
	Env      string                    `json:"env,omitempty"`
	// Drawn : les noms que la montée a fait tirer ; le retour garde leurs
	// lignes (R-SEC-5), jamais leurs valeurs dans le marqueur.
	Drawn []string `json:"drawn,omitempty"`
	// Les clés des fichiers déclarés gardés sous conf.previous/ ; Conf dit que
	// la montée les a gardés (un marqueur d'avant n'y touche pas).
	Conf     bool     `json:"conf,omitempty"`
	ConfKeys []string `json:"conf_keys,omitempty"`
	// Les redémarrages déjà comptés par conteneur avant la montée : seuls
	// ceux d'après sont un défaut.
	Restarts map[string]int `json:"restarts,omitempty"`
	// Les étapes et le rapport de la montée, notés quand la fenêtre s'ouvre.
	Trail deployTrail `json:"trail"`
	// Keep : une santé mauvaise ne fait pas revenir (R-D2-5, R-VIE-4) ;
	// First : un premier déploiement, sans version d'avant gardée ;
	// FirstStart : la commande à lancer une fois la santé bonne (R-D2-15).
	Keep       bool                   `json:"keep,omitempty"`
	First      bool                   `json:"first,omitempty"`
	FirstStart *agentwire.UnitCommand `json:"first_start,omitempty"`
	// La route à poser une fois la santé bonne, ou à retirer (Route vide),
	// et ses adresses (R-D5-4) : la reprise la pose comme l'ordre l'aurait
	// fait. ServiceID vide : un marqueur d'avant T07-07, la route reste.
	ServiceID string                   `json:"service_id,omitempty"`
	Addresses []agentwire.RouteAddress `json:"addresses,omitempty"`
	Route     string                   `json:"route,omitempty"`
	// UserHashes : l'empreinte de chaque mot de passe que l'ordre a porté,
	// par utilisateur, à écrire avec la route (R-D5-21) ; jamais le mot de
	// passe, que l'agent ne garde pas.
	UserHashes map[string]string `json:"user_hashes,omitempty"`
}

var errMarkerCorrupt = errors.New("service update marker unreadable")

func markerNameOf(project string) string {
	return markerPrefix + project + markerSuffix
}

func (m updateMarker) validate() error {
	switch {
	case m.RunID == "" || len(m.RunID) > 64:
		return errors.New("run id")
	case !agentwire.IsComposeProject(m.Project):
		return errors.New("project")
	case !agentwire.IsServiceFolder(m.Folder):
		return errors.New("folder")
	case m.Phase != phaseWatching && m.Phase != phaseRestoring:
		return fmt.Errorf("phase %q", m.Phase)
	case !m.Safety.IsValid():
		return errors.New("safety")
	case m.Env != envUntouched && m.Env != envRestore && m.Env != envRemove:
		return fmt.Errorf("env %q", m.Env)
	case !areEnvNames(m.Drawn):
		return errors.New("drawn names")
	case m.First && m.Phase == phaseRestoring:
		return errors.New("a first deployment has nothing to go back to")
	case m.FirstStart != nil && (!shape.UnitName(m.FirstStart.Unit) || !agentwire.IsUnitCommand(m.FirstStart.Command)):
		return errors.New("first start")
	case m.ServiceID == "" && (m.Route != "" || len(m.Addresses) > 0):
		return errors.New("route without service")
	case m.ServiceID != "" && agentwire.CheckRoute(m.Route, m.ServiceID, m.Addresses) != nil:
		return errors.New("route")
	case !areUserHashesOf(m.UserHashes, m.Addresses):
		return errors.New("user hashes")
	}
	if _, ok := step.CleanAll(m.Trail.Steps, agentwire.MaxActionSteps); !ok {
		return errors.New("steps")
	}
	return nil
}

// areEnvNames : des noms d'.env valides, sans doublon, en nombre borné.
func areEnvNames(names []string) bool {
	if len(names) > agentwire.MaxEnvNames {
		return false
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !agentwire.IsComposeEnvKey(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// loadMarker rend le marqueur d'un projet : found faux s'il n'y en a pas,
// errMarkerCorrupt (enveloppé) s'il existe et ne se lit pas.
func (t dockerTools) loadMarker(project string) (marker updateMarker, found bool, err error) {
	content, err := fsx.ReadPrivate(t.stateDir, markerNameOf(project), maxMarkerBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return updateMarker{}, false, nil
	}
	if err != nil {
		return updateMarker{}, false, fmt.Errorf("%w: %w", errMarkerCorrupt, err)
	}
	if err := json.Unmarshal(content, &marker); err != nil {
		return updateMarker{}, false, fmt.Errorf("%w: %w", errMarkerCorrupt, err)
	}
	// Un agent d'avant R-D1-7 n'écrivait pas le dossier : c'était le projet.
	if marker.Folder == "" {
		marker.Folder = marker.Project
	}
	if err := marker.validate(); err != nil {
		return updateMarker{}, false, fmt.Errorf("%w: %w", errMarkerCorrupt, err)
	}
	return marker, true, nil
}

func (t dockerTools) saveMarker(marker updateMarker) error {
	content, err := json.Marshal(marker)
	if err != nil {
		return fmt.Errorf("encode service update marker: %w", err)
	}
	return fsx.WriteAtomic(t.stateDir, markerNameOf(marker.Project), content, markerMode)
}

func (t dockerTools) removeMarker(project string) error {
	if err := t.stateDir.Remove(markerNameOf(project)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return fsx.SyncDir(t.stateDir, ".")
}

// updateWatches tient les projets jugés : une montée dont la santé se juge,
// puis, si elle ne tient pas, qui revient en arrière. Le juge des ordres la lit
// pour refuser ce qui vise un projet jugé ; docker.rollback n'a de sens que
// pendant la veille de santé.
type updateWatches struct {
	mu   sync.Mutex
	open map[string]chan struct{}
}

func (w *updateWatches) begin(project string) <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.open == nil {
		w.open = map[string]chan struct{}{}
	}
	vetoed := make(chan struct{})
	w.open[project] = vetoed
	return vetoed
}

func (w *updateWatches) end(project string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.open, project)
}

// judging dit si une montée de ce projet est jugée, veille de santé ou retour
// compris. Sans effet sur la fenêtre, contrairement à veto.
func (w *updateWatches) judging(project string) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, isOpen := w.open[project]
	return isOpen
}

// anyJudging dit si une montée est jugée, quel que soit le projet.
func (w *updateWatches) anyJudging() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.open) > 0
}

// veto demande le retour de la fenêtre ouverte du projet ; faux s'il n'y en a
// pas, ou si le retour est déjà demandé.
func (w *updateWatches) veto(project string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	vetoed, isOpen := w.open[project]
	if !isOpen {
		return false
	}
	select {
	case <-vetoed:
		return false
	default:
		close(vetoed)
		return true
	}
}

// armRollback garde la version d'avant et écrit le marqueur, avant toute
// écriture du service. Ce qu'il refuse ne laisse rien de plus que des copies.
// Un premier déploiement n'a rien à garder : le marqueur seul rouvre la
// fenêtre après un redémarrage de l'agent.
func (t dockerTools) armRollback(dir *os.Root, job dockerJob) (updateMarker, error) {
	project := job.params.Project
	if t.stateDir == nil {
		return updateMarker{}, refuseWith(agentwire.ReasonStateUnwritable, errors.New("no state dir for the update marker"))
	}
	if _, found, err := t.loadMarker(project); found || err != nil {
		return updateMarker{}, refuseWith(agentwire.ReasonBusy, fmt.Errorf("an update of %s is already being judged", project))
	}
	marker := updateMarker{
		RunID: job.runID, Project: project, Folder: job.params.Folder, Phase: phaseWatching, Safety: *job.params.Rollback,
		Deadline: t.now().Add(time.Duration(job.params.Rollback.HealthWindowSeconds) * time.Second),
		Restarts: t.restartCounts(context.Background(), project),
		Drawn:    job.drawn,
		Keep:     job.params.KeepsOnFailure(), First: !job.update, FirstStart: job.params.FirstStart,
		ServiceID: job.params.ServiceID, Addresses: job.params.Addresses, Route: job.params.Route,
	}
	hashes, err := userHashesOf(job.passwords)
	if err != nil {
		return updateMarker{}, refuseWith(agentwire.ReasonBadOrder, err)
	}
	marker.UserHashes = hashes
	if marker.First {
		if err := t.saveMarker(marker); err != nil {
			return updateMarker{}, refuseWith(agentwire.ReasonStateUnwritable, err)
		}
		return marker, nil
	}
	if err := copyRegular(dir, composeFileName, previousComposeName, composeFileMode, agentwire.MaxComposeBytes); err != nil {
		return updateMarker{}, refuseWith(agentwire.ReasonNoPrevious, err)
	}
	if len(job.set) > 0 {
		marker.Env = envRemove
		if _, err := dir.Lstat(envFileName); err == nil {
			if err := copyRegular(dir, envFileName, previousEnvName, envFileMode, agentwire.MaxComposeBytes); err != nil {
				return updateMarker{}, refuseWith(agentwire.ReasonPathUnwritable, err)
			}
			marker.Env = envRestore
		}
	}
	kept, err := keepConfFiles(dir)
	if err != nil {
		// Un lien listé garde la raison de judgeConfFile (path_outside_right).
		reason := agentwire.ReasonPathUnwritable
		var judged *orderError
		if errors.As(err, &judged) {
			reason, err = judged.reason, judged.cause
		}
		return updateMarker{}, refuseWith(reason, err)
	}
	marker.Conf, marker.ConfKeys = true, kept
	if err := t.saveMarker(marker); err != nil {
		return updateMarker{}, refuseWith(agentwire.ReasonStateUnwritable, err)
	}
	return marker, nil
}

// copyRegular copie un fichier ordinaire du dossier du service ; un lien
// symbolique n'est jamais suivi ; maxBytes est la borne de ce fichier.
func copyRegular(dir *os.Root, from, to string, mode os.FileMode, maxBytes int64) error {
	info, err := dir.Lstat(from)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return fmt.Errorf("%s is not a regular file of a reasonable size", from)
	}
	content, err := dir.ReadFile(from)
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(dir, to, content, mode)
}

// restoreFiles remet le compose.yml, l'.env et les fichiers déclarés d'avant
// la montée. Les lignes que la montée a fait tirer restent dans l'.env : une
// valeur tirée ne se ressaisit pas, et la base qui a démarré avec elle ne
// s'ouvre plus sans (R-SEC-5).
func restoreFiles(dir *os.Root, marker updateMarker) error {
	drawn, err := drawnLinesOf(dir, marker.Drawn)
	if err != nil {
		return err
	}
	if err := copyRegular(dir, previousComposeName, composeFileName, composeFileMode, agentwire.MaxComposeBytes); err != nil {
		return err
	}
	if marker.Conf {
		if err := restoreConfFiles(dir, marker.ConfKeys); err != nil {
			return err
		}
	}
	switch marker.Env {
	case envRestore:
		if err := copyRegular(dir, previousEnvName, envFileName, envFileMode, agentwire.MaxComposeBytes); err != nil {
			return err
		}
	case envRemove:
		if err := dir.Remove(envFileName); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if len(drawn) == 0 {
		return nil
	}
	return mergeEnvFile(dir, drawn)
}

// drawnLinesOf lit dans l'.env d'après la montée les valeurs des noms qu'elle
// a fait tirer ; un nom que la montée n'a pas écrit (elle s'est arrêtée avant)
// n'y est pas.
func drawnLinesOf(dir *os.Root, names []string) (map[string]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	entries, err := readMachineEnv(dir)
	if err != nil {
		return nil, err
	}
	lines := map[string]string{}
	for _, name := range names {
		if value, found := entries[name]; found {
			lines[name] = value
		}
	}
	return lines, nil
}

// restartCounts lit les redémarrages de chaque conteneur du projet ; une
// lecture qui échoue rend une table vide, ce qui compte tout redémarrage.
func (t dockerTools) restartCounts(ctx context.Context, project string) map[string]int {
	containers, err := t.projectContainers(ctx, project)
	if err != nil {
		return nil
	}
	counts := map[string]int{}
	for _, container := range containers {
		counts[container.ID] = container.RestartCount
	}
	return counts
}

// projectContainers inspecte les conteneurs du projet, ceux d'un
// « docker compose run » exclus.
func (t dockerTools) projectContainers(ctx context.Context, project string) ([]dockerapi.Container, error) {
	summaries, err := t.engine.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	var containers []dockerapi.Container
	for _, summary := range summaries {
		if summary.Labels[dockerapi.LabelComposeProject] != project || summary.IsOneOff() {
			continue
		}
		container, err := t.engine.Inspect(ctx, summary.ID)
		if err != nil {
			return nil, err
		}
		containers = append(containers, container)
	}
	return containers, nil
}

type healthVerdict int

const (
	verdictWaiting healthVerdict = iota
	verdictHealthy
	verdictUnhealthy
)

// judgeContainers est la règle de santé de l'agent, la même que
// container.NeedsAttention pour ce qui est en marche (un test de parité les
// tient égales) : un conteneur qui redémarre, est mort ou est « unhealthy » va
// mal ; avec HEALTHCHECK il doit être « healthy » ; sans HEALTHCHECK il doit
// tenir en marche, sans redémarrage, pendant stable. Il rend aussi les
// conteneurs en défaut.
func judgeContainers(containers []dockerapi.Container, restarts map[string]int, now time.Time, stable time.Duration) (healthVerdict, []dockerapi.Container) {
	if len(containers) == 0 {
		return verdictWaiting, nil
	}
	var faulty []dockerapi.Container
	isWaiting := false
	for _, container := range containers {
		switch {
		case isFaulty(container, restarts):
			faulty = append(faulty, container)
		case isSettled(container, now, stable):
		default:
			isWaiting = true
		}
	}
	switch {
	case len(faulty) > 0:
		return verdictUnhealthy, faulty
	case isWaiting:
		return verdictWaiting, nil
	}
	return verdictHealthy, nil
}

func isFaulty(container dockerapi.Container, restarts map[string]int) bool {
	switch container.State.Status {
	case "restarting", "dead", "exited":
		return true
	}
	if container.State.Health != nil && container.State.Health.Status == "unhealthy" {
		return true
	}
	return !container.HasHealthcheck() && container.RestartCount > restarts[container.ID]
}

func isSettled(container dockerapi.Container, now time.Time, stable time.Duration) bool {
	if container.State.Status != "running" {
		return false
	}
	if container.HasHealthcheck() {
		return container.State.Health != nil && container.State.Health.Status == "healthy"
	}
	startedAt, err := time.Parse(time.RFC3339Nano, container.State.StartedAt)
	return err == nil && now.Sub(startedAt) >= stable
}

// watchOutcome dit comment une fenêtre de santé s'est close.
type watchOutcome int

const (
	watchHealthy watchOutcome = iota
	watchUnhealthy
	watchVetoed
)

// watchHealth relit la santé du projet jusqu'à ce qu'elle soit jugée ou que
// l'échéance passe, et rend les conteneurs jugés : ceux en défaut, ou tous
// quand la santé est bonne. Un contexte annulé (l'agent s'arrête) n'est pas un
// verdict : l'erreur revient, le marqueur reste, la reprise jugera.
func (t dockerTools) watchHealth(ctx context.Context, marker updateMarker, vetoed <-chan struct{}) (watchOutcome, []dockerapi.Container, error) {
	stable := time.Duration(marker.Safety.StableSeconds) * time.Second
	var faulty []dockerapi.Container
	for {
		containers, err := t.projectContainers(ctx, marker.Project)
		if ctx.Err() != nil {
			return watchUnhealthy, nil, ctx.Err()
		}
		verdict := verdictWaiting
		if err == nil {
			verdict, faulty = judgeContainers(containers, marker.Restarts, t.now(), stable)
		}
		switch verdict {
		case verdictHealthy:
			return watchHealthy, containers, nil
		case verdictUnhealthy:
			return watchUnhealthy, faulty, nil
		}
		if !t.now().Before(marker.Deadline) {
			return watchUnhealthy, faulty, nil
		}
		select {
		case <-vetoed:
			return watchVetoed, faulty, nil
		default:
		}
		if err := t.pause(ctx, healthPollInterval); err != nil {
			return watchUnhealthy, nil, err
		}
	}
}

// judgeServiceHealth juge un service relancé (docker.health) par la fenêtre
// d'une montée : watchHealth, donc judgeContainers, avec le filet par défaut.
// Rien n'est touché : un service qui ne devient pas sain reste tel quel, et
// l'échec porte le journal des conteneurs en défaut.
func (t dockerTools) judgeServiceHealth(ctx context.Context, dir *os.Root, project string) ([]agentwire.OutputLine, error) {
	safety := agentwire.DefaultServiceRollback()
	marker := updateMarker{
		Project: project, Safety: safety, Restarts: t.restartCounts(ctx, project),
		Deadline: t.now().Add(time.Duration(safety.HealthWindowSeconds) * time.Second),
	}
	outcome, judged, err := t.watchHealth(ctx, marker, nil)
	if err != nil {
		return nil, err
	}
	if outcome == watchHealthy {
		return []agentwire.OutputLine{stdout("healthy")}, nil
	}
	output := []agentwire.OutputLine{stdout("not healthy in time: leaving the service as it is")}
	return output, &orderError{
		reason: agentwire.ReasonServiceUnhealthy, cause: errors.New("the service did not become healthy"),
		captures: t.captureOf(ctx, project, judged, dir, agentwire.CaptureUnhealthy),
	}
}

// settleUpdate juge la montée puis, si elle ne tient pas, revient à la
// version d'avant, une seule fois. Il sert à la fenêtre ouverte par l'ordre et
// à celle que la reprise rouvre après un redémarrage de l'agent ; le marqueur
// est retiré à la fin, sauf si l'agent s'arrête avant (la reprise le relit).
// Le veto de la fenêtre n'est pas lu quand Compose a échoué : elle n'a pas
// été ouverte.
func (t dockerTools) settleUpdate(ctx context.Context, dir *os.Root, window *healthWindow, composeFailed bool) ([]agentwire.OutputLine, error) {
	marker, output := window.marker, window.output
	var captures []agentwire.LogCapture
	if marker.Phase == phaseWatching {
		outcome := watchUnhealthy
		var judged []dockerapi.Container
		if !composeFailed {
			var err error
			outcome, judged, err = t.watchHealth(ctx, marker, window.vetoed)
			// Le verdict est connu : plus de veto, mais le projet reste jugé
			// jusqu'au retour d'avant ou à la fin.
			t.watches.veto(marker.Project)
			if err != nil {
				// L'agent s'arrête : pas de verdict, le marqueur reste.
				return output, err
			}
		}
		if outcome == watchHealthy {
			window.trail.tick(step.DeployHealth, step.StateDone, t.now())
			window.trail.Report.JudgedBy = judgedByOf(judged)
			output = append(output, stdout("healthy"))
			if marker.FirstStart != nil {
				return t.runFirstStart(ctx, dir, window, output)
			}
			return t.routeThenFinish(ctx, window, output)
		}
		if !composeFailed {
			window.trail.tick(step.DeployHealth, step.StateFailed, t.now())
		}
		if marker.Keep || marker.First {
			reason := agentwire.CaptureUnhealthy
			if composeFailed {
				reason = agentwire.CaptureDeployFailed
			}
			captures = t.captureOf(ctx, marker.Project, judged, dir, reason)
			return t.keepUnhealthy(window, output, captures, outcome, composeFailed)
		}
		captures = t.captureOf(ctx, marker.Project, judged, dir, agentwire.CaptureRolledBack)
		output = append(output, stdout(unhealthyLine(outcome, composeFailed)))
		marker.Phase = phaseRestoring
		marker.Trail = *window.trail
		marker.Deadline = t.now().Add(time.Duration(marker.Safety.HealthWindowSeconds) * time.Second)
		if err := t.saveMarker(marker); err != nil {
			return output, t.rollbackFailed(marker.Project, captures, err)
		}
	} else {
		// Reprise d'un retour déjà commencé : il n'y a plus de veto à porter.
		t.watches.veto(marker.Project)
	}
	restored, err := t.restoreAndUp(ctx, dir, window.root, marker)
	output = append(output, restored...)
	if err != nil {
		return output, t.rollbackFailed(marker.Project, captures, err)
	}
	if err := t.finishMarker(marker.Project); err != nil {
		return output, err
	}
	output = append(output, stdout("restored previous version"))
	return output, &orderError{reason: agentwire.ReasonRolledBackVersion, cause: errors.New("the new version did not become healthy"), captures: captures}
}

// keepUnhealthy clôt une montée qui ne tient pas sans revenir (R-D2-5,
// R-VIE-4) : la base a pu migrer, une personne tranche entre garder et
// revenir. Le veto d'une sonde ne fait pas revenir non plus. Rien n'est
// remis, aucun second up ; la capture des conteneurs en défaut est rapportée.
// Un premier déploiement dont Compose a échoué le dit comme avant. Un
// premier déploiement sans « ne pas revenir » (first_start seul) n'a rien où
// revenir ni rien à trancher : first_deploy_unhealthy.
func (t dockerTools) keepUnhealthy(window *healthWindow, output []agentwire.OutputLine, captures []agentwire.LogCapture, outcome watchOutcome, composeFailed bool) ([]agentwire.OutputLine, error) {
	marker := window.marker
	output = append(output, stdout(keptLine(marker, outcome, composeFailed)))
	if err := t.finishMarker(marker.Project); err != nil {
		return output, err
	}
	reason := agentwire.ReasonUnhealthyKept
	switch {
	case composeFailed && marker.First:
		reason = agentwire.ReasonComposeFailed
	case !marker.Keep:
		reason = agentwire.ReasonFirstDeployUnhealthy
	}
	return output, &orderError{reason: reason, cause: errors.New("the new version did not become healthy, not going back"), captures: captures}
}

func keptLine(marker updateMarker, outcome watchOutcome, composeFailed bool) string {
	switch {
	case !marker.Keep && composeFailed:
		return "compose failed: first deployment, nothing to go back to"
	case !marker.Keep:
		return "not healthy in time: first deployment, nothing to go back to"
	case composeFailed:
		return "compose failed: not going back, the data may have changed"
	case outcome == watchVetoed:
		return "rollback requested by the server: not going back, the data may have changed"
	}
	return "not healthy in time: not going back, the data may have changed"
}

// runFirstStart lance la commande de premier démarrage, une fois la santé
// bonne (R-D2-15), dans un conteneur jetable de son unité. Sa sortie est
// masquée comme celle de Compose. Si elle échoue, le service reste tel quel
// (ses conteneurs tournent, leur journal se lit) : first_start_failed.
func (t dockerTools) runFirstStart(ctx context.Context, dir *os.Root, window *healthWindow, output []agentwire.OutputLine) ([]agentwire.OutputLine, error) {
	marker := window.marker
	window.trail.tick(step.DeployFirstStart, step.StateRunning, t.now())
	lines, err := t.compose.Run(ctx, path.Join(window.root, marker.Folder), marker.Project, marker.FirstStart.Unit, true, marker.FirstStart.Command)
	if isAgentStopping(err) {
		// Pas de verdict : le marqueur reste, la reprise rejuge et relance.
		return output, err
	}
	window.trail.tick(step.DeployFirstStart, stepStateOf(err), t.now())
	output = withLastLines(output, redactLines(lines, envSecrets(envOf(dir), t.logger), redact.EnvMarker))
	if err != nil {
		// Aucune route : santé, premier démarrage, puis adresse (QA-36).
		if finishErr := t.finishMarker(marker.Project); finishErr != nil {
			return output, finishErr
		}
		return output, failWith(agentwire.ReasonFirstStartFailed, err)
	}
	return t.routeThenFinish(ctx, window, output)
}

// routeThenFinish pose ou retire la route du service, une fois la santé
// bonne (et le premier démarrage fait), seul point où elle s'écrit
// (R-D5-4), puis retire le marqueur. Un arrêt de l'agent entre les deux
// laisse le marqueur : la reprise rejuge la santé et repose la même route.
func (t dockerTools) routeThenFinish(ctx context.Context, window *healthWindow, output []agentwire.OutputLine) ([]agentwire.OutputLine, error) {
	marker := window.marker
	if marker.ServiceID != "" {
		output = withLastLines(output, t.settleRoute(ctx, window.root, marker.ServiceID, marker.Addresses, marker.Route, marker.UserHashes))
	}
	return output, t.finishMarker(marker.Project)
}

// withLastLines ajoute des lignes à une sortie, puis garde ses dernières
// lignes : un résultat en porte au plus MaxOutputLines.
func withLastLines(output, lines []agentwire.OutputLine) []agentwire.OutputLine {
	output = append(output, lines...)
	return output[max(len(output)-agentwire.MaxOutputLines, 0):]
}

func unhealthyLine(outcome watchOutcome, composeFailed bool) string {
	switch {
	case composeFailed:
		return "compose failed: going back"
	case outcome == watchVetoed:
		return "rollback requested by the server: going back"
	}
	return "not healthy in time: going back"
}

// restoreAndUp remet les fichiers d'avant, relance Compose et juge la version
// revenue. Elle ne rend rien si elle va bien.
func (t dockerTools) restoreAndUp(ctx context.Context, dir *os.Root, root string, marker updateMarker) ([]agentwire.OutputLine, error) {
	if err := restoreFiles(dir, marker); err != nil {
		return nil, err
	}
	secrets := envSecrets(envOf(dir), t.logger)
	lines, err := t.compose.Up(ctx, path.Join(root, marker.Folder), marker.Project)
	tail := redactLines(lines[max(len(lines)-agentSummaryLines*2, 0):], secrets, redact.EnvMarker)
	if err != nil {
		return tail, err
	}
	// Les conteneurs de la version d'avant sont recréés : leurs redémarrages
	// repartent de zéro.
	marker.Restarts = nil
	outcome, _, err := t.watchHealth(ctx, marker, nil)
	if err != nil {
		return tail, err
	}
	if outcome != watchHealthy {
		return tail, errors.New("the previous version is not healthy either")
	}
	return tail, nil
}

// finishMarker retire le marqueur : la montée est jugée.
func (t dockerTools) finishMarker(project string) error {
	if err := t.removeMarker(project); err != nil {
		return failWith(agentwire.ReasonStateUnwritable, err)
	}
	return nil
}

// rollbackFailed clôt la montée quand la version d'avant n'a pas pu être
// remise, ou ne tient pas non plus : on s'arrête là, jamais de seconde
// remise en état. Le marqueur est retiré, l'agent n'y reviendrait pas.
func (t dockerTools) rollbackFailed(project string, captures []agentwire.LogCapture, cause error) error {
	if err := t.removeMarker(project); err != nil {
		cause = errors.Join(cause, err)
	}
	return &orderError{reason: agentwire.ReasonRollbackFailed, cause: cause, captures: captures}
}

// captureOf prend le journal de chaque unité en défaut, valeurs de l'.env
// masquées (R-G1-3, R-D3-9) : une capture par unité, la raison dite. Sans
// conteneur désigné (Compose a échoué), ceux du projet. Elle lit le journal en
// un coup (Tail) : elle ne prend aucune place de suivi (MaxAgentFollows).
func (t dockerTools) captureOf(ctx context.Context, project string, faulty []dockerapi.Container, dir *os.Root, reason string) []agentwire.LogCapture {
	if len(faulty) == 0 {
		faulty, _ = t.projectContainers(ctx, project)
	}
	env := envOf(dir)
	secrets := envSecrets(env, t.logger)
	masking := envMasking(env)
	var captures []agentwire.LogCapture
	for _, container := range faulty {
		lines := t.containerLines(ctx, container, secrets)
		if len(lines) == 0 {
			continue
		}
		captures = append(captures, fitCapture(unitOf(container), reason, t.now(), lines, masking))
	}
	return captures
}

// containerLines rend les dernières lignes du journal d'un conteneur, nettoyées
// et masquées.
func (t dockerTools) containerLines(ctx context.Context, container dockerapi.Container, secrets []string) []string {
	tail, err := t.engine.Tail(ctx, container.ID, agentwire.MaxCaptureLines)
	if err != nil {
		return nil
	}
	var lines []string
	for _, raw := range tail {
		if text := cleanLine(raw); text != "" {
			lines = append(lines, redact.Text(text, secrets, redact.EnvMarker))
		}
	}
	return lines
}

// unitOf rend l'unité que le label de la marque donne au conteneur, à défaut
// son nom.
func unitOf(container dockerapi.Container) string {
	if unit := container.Config.Labels[brand.LabelPrefix+containerfact.LabelUnit]; unit != "" {
		return unit
	}
	return container.ShortName()
}

// fitCapture garde les dernières lignes, cinquante au plus et huit Kio : ce
// qui est écarté, la capture le dit (truncated).
func fitCapture(unit, reason string, at time.Time, lines []string, masking string) agentwire.LogCapture {
	kept := lines[max(len(lines)-agentwire.MaxCaptureLines, 0):]
	total := 0
	for index := len(kept) - 1; index >= 0; index-- {
		total += len(kept[index]) + 1
		if total > agentwire.MaxCaptureBytes {
			kept = kept[index+1:]
			break
		}
	}
	return agentwire.LogCapture{
		Unit: unit, Reason: reason, CapturedAt: at.Unix(), Lines: kept,
		Truncated: len(kept) < len(lines) || len(lines) >= agentwire.MaxCaptureLines, Masking: masking,
	}
}

// healthWindow est une montée dont Compose a tourné et dont la santé reste à
// juger. Elle est déjà déclarée ouverte ; la juger est judgeWindow, hors de la
// file des ordres longs (R-D1-6).
type healthWindow struct {
	root   string
	marker updateMarker
	vetoed <-chan struct{}
	output []agentwire.OutputLine
	// La santé s'y coche, son verdict s'y note.
	trail *deployTrail
}

// openWindow déclare la fenêtre du projet ouverte, avant que l'ordre long ne
// rende la main : le juge des ordres la voit tout de suite.
func (t dockerTools) openWindow(root string, marker updateMarker, output []agentwire.OutputLine, trail *deployTrail) *healthWindow {
	return &healthWindow{root: root, marker: marker, vetoed: t.watches.begin(marker.Project), output: output, trail: trail}
}

// safeUpdate est une montée de version avec filet : garder la version
// d'avant, écrire, lancer Compose. La santé se juge ensuite, dans la fenêtre
// rendue : elle ne tient pas la file. Sans fenêtre (Compose a échoué), le
// retour à la version d'avant se fait ici.
func (t dockerTools) safeUpdate(ctx context.Context, dir *os.Root, job dockerJob, summary []agentwire.OutputLine) ([]agentwire.OutputLine, *healthWindow, error) {
	marker, err := t.armRollback(dir, job)
	if err != nil {
		return summary, nil, err
	}
	written, err := t.writeFiles(dir, job)
	summary = append(summary, written...)
	job.trail.tick(step.DeployFiles, stepStateOf(err), t.now())
	if err != nil {
		return summary, nil, t.abandonBeforeUp(dir, marker, err)
	}
	ran, err := t.runPreDeploy(ctx, dir, job)
	if err != nil {
		return withLastLines(summary, ran), nil, t.abandonBeforeUp(dir, marker, err)
	}
	env := envOf(dir)
	lines, upErr := t.compose.Up(ctx, path.Join(job.root, job.params.Folder), job.params.Project)
	t.noteUp(ctx, job.trail, job.params.Project, env, upErr)
	lines = redactLines(lines, envSecrets(env, t.logger), redact.EnvMarker)
	output := append(summary, lines[max(len(lines)-(agentwire.MaxOutputLines-len(summary)), 0):]...)
	if upErr != nil {
		output, err := t.settleUpdate(ctx, dir, &healthWindow{root: job.root, marker: marker, output: output, trail: job.trail}, true)
		return output, nil, err
	}
	job.trail.tick(step.DeployHealth, step.StateRunning, t.now())
	marker.Trail = *job.trail
	if err := t.saveMarker(marker); err != nil {
		// Le marqueur d'avant reste : une reprise jugerait sans les étapes
		// déjà cochées, la montée n'en est pas moins jugée.
		t.logger.Warn("service update marker not updated with its steps", "project", marker.Project, "error", err)
	}
	return output, t.openWindow(job.root, marker, output, job.trail), nil
}

// abandonBeforeUp clôt une montée arrêtée avant up : rien n'a tourné, la
// version d'avant est remise telle quelle. Un premier déploiement n'en a
// pas : deployService retire le dossier.
func (t dockerTools) abandonBeforeUp(dir *os.Root, marker updateMarker, cause error) error {
	if !marker.First {
		if restoreErr := restoreFiles(dir, marker); restoreErr != nil {
			return t.rollbackFailed(marker.Project, nil, errors.Join(cause, restoreErr))
		}
	}
	return errors.Join(cause, t.removeMarker(marker.Project))
}

// runPreDeploy lance les commandes d'avant, dans l'ordre, chacune dans un
// conteneur jetable de son unité, sur l'image du compose qui vient d'être
// écrit : la nouvelle (R-D2-6). La première qui échoue arrête les suivantes,
// et up ne part pas. Sur une montée, les dépendances qui tournent servent la
// commande telles quelles (--no-deps) : un échec laisse l'ancienne version
// entière ; au premier déploiement, Compose les démarre. La sortie est
// masquée comme celle de Compose ; seule celle d'un échec revient. Le
// rapport note qu'elles ont été lancées.
func (t dockerTools) runPreDeploy(ctx context.Context, dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
	if len(job.params.PreDeploy) == 0 {
		return nil, nil
	}
	job.trail.Report.PreDeployRan = true
	secrets := envSecrets(envOf(dir), t.logger)
	for _, command := range job.params.PreDeploy {
		lines, err := t.compose.Run(ctx, path.Join(job.root, job.params.Folder), job.params.Project, command.Unit, !job.update, command.Command)
		if err != nil {
			return redactLines(lines, secrets, redact.EnvMarker), failWith(agentwire.ReasonPreDeployFailed, err)
		}
	}
	return nil, nil
}

// resumeUpdates reprend les montées qu'un redémarrage de l'agent a coupées
// pendant leur fenêtre. Un marqueur illisible est écarté bruyamment, sans
// aucune action sur le service.
func (r *orderRunner) resumeUpdates(ctx context.Context) {
	if r.stateDir == nil {
		return
	}
	entries, err := fs.ReadDir(r.stateDir.FS(), ".")
	if err != nil {
		r.logger.Error("list service update markers", "error", err)
		return
	}
	var names []string
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, markerPrefix) && strings.HasSuffix(name, markerSuffix) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		project := strings.TrimSuffix(strings.TrimPrefix(name, markerPrefix), markerSuffix)
		r.resumeUpdate(ctx, project)
	}
}

func (r *orderRunner) resumeUpdate(ctx context.Context, project string) {
	marker, found, err := r.docker.loadMarker(project)
	if err != nil || !found {
		r.logger.Error("service update marker unreadable, dropped", "project", project, "error", err)
		if removeErr := r.docker.removeMarker(project); removeErr != nil {
			r.logger.Error("remove service update marker", "project", project, "error", removeErr)
		}
		return
	}
	r.logger.Warn("resuming an interrupted service update", "project", project, "run_id", marker.RunID, "phase", string(marker.Phase))
	// Rouverte ici, avant le flux, hors de la file : pleine, elle ne perd pas la reprise.
	trail := marker.Trail
	window := r.docker.openWindow(r.servicesRoot(), marker, []agentwire.OutputLine{stdout("resumed after an agent restart")}, &trail)
	r.judgeInBackground(ctx, window, func(output []agentwire.OutputLine, err error) {
		r.results.push(dockerResultOf(marker.RunID, output, trail, err))
	})
}

// judgeInBackground juge la fenêtre dans une goroutine qui vit avec l'agent
// (ctx), pas avec le flux ni avec la file ; report dit le verdict. Un arrêt de
// l'agent n'est pas un verdict : rien n'est rapporté, le marqueur reste.
func (r *orderRunner) judgeInBackground(ctx context.Context, window *healthWindow, report func([]agentwire.OutputLine, error)) {
	go func() {
		output, err := r.docker.judgeWindow(ctx, window)
		if isAgentStopping(err) {
			r.logger.Warn("agent stopping during a health window, it will resume", "project", window.marker.Project)
			return
		}
		report(output, err)
	}()
}

// judgeWindow rouvre le dossier du service et juge la montée ; la fenêtre se
// ferme à la fin, verdict rendu ou agent arrêté. La fenêtre d'avant une
// coupure a peut-être passé : la reprise juge ce qui tourne maintenant, avec
// le temps qui reste.
func (t dockerTools) judgeWindow(ctx context.Context, window *healthWindow) ([]agentwire.OutputLine, error) {
	marker := window.marker
	defer t.watches.end(marker.Project)
	base, err := os.OpenRoot(window.root)
	if err != nil {
		return nil, t.rollbackFailed(marker.Project, nil, err)
	}
	defer base.Close()
	dir, err := serviceDir(base, marker.Folder, openStages)
	if dir == nil && err == nil {
		err = fmt.Errorf("%s does not exist", marker.Folder)
	}
	if err != nil {
		return nil, t.rollbackFailed(marker.Project, nil, err)
	}
	defer dir.Close()
	return t.settleUpdate(ctx, dir, window, false)
}

// isAgentStopping : l'erreur vient de l'arrêt de l'agent, pas du service.
func isAgentStopping(err error) bool {
	return errors.Is(err, context.Canceled)
}
