package action_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le rapport d'un déploiement, lu par le serveur (T06-17, D2 §5). Les
// rapports s'écrivent en JSON, comme l'agent les envoie : la section
// « deploy » est le contrat du protocole.

// sendServiceDeploy envoie un docker.deploy rattaché au service du banc.
func (b *bench) sendServiceDeploy(t *testing.T) action.Run {
	t.Helper()
	service := b.declareService(t)
	run, err := b.service.SendForService(operator(), action.ServiceOrder{MachineID: machineID, ServiceID: service.ID, Kind: agentwire.KindDockerDeploy})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// deployResult écrit un résultat avec sa section deploy, en JSON.
func deployResult(t *testing.T, runID string, state agentwire.ActionState, section string) agentwire.ActionReport {
	t.Helper()
	text := fmt.Sprintf(`{"results":[{"run_id":%q,"state":%q,"deploy":%s}]}`, runID, state, section)
	var report agentwire.ActionReport
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatalf("report %s: %v", text, err)
	}
	return report
}

func digestOf(letter string) string {
	return "sha256:" + strings.Repeat(letter, 64)
}

// envNamesJSON rend count noms de variable, en liste JSON.
func envNamesJSON(count int) string {
	names := make([]string, 0, count)
	for index := range count {
		names = append(names, fmt.Sprintf("VARIABLE_%03d", index))
	}
	encoded, _ := json.Marshal(names)
	return string(encoded)
}

// unitsJSON rend count unités, chacune avec une empreinte.
func unitsJSON(count int) string {
	units := map[string]string{}
	for index := range count {
		units[fmt.Sprintf("unit%02d", index)] = digestOf("a")
	}
	encoded, _ := json.Marshal(units)
	return string(encoded)
}

// deploymentStepKeys : les étapes d'un déploiement, dans l'ordre de l'agent.
var deploymentStepKeys = []step.Key{step.DeployFiles, step.DeployImages, step.DeployStarted, step.DeployHealth}

