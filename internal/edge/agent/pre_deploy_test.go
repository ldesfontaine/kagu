package agent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/redact"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les commandes d'avant déploiement (pre_deploy), les unités qui migrent au
// démarrage (migrates_on_start) et la commande de premier démarrage
// (first_start), vues de l'agent.

// ranCommand est une commande que le faux Compose a reçue, avec ce qu'il
// voyait du dossier à ce moment-là.
type ranCommand struct {
	dir     string
	project string
	unit    string
	command []string
	// startDependencies : Compose démarre les dépendances de l'unité (sans
	// --no-deps).
	startDependencies bool
	// upsBefore : les Up déjà faits quand la commande part.
	upsBefore int
}

// commandCompose est fakeCompose qui note les commandes qu'il lance.
type commandCompose struct {
	*fakeCompose
	runs []ranCommand
	// onRun est appelé à chaque commande, avec son rang (de 1 à N) ; ses
	// lignes et son erreur sont celles de la commande.
	onRun func(rank int, ran ranCommand) ([]agentwire.OutputLine, error)
}

func (c *commandCompose) Run(_ context.Context, dir, project, unit string, startDependencies bool, command []string) ([]agentwire.OutputLine, error) {
	ran := ranCommand{dir: dir, project: project, unit: unit, command: slices.Clone(command), startDependencies: startDependencies, upsBefore: len(c.upDirs)}
	c.runs = append(c.runs, ran)
	if c.onRun == nil {
		return nil, nil
	}
	return c.onRun(len(c.runs), ran)
}

// withCommands branche le faux Compose qui lance des commandes sur les outils
// du banc.
func withCommands(b *dockerBench) *commandCompose {
	commands := &commandCompose{fakeCompose: b.compose}
	b.tools.compose = commands
	return commands
}

func unitCommand(unit string, command ...string) agentwire.UnitCommand {
	return agentwire.UnitCommand{Unit: unit, Command: command}
}

// Une valeur de l'.env de la machine, pour le masquage : pas un secret.
const preDeploySecret = "mot-de-passe-de-test-0042" // gitleaks:allow

func alwaysHealthy(b *safetyBench) func(int, time.Duration) []dockerapi.Container {
	return func(_ int, since time.Duration) []dockerapi.Container {
		return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, b.now)}
	}
}

// R-D2-6 (ferme le ticket, avec R-D2-5) : une commande d'avant tourne dans le
// conteneur de la NOUVELLE image, avant up ; si elle échoue, up ne part
// jamais, l'ancienne version reste décrite sur la machine, la raison est
// pre_deploy_failed et la sortie de la commande revient, masquée comme celle
// de Compose (D2 §6).
func TestR_D2_6_AFailedPreDeployStopsBeforeUp(t *testing.T) {
	b := newSafetyBench(t)
	commands := withCommands(b.dockerBench)
	b.engine.states = alwaysHealthy(b)
	if err := os.WriteFile(b.path("nextcloud", envFileName), []byte("POSTGRES_PASSWORD="+preDeploySecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldCompose := b.read(t, composeFileName)
	job := b.upgradeJob()
	job.params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}
	var composeAtRun string
	commands.onRun = func(int, ranCommand) ([]agentwire.OutputLine, error) {
		composeAtRun = b.read(t, composeFileName)
		return []agentwire.OutputLine{
			{Stream: "stdout", Line: "MIGRATION"},
			{Stream: "stderr", Line: "password " + preDeploySecret + " refused"},
		}, errors.New("exit status 1")
	}

	output, err := b.tools.deployAndJudge(context.Background(), job)

	if got := updateReasonOf(t, err); got != agentwire.ReasonPreDeployFailed {
		t.Fatalf("reason %q (%v)", got, err)
	}
	if len(b.compose.upDirs) != 0 {
		t.Fatalf("compose up ran %d times after a failed command", len(b.compose.upDirs))
	}
	want := ranCommand{dir: b.path("nextcloud"), project: "nextcloud", unit: "app", command: []string{"php", "occ", "upgrade"}}
	if len(commands.runs) != 1 || !sameCommand(commands.runs[0], want) {
		t.Fatalf("commands %+v, want %+v", commands.runs, want)
	}
	if composeAtRun != newerCompose {
		t.Fatal("the command did not run against the new compose (the new image)")
	}
	if b.read(t, composeFileName) != oldCompose || b.markerExists() {
		t.Fatalf("the previous version is not described any more (marker %v)", b.markerExists())
	}
	text := lineTexts(output)
	if !strings.Contains(text, "MIGRATION") || strings.Contains(text, preDeploySecret) || !strings.Contains(text, redact.EnvMarker) {
		t.Fatalf("output not kept or not masked:\n%s", text)
	}
	// La commande a tourné : la version est en échec, pas refusée.
	if result := dockerResultOf("run_up", output, deployTrail{}, err); result.State != agentwire.ActionFailed {
		t.Fatalf("state %q", result.State)
	}
}

// firstDeployWithPreDeploy : l'ordre docker.deploy d'un premier déploiement
// avec une commande d'avant, sans fenêtre (le serveur n'en met pas sans
// first_start). L'agent l'accepte tel quel.
func firstDeployWithPreDeploy(t *testing.T, b *safetyBench) dockerJob {
	t.Helper()
	job := b.job(false)
	job.runID = "run_first"
	job.params.DataDirs = []string{"app"}
	job.params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}
	if _, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: job.runID, Kind: agentwire.KindDockerDeploy, Params: mustMarshal(t, job.params)}), "/srv/workspace", false); refused != nil {
		t.Fatalf("the order was refused: %+v", refused)
	}
	return job
}

