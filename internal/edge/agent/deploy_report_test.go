package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le rapport d'un déploiement (T06-17, D2 §5) : l'empreinte tirée de l'image
// de chaque unité, le verdict de santé, les noms de l'.env que Compose lit.
// Les tests lisent le résultat comme le serveur le reçoit, en JSON : la
// section « deploy » est le contrat du protocole.

// deployReportOf lance l'ordre comme le worker le fait (deployService, puis la
// fenêtre de santé s'il en ouvre une) et rend ce qui part au serveur.
func deployReportOf(b *dockerBench, job dockerJob) agentwire.ActionResult {
	output, err := b.tools.deployAndJudge(context.Background(), job)
	return dockerResultOf(job.runID, output, *job.trail, err)
}

// deploymentStepKeys : les étapes d'un déploiement, dans l'ordre où l'agent
// les coche.
var deploymentStepKeys = []step.Key{step.DeployFiles, step.DeployImages, step.DeployStarted, step.DeployHealth}

// imageEngine joue Docker pour le rapport : les conteneurs, avec leurs labels
// Compose, et les images qu'ils lancent, retrouvées par leur identifiant ou
// par leur nom.
type imageEngine struct {
	containers func() []dockerapi.Container
	images     map[string]dockerapi.Image
	inspected  []string
}

func (e *imageEngine) ListContainers(context.Context) ([]dockerapi.Summary, error) {
	var summaries []dockerapi.Summary
	for _, found := range e.containers() {
		summaries = append(summaries, dockerapi.Summary{ID: found.ID, Labels: found.Config.Labels})
	}
	return summaries, nil
}

func (e *imageEngine) Inspect(_ context.Context, id string) (dockerapi.Container, error) {
	for _, found := range e.containers() {
		if found.ID == id {
			return found, nil
		}
	}
	return dockerapi.Container{}, errors.New("no such container")
}

func (e *imageEngine) Tail(context.Context, string, int) ([]string, error) { return nil, nil }

func (e *imageEngine) InspectImage(_ context.Context, reference string) (dockerapi.Image, error) {
	e.inspected = append(e.inspected, reference)
	image, found := e.images[reference]
	if !found {
		return dockerapi.Image{}, fmt.Errorf("no such image: %s", reference)
	}
	return image, nil
}

// pulledDigest : une empreinte de la forme que Docker note dans RepoDigests.
func pulledDigest(letter string) string {
	return "sha256:" + strings.Repeat(letter, 64)
}

// unitContainer fabrique le conteneur d'une unité, lancé depuis une image
// dont Docker garde l'identifiant (Container.Image) et le nom écrit dans le
// compose (Config.Image).
func unitContainer(id, project, unit, image, imageID string, startedAt time.Time) dockerapi.Container {
	return dockerapi.Container{
		ID: id, Name: "/" + project + "-" + unit + "-1", Image: imageID,
		State: dockerapi.ContainerState{Status: "running", StartedAt: startedAt.Format(time.RFC3339Nano)},
		Config: dockerapi.ContainerConfig{Image: image, Labels: map[string]string{
			dockerapi.LabelComposeProject: project, dockerapi.LabelComposeService: unit,
		}},
	}
}

// pulledImage : une image tirée d'un registre ; repository est le nom tel
// que Docker l'écrit dans RepoDigests. Sans empreinte, l'image est construite
// sur place.
func pulledImage(images map[string]dockerapi.Image, reference, imageID, repository, digest string) {
	image := dockerapi.Image{ID: imageID, RepoTags: []string{reference}}
	if digest != "" {
		image.RepoDigests = []string{repository + "@" + digest}
	}
	images[reference], images[imageID] = image, image
}

// deploySection est la section du rapport telle que le ticket la nomme : rien
// d'autre ne doit y être (une longueur à côté d'un nom est déjà une fuite).
type deploySection struct {
	ImageDigests map[string]string `json:"image_digests"`
	JudgedBy     string            `json:"judged_by"`
	EnvNames     []string          `json:"env_names"`
}