// sendDeployment envoie un docker.deploy qui écrit sa version, comme le geste
// de déploiement (deploy) le fait.
func sendDeployment(t *testing.T, b *bench) action.Run {
	t.Helper()
	service := b.declareService(t)
	run, err := b.service.SendForService(operator(), action.ServiceOrder{
		MachineID: machineID, ServiceID: service.ID, Kind: agentwire.KindDockerDeploy,
		Release: &action.ReleaseDraft{Snapshot: json.RawMessage(`{}`), Actor: audit.Operator("lucas")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// releaseOfRun rend ce que la version écrite par le run garde de son
// rapport : les empreintes et ce qui a jugé la santé.
func releaseOfRun(t *testing.T, b *bench, run action.Run) (digests map[string]string, judgedBy string) {
	t.Helper()
	releases, err := b.db.ListServiceReleases(context.Background(), run.ServiceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range releases {
		if release.RunID == run.ID {
			return release.ImageDigests, release.JudgedBy
		}
	}
	t.Fatalf("no release for run %s in %+v", run.ID, releases)
	return nil, ""
}

// R-GESTE-4 : les étapes d'un déploiement, rapportées par l'agent, se lisent
// dans gesture_steps sous run:<id>, dans l'ordre où il les a cochées ;
// chaque clé a son libellé dans chaque catalogue (déclarée une fois par
// step.Define). Aucune table de D2 ne les garde (store,
// TestR_GESTE_4_OnlyGestureStepsKeepsTheSteps).
func TestR_GESTE_4_DeploymentStepsAreReadFromGestureSteps(t *testing.T) {
	keys := deploymentStepKeys
	if len(keys) != 4 {
		t.Fatalf("a deployment has four steps (write, pull, up, health), got %v", keys)
	}
	b := newBenchReporting(t, "docker.deploy,docker.update")
	run := b.sendServiceDeploy(t)
	at := benchNow.Add(time.Second)
	tick := func(done int, running bool) []step.Step {
		var steps []step.Step
		for index, key := range keys[:done] {
			steps = append(steps, step.Step{Key: key, State: step.StateDone, At: at.Add(time.Duration(index) * time.Second)})
		}
		if running {
			steps = append(steps, step.Step{Key: keys[done], State: step.StateRunning, At: at.Add(time.Duration(done) * time.Second)})
		}
		return steps
	}
	for _, reported := range []agentwire.ActionResult{
		{RunID: run.ID, State: agentwire.ActionAccepted, Steps: tick(1, true)},
		{RunID: run.ID, State: agentwire.ActionAccepted, Steps: tick(2, true)},
		{RunID: run.ID, State: agentwire.ActionSucceeded, Steps: tick(4, false)},
	} {
		if err := b.service.Record(context.Background(), machineID, agentwire.ActionReport{Results: []agentwire.ActionResult{reported}}); err != nil {
			t.Fatal(err)
		}
	}
	read, err := b.db.GetActionRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []step.Key
	for _, one := range read.Steps {
		got = append(got, one.Key)
		if one.State != step.StateDone {
			t.Errorf("step %s read %s", one.Key, one.State)
		}
	}
	if !slices.Equal(got, keys) {
		t.Fatalf("steps read %v, want %v in this order", got, keys)
	}
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range lang.Codes() {
		known := catalogs.For(code).Keys()
		for _, key := range keys {
			if !slices.Contains(known, string(key)) {
				t.Errorf("%s.toml has no label for %s", code, key)
			}
		}
	}
}

// La section deploy se borne : un rapport qui en sort est refusé en entier,
// et le run ne bouge pas. Un nom porte le motif d'un nom (jamais « NOM=… »
// ni une longueur), une empreinte la forme sha256:<64 hex>, une unité le nom
// d'une unité.
func TestDeployReport_RefusesASectionOutsideTheProtocol(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy,docker.update")
	run := b.sendServiceDeploy(t)
	app := `{"app":"` + digestOf("a") + `"}`
	for name, section := range map[string]string{
		"one name too many":             `{"image_digests":` + app + `,"env_names":` + envNamesJSON(agentwire.MaxEnvNames+1) + `}`,
		"a name with its value":         `{"image_digests":` + app + `,"env_names":["DB_PASSWORD=s3cr3t"]}`,
		"a name with its length":        `{"image_digests":` + app + `,"env_names":["DB_PASSWORD:16"]}`,
		"a name that starts with 1":     `{"image_digests":` + app + `,"env_names":["1PASSWORD"]}`,
		"a name of 65 characters":       `{"image_digests":` + app + `,"env_names":["A` + strings.Repeat("B", 64) + `"]}`,
		"a name with a control":         `{"image_digests":` + app + `,"env_names":["A\u001b[2J"]}`,
		"an empty name":                 `{"image_digests":` + app + `,"env_names":[""]}`,
		"a digest without algorithm":    `{"image_digests":{"app":"` + strings.Repeat("a", 64) + `"}}`,
		"a digest of another algorithm": `{"image_digests":{"app":"sha512:` + strings.Repeat("a", 128) + `"}}`,
		"a digest in capitals":          `{"image_digests":{"app":"sha256:` + strings.Repeat("A", 64) + `"}}`,
		"a digest too short":            `{"image_digests":{"app":"sha256:` + strings.Repeat("a", 63) + `"}}`,
		"a digest with a reference":     `{"image_digests":{"app":"nextcloud@` + digestOf("a") + `"}}`,
		"a unit that climbs":            `{"image_digests":{"../app":"` + digestOf("a") + `"}}`,
		"a unit with a space":           `{"image_digests":{"my app":"` + digestOf("a") + `"}}`,
		"an empty unit":                 `{"image_digests":{"":"` + digestOf("a") + `"}}`,
		"one unit too many":             `{"image_digests":` + unitsJSON(agentwire.MaxComposeUnits+1) + `}`,
		"a verdict of the server":       `{"image_digests":` + app + `,"judged_by":"probes"}`,
		"a verdict outside the list":    `{"image_digests":` + app + `,"judged_by":"manual"}`,
		"a file that climbs":            `{"files":{"web/../../.env":"` + strings.Repeat("ab", 32) + `"}}`,
		"a file without unit":           `{"files":{"nginx.conf":"` + strings.Repeat("ab", 32) + `"}}`,
		"a file digest prefixed":        `{"files":{"web/nginx.conf":"sha256:` + strings.Repeat("ab", 32) + `"}}`,
		"a file digest in capitals":     `{"files":{"web/nginx.conf":"` + strings.Repeat("AB", 32) + `"}}`,
		"one file too many":             `{"files":` + filesJSON(agentwire.MaxConfFiles+1) + `}`,
	} {
		err := b.service.Record(context.Background(), machineID, deployResult(t, run.ID, agentwire.ActionSucceeded, section))
		if !errors.Is(err, action.ErrReportInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if runs := b.runs(t); runs[0].State != action.StateSent {
		t.Fatalf("a refused report moved the run: %+v", runs[0])
	}
}

// Ce que le protocole porte passe : 128 noms, 32 unités, un verdict de
// l'agent ou aucun.
func TestDeployReport_AcceptsASectionWithinTheProtocol(t *testing.T) {
	for name, section := range map[string]string{
		"the most names and units": `{"image_digests":` + unitsJSON(agentwire.MaxComposeUnits) + `,"judged_by":"healthcheck","env_names":` + envNamesJSON(agentwire.MaxEnvNames) + `}`,
		"stable":                   `{"image_digests":{"app":"` + digestOf("b") + `"},"judged_by":"stable","env_names":["url","database__connection__password"]}`,
		"not judged":               `{"image_digests":{"app":"` + digestOf("c") + `","db":"` + digestOf("d") + `"}}`,
		"a unit with a dot":        `{"image_digests":{"app.v2":"` + digestOf("e") + `"}}`,
		"the most files":           `{"files":` + filesJSON(agentwire.MaxConfFiles) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			b := newBenchReporting(t, "docker.deploy,docker.update")
			run := b.sendServiceDeploy(t)
			if err := b.service.Record(context.Background(), machineID, deployResult(t, run.ID, agentwire.ActionSucceeded, section)); err != nil {
				t.Fatal(err)
			}
			if read, err := b.db.GetActionRun(context.Background(), run.ID); err != nil || read.State != action.StateSucceeded {
				t.Fatalf("run %+v %v", read, err)
			}
		})
	}
}

// R-D2-1 : la version garde l'empreinte de chaque unité et ce qui a jugé la
// santé, tels que le rapport qui l'a close les dit ; un rapport rejoué après
// ne la réécrit pas. Un rapport qui ne juge pas la laisse à « none ».
func TestR_D2_1_TheReleaseKeepsTheDigestsAndTheJudgeOfItsReport(t *testing.T) {
	b := newBenchReporting(t, "docker.deploy,docker.update")
	run := sendDeployment(t, b)
	section := `{"image_digests":{"app":"` + digestOf("a") + `","db":"` + digestOf("b") + `"},"judged_by":"healthcheck","env_names":["DB_PASSWORD"]}`
	if err := b.service.Record(context.Background(), machineID, deployResult(t, run.ID, agentwire.ActionSucceeded, section)); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"app": digestOf("a"), "db": digestOf("b")}
	if digests, judgedBy := releaseOfRun(t, b, run); !maps.Equal(digests, want) || judgedBy != "healthcheck" {
		t.Fatalf("release keeps %v judged by %q, want %v by healthcheck", digests, judgedBy, want)
	}
	replayed := `{"image_digests":{"app":"` + digestOf("f") + `"},"judged_by":"stable"}`
	if err := b.service.Record(context.Background(), machineID, deployResult(t, run.ID, agentwire.ActionSucceeded, replayed)); err != nil {
		t.Fatal(err)
	}
	if digests, judgedBy := releaseOfRun(t, b, run); !maps.Equal(digests, want) || judgedBy != "healthcheck" {
		t.Fatalf("a replayed report rewrote the release: %v by %q", digests, judgedBy)
	}

	unjudged := newBenchReporting(t, "docker.deploy,docker.update")
	first := sendDeployment(t, unjudged)
	section = `{"image_digests":{"app":"` + digestOf("a") + `"}}`
	if err := unjudged.service.Record(context.Background(), machineID, deployResult(t, first.ID, agentwire.ActionSucceeded, section)); err != nil {
		t.Fatal(err)
	}
	if _, judgedBy := releaseOfRun(t, unjudged, first); judgedBy != "none" {
		t.Fatalf("an unjudged release reads %q, want none", judgedBy)
	}
}

// filesJSON : la section files de count fichiers déclarés, une empreinte
// chacun.
func filesJSON(count int) string {
	entries := make([]string, 0, count)
	for index := range count {
		entries = append(entries, `"web/f`+strconv.Itoa(index)+`.conf":"`+strings.Repeat("ab", 32)+`"`)
	}
	return "{" + strings.Join(entries, ",") + "}"
}