// R-D2-6 (relecture 1 de T06-20) : au premier déploiement, sans fenêtre,
// la commande d'avant tourne aussi, avant up, et le rapport le dit.
func TestR_D2_6_AFirstDeploymentRunsPreDeployBeforeUp(t *testing.T) {
	b := newFirstStartBench(t)
	commands := withCommands(b.dockerBench)
	job := firstDeployWithPreDeploy(t, b)

	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatal(err)
	}

	want := ranCommand{dir: b.path("nextcloud"), project: "nextcloud", unit: "app", command: []string{"php", "occ", "upgrade"}}
	if len(commands.runs) != 1 || !sameCommand(commands.runs[0], want) || commands.runs[0].upsBefore != 0 {
		t.Fatalf("commands %+v, want %+v before up", commands.runs, want)
	}
	if len(b.compose.upDirs) != 1 {
		t.Fatalf("ups %d", len(b.compose.upDirs))
	}
	if !job.trail.Report.PreDeployRan {
		t.Fatal("the report does not say the commands ran")
	}
}

// R-D2-6 : au premier déploiement, une commande d'avant qui échoue arrête
// avant up : pre_deploy_failed, sortie masquée, et le dossier du service est
// retiré (22-fonctionnement.md, « Si ça échoue »).
func TestR_D2_6_AFailedPreDeployOnAFirstDeploymentStopsBeforeUp(t *testing.T) {
	b := newFirstStartBench(t)
	commands := withCommands(b.dockerBench)
	job := firstDeployWithPreDeploy(t, b)
	setEnv(&job, map[string]string{"POSTGRES_PASSWORD": preDeploySecret})
	commands.onRun = func(int, ranCommand) ([]agentwire.OutputLine, error) {
		return []agentwire.OutputLine{{Stream: "stderr", Line: "password " + preDeploySecret + " refused"}}, errors.New("exit status 1")
	}

	output, err := b.tools.deployAndJudge(context.Background(), job)

	if got := updateReasonOf(t, err); got != agentwire.ReasonPreDeployFailed {
		t.Fatalf("reason %q (%v)", got, err)
	}
	if len(commands.runs) != 1 || len(b.compose.upDirs) != 0 {
		t.Fatalf("commands %d, ups %d", len(commands.runs), len(b.compose.upDirs))
	}
	if _, statErr := os.Stat(b.path("nextcloud")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the service folder stayed: %v", statErr)
	}
	if text := lineTexts(output); strings.Contains(text, preDeploySecret) || !strings.Contains(text, redact.EnvMarker) {
		t.Fatalf("output not masked:\n%s", text)
	}
	result := dockerResultOf(job.runID, output, *job.trail, err)
	if result.State != agentwire.ActionFailed || result.Deploy == nil || !result.Deploy.PreDeployRan {
		t.Fatalf("state %q, deploy %+v", result.State, result.Deploy)
	}
}