// deploySectionOf lit la section deploy du résultat, comme le serveur la
// reçoit ; found est faux si le résultat n'en a pas.
func deploySectionOf(t *testing.T, result agentwire.ActionResult) (section deploySection, found bool) {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	raw, found := fields["deploy"]
	if !found {
		return deploySection{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&section); err != nil {
		t.Fatalf("the deploy section carries a field outside image_digests, judged_by, env_names: %v (%s)", err, raw)
	}
	return section, true
}

func mustDeploySection(t *testing.T, result agentwire.ActionResult) deploySection {
	t.Helper()
	section, found := deploySectionOf(t, result)
	if !found {
		encoded, _ := json.Marshal(result)
		t.Fatalf("no deploy section in the result: %s", encoded)
	}
	return section
}

// Le motif d'un nom de variable (D1 §5, D3 §5).
var envNameShape = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// reportEnv : un .env tel qu'un opérateur l'écrit ; reportEnvValues, ce qui
// ne doit jamais sortir de la machine.
const reportEnv = "# les secrets du service\n" +
	"DB_PASSWORD=s3cr3t-tres-long\n" +
	"export APP_URL=\"https://cloud.example.org\"\n" +
	"MULTI=\"ligne-une-secrete\nligne-deux-secrete\"\n" +
	"EMPTY=\n" +
	"with_lower='valeur-minuscule' # commentaire\n"

var (
	reportEnvNames  = []string{"APP_URL", "DB_PASSWORD", "EMPTY", "MULTI", "with_lower"}
	reportEnvValues = []string{"s3cr3t-tres-long", "https://cloud.example.org", "ligne-une-secrete", "ligne-deux-secrete", "valeur-minuscule"}
)

// reportBench : un déploiement de nextcloud (app et db) qu'un faux Docker
// montre lancé, chaque image tirée de son dépôt.
type reportBench struct {
	*dockerBench
	engine *imageEngine
}

const (
	appImageID = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	dbImageID  = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

func newReportBench(t *testing.T) *reportBench {
	t.Helper()
	b := &reportBench{dockerBench: newDockerBench(t)}
	started := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	images := map[string]dockerapi.Image{}
	pulledImage(images, "nextcloud:29.0.4", appImageID, "nextcloud", pulledDigest("a"))
	pulledImage(images, "postgres:16.4", dbImageID, "postgres", pulledDigest("b"))
	// Le conteneur d'un « docker compose run » et celui d'un autre projet
	// lancent d'autres images : ni l'un ni l'autre n'est une unité du service.
	pulledImage(images, "nextcloud:28.0.0", "sha256:"+strings.Repeat("3", 64), "nextcloud", pulledDigest("d"))
	oneOff := unitContainer("oneoff", "nextcloud", "app", "nextcloud:28.0.0", "sha256:"+strings.Repeat("3", 64), started)
	oneOff.Config.Labels[dockerapi.LabelComposeOneOff] = "True"
	stranger := unitContainer("stranger", "autre", "app", "nextcloud:28.0.0", "sha256:"+strings.Repeat("3", 64), started)
	b.engine = &imageEngine{images: images, containers: func() []dockerapi.Container {
		return []dockerapi.Container{
			unitContainer("c-app", "nextcloud", "app", "nextcloud:29.0.4", appImageID, started),
			unitContainer("c-db", "nextcloud", "db", "postgres:16.4", dbImageID, started),
			oneOff, stranger,
		}
	}}
	b.tools.engine = b.engine
	return b
}

// firstJobWithEnv : le premier déploiement, une variable dans l'ordre.
func (b *reportBench) firstJobWithEnv() dockerJob {
	job := b.job(false)
	job.runID = "run_deploy"
	setEnv(&job, map[string]string{"DB_PASSWORD": "s3cr3t-tres-long"})
	return job
}

// jobWithEnv : un redéploiement d'un service qui a déjà son dossier, avec
// l'.env que la machine garde (posé à la main, ou d'une prise en main) : le
// rapport en lit les noms, le masque les valeurs.
func (b *reportBench) jobWithEnv(t *testing.T, env string) dockerJob {
	t.Helper()
	if _, _, err := b.tools.deployService(context.Background(), b.job(false)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.path("nextcloud", ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	job := b.job(true)
	job.runID = "run_deploy"
	return job
}

// R-D2-1 : un faux Docker rend RepoDigests ; le rapport porte l'empreinte
// tirée de chaque unité, les noms de l'.env, et aucune valeur.
func TestR_D2_1_TheReportCarriesTheImageDigestOfEachUnit(t *testing.T) {
	b := newReportBench(t)
	result := deployReportOf(b.dockerBench, b.jobWithEnv(t, reportEnv))
	if result.State != agentwire.ActionSucceeded {
		t.Fatalf("deploy %+v", result)
	}
	section := mustDeploySection(t, result)
	want := map[string]string{"app": pulledDigest("a"), "db": pulledDigest("b")}
	if !maps.Equal(section.ImageDigests, want) {
		t.Errorf("image digests %v, want %v (the one-off and the other project are not units)", section.ImageDigests, want)
	}
	if got := slices.Sorted(slices.Values(section.EnvNames)); !slices.Equal(got, reportEnvNames) {
		t.Errorf("env names %v, want %v", got, reportEnvNames)
	}
	// Un premier déploiement ne juge pas la santé (T06-18 pose le filet sur
	// tout redéploiement) : aucun verdict inventé.
	if section.JudgedBy != "" {
		t.Errorf("judged by %q on an order that did not judge", section.JudgedBy)
	}
	assertNoEnvValue(t, result)
}

// Un redéploiement sans .env dans l'ordre : Compose lit celui de la machine,
// le rapport en dit les noms, par la même lecture.
func TestR_D2_1_ARedeploymentNamesTheEnvTheMachineKeeps(t *testing.T) {
	b := newReportBench(t)
	if first := deployReportOf(b.dockerBench, b.jobWithEnv(t, reportEnv)); first.State != agentwire.ActionSucceeded {
		t.Fatalf("first deploy %+v", first)
	}
	again := b.job(true)
	again.runID = "run_redeploy"
	result := deployReportOf(b.dockerBench, again)
	section := mustDeploySection(t, result)
	if got := slices.Sorted(slices.Values(section.EnvNames)); !slices.Equal(got, reportEnvNames) {
		t.Errorf("env names %v, want those of the machine's .env %v", got, reportEnvNames)
	}
	assertNoEnvValue(t, result)
}

// Une image construite sur place n'a pas d'empreinte tirée (PulledDigest rend
// vide) : le rapport ne l'invente pas, et ne prend surtout pas l'identifiant
// de l'image (« sha256:… » lui aussi) pour une empreinte de registre.
func TestR_D2_1_ALocallyBuiltImageHasNoPulledDigest(t *testing.T) {
	b := newReportBench(t)
	pulledImage(b.engine.images, "nextcloud:29.0.4", appImageID, "nextcloud", "")
	section := mustDeploySection(t, deployReportOf(b.dockerBench, b.jobWithEnv(t, reportEnv)))
	if digest := section.ImageDigests["app"]; digest != "" {
		t.Errorf("app was built on the machine, the report says %q", digest)
	}
	if section.ImageDigests["db"] != pulledDigest("b") {
		t.Errorf("db lost its digest: %v", section.ImageDigests)
	}
	for unit, digest := range section.ImageDigests {
		if digest == appImageID || digest == dbImageID {
			t.Errorf("unit %s reports the image id %s as a pulled digest", unit, digest)
		}
	}
}

// Une image tirée d'un autre registre se lit sous son nom complet, comme
// Docker l'écrit dans RepoDigests (registry.Reference.Familiar).
func TestR_D2_1_AnImageOfAnotherRegistryIsReadUnderItsFullName(t *testing.T) {
	b := newReportBench(t)
	// Le même identifiant porte aussi une empreinte du Hub, pour un autre
	// dépôt : elle ne doit pas être prise.
	image := dockerapi.Image{ID: appImageID, RepoDigests: []string{
		"nextcloud@" + pulledDigest("e"), "ghcr.io/acme/nextcloud@" + pulledDigest("f"),
	}}
	b.engine.images["ghcr.io/acme/nextcloud:29.0.4"], b.engine.images[appImageID] = image, image
	containers := b.engine.containers
	b.engine.containers = func() []dockerapi.Container {
		found := containers()
		found[0].Config.Image = "ghcr.io/acme/nextcloud:29.0.4"
		return found
	}
	// L'ordre et le conteneur nomment la même image : le test ne choisit pas
	// où l'agent lit le dépôt (PREP-T06-17.md, P11).
	job := b.jobWithEnv(t, reportEnv)
	compose, _, err := agentwire.RenderCompose("nextcloud", "svc_1", []agentwire.ComposeUnit{
		{Name: "app", Image: "ghcr.io/acme/nextcloud:29.0.4", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	job.params.Compose = string(compose)
	section := mustDeploySection(t, deployReportOf(b.dockerBench, job))
	if got := section.ImageDigests["app"]; got != pulledDigest("f") {
		t.Errorf("app digest %q, want the one of ghcr.io/acme/nextcloud", got)
	}
}

// Les noms de l'.env : 128 au plus, chacun un nom (jamais « NOM=… », jamais
// une longueur à côté).
func TestDeployReport_NamesAtMostTheBoundOfTheEnv(t *testing.T) {
	b := newReportBench(t)
	var env strings.Builder
	for index := range 200 {
		fmt.Fprintf(&env, "VARIABLE_%03d=valeur-numero-%03d\n", index, index)
	}
	section := mustDeploySection(t, deployReportOf(b.dockerBench, b.jobWithEnv(t, env.String())))
	if len(section.EnvNames) == 0 || len(section.EnvNames) > agentwire.MaxEnvNames {
		t.Fatalf("%d env names, want between 1 and %d", len(section.EnvNames), agentwire.MaxEnvNames)
	}
	for _, name := range section.EnvNames {
		if !envNameShape.MatchString(name) {
			t.Errorf("env name %q is not a name", name)
		}
	}
}

// Ce qui sort de l'.env : des noms, rien d'autre. Aucune valeur, dans aucune
// forme que le masquage connaît, nulle part dans le résultat.
func TestDeployReport_NoEnvValueLeavesTheMachine(t *testing.T) {
	b := newReportBench(t)
	result := deployReportOf(b.dockerBench, b.jobWithEnv(t, reportEnv))
	section := mustDeploySection(t, result)
	for _, name := range section.EnvNames {
		if !envNameShape.MatchString(name) {
			t.Errorf("env name %q is not a name", name)
		}
	}
	assertNoEnvValue(t, result)
}

// Un .env que dotenv refuse : Compose le refusera aussi. Le rapport ne
// devient pas une lecture à la main qui laisserait passer une valeur.
func TestDeployReport_ARefusedEnvGivesNoValue(t *testing.T) {
	b := newReportBench(t)
	broken := "DB_PASSWORD=\"s3cr3t-tres-long\nAPP_URL=https://cloud.example.org\n"
	result := deployReportOf(b.dockerBench, b.jobWithEnv(t, broken))
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"s3cr3t-tres-long", "https://cloud.example.org", "cloud.example.org"} {
		if bytes.Contains(encoded, []byte(value)) {
			t.Errorf("value %q left the machine: %s", value, encoded)
		}
	}
	if section, found := deploySectionOf(t, result); found {
		for _, name := range section.EnvNames {
			if !envNameShape.MatchString(name) {
				t.Errorf("env name %q is not a name", name)
			}
		}
	}
}

// Un ordre refusé avant toute écriture n'a rien tiré : aucune empreinte, et
// Docker n'est même pas interrogé sur ses images.
func TestDeployReport_ARefusedOrderReportsNoDigest(t *testing.T) {
	b := newReportBench(t)
	b.free = 1 << 20
	result := deployReportOf(b.dockerBench, b.firstJobWithEnv())
	if result.State != agentwire.ActionRefused || result.Reason != agentwire.ReasonDiskFull {
		t.Fatalf("result %+v", result)
	}
	if section, found := deploySectionOf(t, result); found && len(section.ImageDigests) > 0 {
		t.Errorf("a refused order reports digests %v", section.ImageDigests)
	}
	if len(b.engine.inspected) != 0 {
		t.Errorf("images inspected before anything ran: %v", b.engine.inspected)
	}
}

// updateReportBench : une montée avec filet ; le faux Docker montre l'unité
// app lancée depuis l'image neuve, avec ou sans HEALTHCHECK.
func updateReportBench(t *testing.T, healthcheck bool) (*safetyBench, *imageEngine) {
	t.Helper()
	b := newSafetyBench(t)
	images := map[string]dockerapi.Image{}
	pulledImage(images, "nextcloud:29.0.5", appImageID, "nextcloud", pulledDigest("c"))
	b.engine.states = func(_ int, sinceUp time.Duration) []dockerapi.Container {
		app := unitContainer("app", "nextcloud", "app", "nextcloud:29.0.5", appImageID, b.now.Add(-sinceUp))
		if healthcheck {
			app.Config.Healthcheck = &dockerapi.Healthcheck{Test: []string{"CMD", "true"}}
			health := "starting"
			if sinceUp >= 20*time.Second {
				health = "healthy"
			}
			app.State.Health = &dockerapi.Health{Status: health}
		}
		return []dockerapi.Container{app}
	}
	engine := &imageEngine{images: images, containers: b.engine.current}
	b.tools.engine = engine
	return b, engine
}

// Le verdict est celui que le filet a rendu (judgeContainers) : healthcheck
// quand le conteneur a un HEALTHCHECK, stable quand il a tenu sans.
func TestR_D2_1_AnUpdateSaysWhatJudgedItsHealth(t *testing.T) {
	for name, test := range map[string]struct {
		healthcheck bool
		want        string
	}{
		"with a healthcheck":    {true, "healthcheck"},
		"without a healthcheck": {false, "stable"},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := updateReportBench(t, test.healthcheck)
			result := deployReportOf(b.dockerBench, b.upgradeJob())
			if result.State != agentwire.ActionSucceeded {
				t.Fatalf("update %+v", result)
			}
			section := mustDeploySection(t, result)
			if section.JudgedBy != test.want {
				t.Errorf("judged by %q, want %q", section.JudgedBy, test.want)
			}
			if section.ImageDigests["app"] != pulledDigest("c") {
				t.Errorf("image digests %v", section.ImageDigests)
			}
		})
	}
}

// R-GESTE-4 : l'agent coche ses étapes (écrire, tirer, up, santé) et les rend
// toutes dans le résultat, dans l'ordre ; chacune passe le juge du serveur.
func TestR_GESTE_4_TheAgentReportsItsDeploymentStepsInOrder(t *testing.T) {
	keys := deploymentStepKeys
	b, _ := updateReportBench(t, true)
	result := deployReportOf(b.dockerBench, b.upgradeJob())
	if _, ok := step.CleanAll(result.Steps, agentwire.MaxActionSteps); !ok {
		t.Fatalf("the server would refuse these steps: %+v", result.Steps)
	}
	var got []step.Key
	for _, reported := range result.Steps {
		got = append(got, reported.Key)
		if reported.State != step.StateDone {
			t.Errorf("step %s is %s after a healthy update", reported.Key, reported.State)
		}
	}
	if !slices.Equal(got, keys) {
		t.Fatalf("steps %v, want %v", got, keys)
	}
}

// Compose qui échoue : l'étape « up » est en échec, la santé n'est pas
// cochée faite.
func TestR_GESTE_4_AFailedUpStopsTheSteps(t *testing.T) {
	keys := deploymentStepKeys
	b := newReportBench(t)
	b.compose.upErr = errors.New("pull access denied")
	result := deployReportOf(b.dockerBench, b.firstJobWithEnv())
	states := map[step.Key]step.State{}
	for _, reported := range result.Steps {
		states[reported.Key] = reported.State
	}
	if states[keys[2]] != step.StateFailed {
		t.Errorf("up step %q, want failed (steps %+v)", states[keys[2]], result.Steps)
	}
	if states[keys[3]] == step.StateDone {
		t.Errorf("health ticked done after a failed up: %+v", result.Steps)
	}
}

func assertNoEnvValue(t *testing.T, result agentwire.ActionResult) {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range reportEnvValues {
		for _, form := range []string{value, url.QueryEscape(value), base64.StdEncoding.EncodeToString([]byte(value))} {
			if bytes.Contains(encoded, []byte(form)) {
				t.Errorf("a form of an env value left the machine: %q", form)
			}
		}
	}
}

// Un projet qui mêle un conteneur avec HEALTHCHECK et un sans : la santé a
// tenu par le critère le plus faible, stable.
func TestR_D2_1_AMixedProjectIsJudgedStable(t *testing.T) {
	withCheck := dockerapi.Container{Config: dockerapi.ContainerConfig{Healthcheck: &dockerapi.Healthcheck{Test: []string{"CMD", "true"}}}}
	if got := judgedByOf([]dockerapi.Container{withCheck, {}}); got != agentwire.JudgedByStable {
		t.Errorf("mixed project judged by %q", got)
	}
	if got := judgedByOf([]dockerapi.Container{withCheck}); got != agentwire.JudgedByHealthcheck {
		t.Errorf("healthchecked project judged by %q", got)
	}
}

// R-GESTE-4 : une montée coupée par un redémarrage de l'agent garde ses
// étapes et ses empreintes dans le marqueur ; la reprise rend le parcours
// entier, la santé cochée, pas seulement le verdict.
func TestR_GESTE_4_AResumedUpdateReportsTheWholeTrail(t *testing.T) {
	b, _ := updateReportBench(t, true)
	_, window, err := b.tools.deployService(context.Background(), b.upgradeJob())
	if err != nil || window == nil {
		t.Fatalf("update did not open its window: %v", err)
	}
	marker, found, err := b.tools.loadMarker("nextcloud")
	if err != nil || !found {
		t.Fatalf("marker %v %v", found, err)
	}
	if len(marker.Trail.Steps) != len(deploymentStepKeys) || marker.Trail.Steps[3].State != step.StateRunning {
		t.Fatalf("marker steps %+v", marker.Trail.Steps)
	}
	// L'agent redémarre : la fenêtre se rouvre depuis le marqueur seul.
	b.tools.watches.end("nextcloud")
	trail := marker.Trail
	resumed := b.tools.openWindow(b.root, marker, []agentwire.OutputLine{stdout("resumed after an agent restart")}, &trail)
	if _, err := b.tools.judgeWindow(context.Background(), resumed); err != nil {
		t.Fatal(err)
	}
	result := dockerResultOf(marker.RunID, nil, trail, nil)
	var keys []step.Key
	for _, reported := range result.Steps {
		keys = append(keys, reported.Key)
		if reported.State != step.StateDone {
			t.Errorf("step %s is %s after a healthy resumed update", reported.Key, reported.State)
		}
	}
	if !slices.Equal(keys, deploymentStepKeys) {
		t.Fatalf("resumed steps %v, want %v", keys, deploymentStepKeys)
	}
	section := mustDeploySection(t, result)
	if section.JudgedBy != agentwire.JudgedByHealthcheck || section.ImageDigests["app"] != pulledDigest("c") {
		t.Fatalf("resumed section %+v", section)
	}
}