// R-D2-6 : les commandes tournent dans l'ordre, chacune avant up ; la
// première qui échoue arrête les suivantes.
func TestR_D2_6_TheCommandsRunInOrderAndTheFirstFailureStops(t *testing.T) {
	pre := []agentwire.UnitCommand{unitCommand("app", "first"), unitCommand("app", "second"), unitCommand("db", "third")}
	t.Run("all succeed", func(t *testing.T) {
		b := newSafetyBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = alwaysHealthy(b)
		job := b.upgradeJob()
		job.params.PreDeploy = pre
		if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		if got := commandNames(commands.runs); !slices.Equal(got, []string{"app first", "app second", "db third"}) {
			t.Fatalf("commands %v", got)
		}
		for _, ran := range commands.runs {
			if ran.upsBefore != 0 {
				t.Fatalf("%v ran after up", ran.command)
			}
		}
		if len(b.compose.upDirs) != 1 {
			t.Fatalf("ups %d", len(b.compose.upDirs))
		}
	})
	t.Run("the second fails", func(t *testing.T) {
		b := newSafetyBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = alwaysHealthy(b)
		commands.onRun = func(rank int, _ ranCommand) ([]agentwire.OutputLine, error) {
			if rank == 2 {
				return nil, errors.New("exit status 2")
			}
			return nil, nil
		}
		job := b.upgradeJob()
		job.params.PreDeploy = pre
		_, err := b.tools.deployAndJudge(context.Background(), job)
		if got := updateReasonOf(t, err); got != agentwire.ReasonPreDeployFailed {
			t.Fatalf("reason %q (%v)", got, err)
		}
		if got := commandNames(commands.runs); !slices.Equal(got, []string{"app first", "app second"}) || len(b.compose.upDirs) != 0 {
			t.Fatalf("commands %v, ups %d", got, len(b.compose.upDirs))
		}
	})
}

// Piège du ticket : une liste d'arguments, jamais un shell. Ce qu'un shell
// lirait ($(…), ;, ${…}, une option en tête) arrive tel quel, un élément par
// argument ; l'agent n'interpole rien, le secret se lit dans l'environnement
// du conteneur (R-D2-15).
func TestR_D2_6_ACommandIsAListOfArgumentsNeverAShell(t *testing.T) {
	b := newSafetyBench(t)
	commands := withCommands(b.dockerBench)
	b.engine.states = alwaysHealthy(b)
	hostile := []string{"--entrypoint=sh", "-c", "$(id) ; rm -rf / ; echo ${POSTGRES_PASSWORD}", "a b", "`uname`"}
	job := b.upgradeJob()
	job.params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", hostile...)}
	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if len(commands.runs) != 1 || commands.runs[0].unit != "app" || !slices.Equal(commands.runs[0].command, hostile) {
		t.Fatalf("commands %+v", commands.runs)
	}
}

// Le vrai Compose : « docker compose … -p <projet> run --rm -T [--no-deps]
// <unité> <arguments> », sous le même environnement remplacé qu'up ; l'unité
// est suivie de la commande, rien ne s'intercale, et aucun « sh -c » n'est
// ajouté. Une option en tête de la commande est un argument du conteneur,
// pas de Compose. --no-deps sur une montée seulement (ARB-102).
func TestExecCompose_RunPassesTheCommandAsArguments(t *testing.T) {
	t.Setenv("KAGU_TEST_SECRET", "ne-doit-pas-passer")
	command := []string{"--entrypoint=sh", "-c", "id; echo $HOME"}
	for name, run := range map[string]struct {
		startDependencies bool
		want              []string
	}{
		"first deployment": {true, slices.Concat([]string{"run", "--rm", "-T", "app"}, command)},
		"update":           {false, slices.Concat([]string{"run", "--rm", "-T", "--no-deps", "app"}, command)},
	} {
		t.Run(name, func(t *testing.T) {
			program := fakeDocker(t, "echo MIGRATION\n")
			runner := execCompose{path: program, environment: composeEnvironment("/home/kagu", "")}
			output, err := runner.Run(context.Background(), "/srv/workspace/nextcloud", "nextcloud", "app", run.startDependencies, command)
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimSuffix(readNote(t, program, "args"), "\n"), "\n")
			if len(args) == 0 || args[0] != "compose" {
				t.Fatalf("arguments %q", args)
			}
			project := slices.Index(args, "-p")
			if project < 0 || project+1 >= len(args) || args[project+1] != "nextcloud" {
				t.Fatalf("project not fixed: %q", args)
			}
			if after := args[project+2:]; !slices.Equal(after, run.want) {
				t.Fatalf("after -p nextcloud %q, want exactly %q", after, run.want)
			}
			assertComposeEnvironment(t, readNote(t, program, "env"), "HOME=/home/kagu")
			if !strings.Contains(lineTexts(output), "MIGRATION") {
				t.Fatalf("output %q", lineTexts(output))
			}
		})
	}
}

// R-D2-6 (ARB-102) : un ordre docker.update, une version d'avant tourne, lance
// ses commandes d'avant sans toucher aux dépendances (--no-deps) : la base de
// la version qui tourne n'est ni recréée ni changée d'image si la commande
// échoue. Un ordre docker.deploy (premier déploiement) les démarre.
func TestR_D2_6_AnUpdateRunsPreDeployWithoutTouchingTheDependencies(t *testing.T) {
	for _, order := range []struct {
		kind              agentwire.Kind
		startDependencies bool
	}{
		{agentwire.KindDockerUpdate, false},
		{agentwire.KindDockerDeploy, true},
	} {
		t.Run(string(order.kind), func(t *testing.T) {
			update := order.kind == agentwire.KindDockerUpdate
			b := newSafetyBench(t)
			params := b.upgradeJob().params
			if !update {
				b = newFirstStartBench(t)
				params = b.job(false).params
			}
			params.DataDirs = []string{"app"}
			commands := withCommands(b.dockerBench)
			b.engine.states = alwaysHealthy(b)
			params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}
			job, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_order", Kind: order.kind, Params: mustMarshal(t, params)}), b.root, update)
			if refused != nil {
				t.Fatalf("the order was refused: %+v", refused)
			}

			if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
				t.Fatal(err)
			}

			if len(commands.runs) != 1 || commands.runs[0].startDependencies != order.startDependencies {
				t.Fatalf("commands %+v, want startDependencies %v", commands.runs, order.startDependencies)
			}
		})
	}
}

// R-D2-5 (ferme le ticket, avec R-D2-6) : après une commande d'avant, ou avec
// une unité qui migre au démarrage, une santé mauvaise ne fait pas revenir
// l'agent : aucun restoreFiles, aucun second up, raison unhealthy_kept, le
// journal des conteneurs en défaut rapporté. Sans l'un ni l'autre, le filet
// revient comme avant (témoin).
func TestR_D2_5_PreDeployOrMigratesOnStartNeverGoesBackAlone(t *testing.T) {
	unhealthy := func(b *safetyBench) func(int, time.Duration) []dockerapi.Container {
		return func(ups int, since time.Duration) []dockerapi.Container {
			if ups == 1 {
				return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, b.now)}
			}
			return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, b.now)}
		}
	}
	for name, fields := range map[string]func(*agentwire.DockerParams){
		"after a pre_deploy command": func(params *agentwire.DockerParams) {
			params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}
		},
		"with migrates_on_start": func(params *agentwire.DockerParams) { params.MigratesOnStart = []string{"app"} },
	} {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			withCommands(b.dockerBench)
			b.engine.states = unhealthy(b)
			b.engine.tails["app"] = []string{"migration 42 applied"}
			job := b.upgradeJob()
			fields(&job.params)

			output, err := b.tools.deployAndJudge(context.Background(), job)

			if got := updateReasonOf(t, err); got != agentwire.ReasonUnhealthyKept {
				t.Fatalf("reason %q (%v)", got, err)
			}
			if b.read(t, composeFileName) != newerCompose {
				t.Fatal("the previous compose was put back: the agent went back alone")
			}
			if len(b.compose.upDirs) != 1 || b.markerExists() {
				t.Fatalf("ups %d, marker %v", len(b.compose.upDirs), b.markerExists())
			}
			result := dockerResultOf("run_up", output, deployTrail{}, err)
			if result.State != agentwire.ActionFailed || !strings.Contains(captureText(result.LogCaptures), "migration 42 applied") {
				t.Fatalf("state %q, captures %+v", result.State, result.LogCaptures)
			}
		})
	}
	t.Run("neither: the safety net goes back", func(t *testing.T) {
		b := newSafetyBench(t)
		b.engine.states = unhealthy(b)
		_, err := b.tools.deployAndJudge(context.Background(), b.upgradeJob())
		if got := updateReasonOf(t, err); got != agentwire.ReasonRolledBackVersion {
			t.Fatalf("reason %q (%v)", got, err)
		}
	})
}

// R-VIE-4 : un agent qui redémarre pendant la fenêtre ne revient pas seul non
// plus. Le marqueur garde qu'il ne faut pas revenir ; la reprise juge et
// rend unhealthy_kept.
func TestR_D2_5_AnAgentRestartInTheWindowDoesNotGoBackAloneEither(t *testing.T) {
	b := newSafetyBench(t)
	withCommands(b.dockerBench)
	restarted := false
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		if restarted {
			return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, b.now)}
		}
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	normalPause := b.tools.pause
	b.tools.pause = func(context.Context, time.Duration) error { return context.Canceled }
	job := b.upgradeJob()
	job.params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}

	if _, err := b.tools.deployAndJudge(context.Background(), job); !errors.Is(err, context.Canceled) {
		t.Fatalf("the agent did not stop in the window: %v", err)
	}
	marker, found, err := b.tools.loadMarker("nextcloud")
	if err != nil || !found {
		t.Fatalf("marker %v %v", found, err)
	}

	restarted, b.tools.pause = true, normalPause
	_, err = b.tools.judgeWindow(context.Background(), b.tools.openWindow(b.root, marker, nil, &deployTrail{}))
	if got := updateReasonOf(t, err); got != agentwire.ReasonUnhealthyKept {
		t.Fatalf("reason %q (%v)", got, err)
	}
	if b.read(t, composeFileName) != newerCompose || len(b.compose.upDirs) != 1 || b.markerExists() {
		t.Fatalf("went back after a restart: ups %d, marker %v", len(b.compose.upDirs), b.markerExists())
	}
}

// oneOffEngine : le faux Docker, plus le conteneur jetable d'une commande
// d'avant, sorti en erreur et encore listé.
type oneOffEngine struct {
	*fakeEngine
}

func (e oneOffEngine) ListContainers(ctx context.Context) ([]dockerapi.Summary, error) {
	summaries, err := e.fakeEngine.ListContainers(ctx)
	return append(summaries, dockerapi.Summary{ID: "oneoff", Labels: map[string]string{
		dockerapi.LabelComposeProject: "nextcloud", dockerapi.LabelComposeOneOff: "True",
	}}), err
}

func (e oneOffEngine) Inspect(ctx context.Context, id string) (dockerapi.Container, error) {
	if id == "oneoff" {
		found := dockerapi.Container{ID: "oneoff", Name: "/nextcloud-app-run-1"}
		found.State.Status = "exited"
		return found, nil
	}
	return e.fakeEngine.Inspect(ctx, id)
}

// Piège du ticket : le conteneur jetable de « docker compose run » n'entre
// pas dans le jugement (projectContainers l'exclut). Garde : verte
// aujourd'hui, elle doit le rester.
func TestR_D2_5_TheOneOffContainerOfACommandIsNeverJudged(t *testing.T) {
	b := newSafetyBench(t)
	b.engine.states = alwaysHealthy(b)
	b.tools.engine = oneOffEngine{b.engine}
	if _, err := b.tools.deployAndJudge(context.Background(), b.upgradeJob()); err != nil {
		t.Fatalf("judged on the one-off container: %v", err)
	}
	if b.read(t, composeFileName) != newerCompose {
		t.Fatal("went back because of the one-off container")
	}
}

// Sécurité : l'agent rejuge les commandes de l'ordre (comme CheckCompose) :
// 4 commandes par unité, 16 arguments de 256 octets, aucune vide, aucun
// octet nul ; l'unité nommée est une unité du compose. Hors de là, bad_order
// avant toute écriture. Juste aux bornes, l'ordre passe.
func TestPreDeploy_AnOrderOutOfBoundsIsRefused(t *testing.T) {
	sixteen := make([]string, 16)
	for index := range sixteen {
		sixteen[index] = strings.Repeat("a", 256)
	}
	atBounds := []any{
		unitCommand("app", sixteen...), unitCommand("app", sixteen...), unitCommand("app", sixteen...), unitCommand("app", sixteen...),
		unitCommand("db", "true"),
	}
	// L'ordre tel qu'il arrive : le JSON signé, ces champs en plus.
	read := func(t *testing.T, fields map[string]any) *agentwire.ActionResult {
		t.Helper()
		safety := agentwire.DefaultServiceRollback()
		params := agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}, Rollback: &safety}
		merged := map[string]any{}
		if err := json.Unmarshal(mustMarshal(t, params), &merged); err != nil {
			t.Fatal(err)
		}
		maps.Copy(merged, fields)
		var extended agentwire.DockerParams
		if err := json.Unmarshal(mustMarshal(t, merged), &extended); err != nil {
			t.Fatal(err)
		}
		_, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: agentwire.KindDockerUpdate, Params: mustMarshal(t, extended)}), "/srv/workspace", true)
		return refused
	}
	if refused := read(t, map[string]any{"pre_deploy": atBounds, "migrates_on_start": []string{"app", "db"}, "first_start": unitCommand("app", sixteen...)}); refused != nil {
		t.Fatalf("an order at the bounds was refused: %+v", refused)
	}
	cases := map[string]map[string]any{
		"five commands for a unit":   {"pre_deploy": []any{unitCommand("app", "1"), unitCommand("app", "2"), unitCommand("app", "3"), unitCommand("app", "4"), unitCommand("app", "5")}},
		"seventeen arguments":        {"pre_deploy": []any{unitCommand("app", append(slices.Clone(sixteen), "x")...)}},
		"an argument of 257 bytes":   {"pre_deploy": []any{unitCommand("app", strings.Repeat("a", 257))}},
		"an empty command":           {"pre_deploy": []any{unitCommand("app")}},
		"a nul byte":                 {"pre_deploy": []any{unitCommand("app", "a\x00b")}},
		"a unit not in the compose":  {"pre_deploy": []any{unitCommand("cache", "true")}},
		"a unit that climbs":         {"pre_deploy": []any{unitCommand("../app", "true")}},
		"a unit that is an option":   {"pre_deploy": []any{unitCommand("--volume=/:/host", "true")}},
		"migrates_on_start unknown":  {"migrates_on_start": []string{"cache"}},
		"migrates_on_start twice":    {"migrates_on_start": []string{"app", "app"}},
		"first_start unknown unit":   {"first_start": unitCommand("cache", "true")},
		"first_start empty command":  {"first_start": unitCommand("app")},
		"first_start of 17 argument": {"first_start": unitCommand("app", append(slices.Clone(sixteen), "x")...)},
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			if refused := read(t, fields); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("accepted: %+v", refused)
			}
		})
	}
}

// Sécurité : un premier déploiement ne porte la santé à juger qu'avec une
// commande de premier démarrage, et celle-ci ne part jamais sans elle :
// l'agent ne la lancerait pas sur un service dont il n'a pas vu la santé.
func TestFirstStart_TravelsWithItsHealthWindowOnly(t *testing.T) {
	safety := agentwire.DefaultServiceRollback()
	first := unitCommand("app", "true")
	cases := map[string]struct {
		update bool
		params agentwire.DockerParams
		bad    bool
	}{
		"first deployment, first_start and health": {params: agentwire.DockerParams{FirstStart: &first, Rollback: &safety}},
		"first deployment, health alone":           {params: agentwire.DockerParams{Rollback: &safety}, bad: true},
		"first deployment, first_start alone":      {params: agentwire.DockerParams{FirstStart: &first}, bad: true},
		"redeployment, first_start alone":          {update: true, params: agentwire.DockerParams{FirstStart: &first}, bad: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			params := c.params
			params.ServiceID, params.Project, params.Folder, params.Compose, params.DataDirs = "svc_1", "nextcloud", "nextcloud", testCompose, []string{"app"}
			kind := agentwire.KindDockerDeploy
			if c.update {
				kind = agentwire.KindDockerUpdate
			}
			_, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: kind, Params: mustMarshal(t, params)}), "/srv/workspace", c.update)
			if bad := refused != nil && refused.Reason == agentwire.ReasonBadOrder; bad != c.bad {
				t.Fatalf("refused %+v, want bad_order %v", refused, c.bad)
			}
		})
	}
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// R-D2-15, vu de l'agent : la commande de premier démarrage tourne une fois,
// après que le service est jugé sain, jamais avant ; si la santé ne vient
// pas, elle ne tourne pas (first_deploy_unhealthy) ; si elle échoue, la raison est first_start_failed
// et le dossier reste (les conteneurs tournent, leur journal se lit). Un
// redéploiement sans first_start dans l'ordre n'en lance aucune. R-D3-9 : sa
// sortie, réussie ou non, est masquée par l'.env écrit dans le dossier.
func TestR_D2_15_TheAgentRunsFirstStartAfterHealthOnly(t *testing.T) {
	install := []string{"php", "occ", "maintenance:install"}
	firstJob := func(t *testing.T, b *safetyBench) dockerJob {
		job := b.job(false)
		job.runID = "run_first"
		first, safety := unitCommand("app", install...), agentwire.DefaultServiceRollback()
		job.params.FirstStart, job.params.Rollback = &first, &safety
		setEnv(&job, map[string]string{"POSTGRES_PASSWORD": preDeploySecret})
		return job
	}
	healthyAfter := func(b *safetyBench, delay time.Duration) func(int, time.Duration) []dockerapi.Container {
		return func(ups int, since time.Duration) []dockerapi.Container {
			health := "starting"
			if ups > 0 && since >= delay {
				health = "healthy"
			}
			return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
		}
	}
	t.Run("healthy: once, after health", func(t *testing.T) {
		b := newFirstStartBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = healthyAfter(b, 20*time.Second)
		commands.onRun = func(_ int, ran ranCommand) ([]agentwire.OutputLine, error) {
			if ran.upsBefore != 1 || b.now.Sub(b.upAt) < 20*time.Second {
				t.Errorf("first_start ran before the service was healthy (ups %d, %s after up)", ran.upsBefore, b.now.Sub(b.upAt))
			}
			return []agentwire.OutputLine{
				{Stream: "stdout", Line: "Nextcloud was successfully installed"},
				{Stream: "stdout", Line: "admin password " + preDeploySecret},
			}, nil
		}
		output, err := b.tools.deployAndJudge(context.Background(), firstJob(t, b))
		if err != nil {
			t.Fatal(err)
		}
		want := ranCommand{dir: b.path("nextcloud"), project: "nextcloud", unit: "app", command: install}
		if len(commands.runs) != 1 || !sameCommand(commands.runs[0], want) {
			t.Fatalf("commands %+v", commands.runs)
		}
		text := lineTexts(output)
		if !strings.Contains(text, "successfully installed") || strings.Contains(text, preDeploySecret) || !strings.Contains(text, redact.EnvMarker) {
			t.Fatalf("output not kept or not masked:\n%s", text)
		}
	})
	t.Run("never healthy: never run", func(t *testing.T) {
		b := newFirstStartBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = healthyAfter(b, 24*time.Hour)
		_, err := b.tools.deployAndJudge(context.Background(), firstJob(t, b))
		if got := updateReasonOf(t, err); got != agentwire.ReasonFirstDeployUnhealthy {
			t.Fatalf("reason %q (%v)", got, err)
		}
		if len(commands.runs) != 0 {
			t.Fatalf("first_start ran on an unhealthy service: %+v", commands.runs)
		}
	})
	t.Run("failed: first_start_failed, the folder stays", func(t *testing.T) {
		b := newFirstStartBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = healthyAfter(b, 0)
		commands.onRun = func(int, ranCommand) ([]agentwire.OutputLine, error) {
			return []agentwire.OutputLine{{Stream: "stderr", Line: "password " + preDeploySecret + " refused"}}, errors.New("exit status 1")
		}
		output, err := b.tools.deployAndJudge(context.Background(), firstJob(t, b))
		if got := updateReasonOf(t, err); got != agentwire.ReasonFirstStartFailed {
			t.Fatalf("reason %q (%v)", got, err)
		}
		if text := lineTexts(output); strings.Contains(text, preDeploySecret) || !strings.Contains(text, redact.EnvMarker) {
			t.Fatalf("output not masked:\n%s", text)
		}
		if _, statErr := os.Stat(b.path("nextcloud", composeFileName)); statErr != nil {
			t.Fatalf("the service folder was removed: %v", statErr)
		}
	})
	t.Run("a redeployment without first_start runs none", func(t *testing.T) {
		b := newSafetyBench(t)
		commands := withCommands(b.dockerBench)
		b.engine.states = alwaysHealthy(b)
		if _, err := b.tools.deployAndJudge(context.Background(), b.upgradeJob()); err != nil {
			t.Fatal(err)
		}
		if len(commands.runs) != 0 {
			t.Fatalf("commands %+v", commands.runs)
		}
	})
}

// newFirstStartBench : le banc du filet, sans service encore déployé (la
// racine et son témoin restent).
// R-D2-5, R-D2-15 : la commande de premier démarrage seule ne garde pas
// « ne pas revenir » : aucune migration n'est déclarée, personne n'a rien à
// trancher. Un premier déploiement jamais sain finit en échec ordinaire,
// sans second up, sans la lancer, et sans marqueur laissé.
func TestR_D2_15_AFirstStartAloneAwaitsNoDecision(t *testing.T) {
	b := newFirstStartBench(t)
	commands := withCommands(b.dockerBench)
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	job := b.job(false)
	first, safety := unitCommand("app", "php", "occ", "maintenance:install"), agentwire.DefaultServiceRollback()
	job.params.FirstStart, job.params.Rollback = &first, &safety
	if job.params.KeepsOnFailure() {
		t.Fatal("an order with first_start alone keeps an unhealthy version for a decision")
	}

	_, err := b.tools.deployAndJudge(context.Background(), job)
	got := updateReasonOf(t, err)
	if got == agentwire.ReasonUnhealthyKept || got != agentwire.ReasonFirstDeployUnhealthy {
		t.Fatalf("reason %q (%v), want %q", got, err, agentwire.ReasonFirstDeployUnhealthy)
	}
	if len(commands.runs) != 0 {
		t.Fatalf("first_start ran on an unhealthy service: %+v", commands.runs)
	}
	if len(b.compose.upDirs) != 1 {
		t.Fatalf("%d ups, want 1: a first deployment has nothing to go back to", len(b.compose.upDirs))
	}
	if _, found, markerErr := b.tools.loadMarker(job.params.Project); found || markerErr != nil {
		t.Fatalf("marker left behind (found %v, %v)", found, markerErr)
	}
}

func newFirstStartBench(t *testing.T) *safetyBench {
	t.Helper()
	b := newSafetyBench(t)
	if err := os.RemoveAll(b.path("nextcloud")); err != nil {
		t.Fatal(err)
	}
	b.compose.upDirs, b.compose.projects = nil, nil
	return b
}

func sameCommand(got, want ranCommand) bool {
	return got.dir == want.dir && got.project == want.project && got.unit == want.unit && slices.Equal(got.command, want.command)
}

func commandNames(runs []ranCommand) []string {
	names := []string{}
	for _, ran := range runs {
		names = append(names, ran.unit+" "+strings.Join(ran.command, " "))
	}
	return names
}

// R-VIE-4, ARB-85 : le veto d'une sonde pendant une fenêtre ouverte avec une
// commande d'avant ne fait pas revenir l'agent : unhealthy_kept, l'ancienne
// description n'est pas remise, aucun second up.
func TestR_D2_5_AProbeVetoDoesNotGoBackAloneEither(t *testing.T) {
	b := newSafetyBench(t)
	withCommands(b.dockerBench)
	sawVeto := false
	b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		if ups == 1 && since > 10*time.Second && !sawVeto {
			sawVeto = b.tools.watches.veto("nextcloud")
		}
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	job := b.upgradeJob()
	job.params.PreDeploy = []agentwire.UnitCommand{unitCommand("app", "php", "occ", "upgrade")}

	_, err := b.tools.deployAndJudge(context.Background(), job)

	if !sawVeto {
		t.Fatal("the veto found no open window")
	}
	if got := updateReasonOf(t, err); got != agentwire.ReasonUnhealthyKept {
		t.Fatalf("reason %q (%v)", got, err)
	}
	if b.read(t, composeFileName) != newerCompose || len(b.compose.upDirs) != 1 || b.markerExists() {
		t.Fatalf("went back on a veto: ups %d, marker %v", len(b.compose.upDirs), b.markerExists())
	}
}

// Un premier déploiement qui attend sa santé pour first_start : un
// redémarrage de l'agent rouvre la fenêtre par le marqueur, juge, puis lance
// la commande ; il n'y a rien à remettre (pas de version d'avant).
func TestR_D2_15_AnAgentRestartBeforeTheFirstStartResumesIt(t *testing.T) {
	b := newFirstStartBench(t)
	commands := withCommands(b.dockerBench)
	restarted := false
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		health := "starting"
		if restarted {
			health = "healthy"
		}
		return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
	}
	normalPause := b.tools.pause
	b.tools.pause = func(context.Context, time.Duration) error { return context.Canceled }
	job := b.job(false)
	job.runID = "run_first"
	first, safety := unitCommand("app", "php", "occ", "maintenance:install"), agentwire.DefaultServiceRollback()
	job.params.FirstStart, job.params.Rollback = &first, &safety

	if _, err := b.tools.deployAndJudge(context.Background(), job); !errors.Is(err, context.Canceled) {
		t.Fatalf("the agent did not stop in the window: %v", err)
	}
	marker, found, err := b.tools.loadMarker("nextcloud")
	if err != nil || !found || !marker.First || marker.Keep || marker.FirstStart == nil {
		t.Fatalf("marker %+v %v %v", marker, found, err)
	}
	if len(commands.runs) != 0 {
		t.Fatal("first_start ran before the health was judged")
	}

	restarted, b.tools.pause = true, normalPause
	if _, err := b.tools.judgeWindow(context.Background(), b.tools.openWindow(b.root, marker, nil, &deployTrail{})); err != nil {
		t.Fatal(err)
	}
	if len(commands.runs) != 1 || b.markerExists() {
		t.Fatalf("commands %+v, marker %v", commands.runs, b.markerExists())
	}
}
