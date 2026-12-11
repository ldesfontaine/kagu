package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/dotenv"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/kit/redact"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// testCompose est celui que le serveur rendrait : l'agent refuse tout autre
// fichier (agentwire.CheckCompose). Seule l'unité app monte des données.
var testCompose = composeFor("nextcloud")

// composeFor rend le compose que le serveur rendrait pour ce projet Compose.
func composeFor(project string) string {
	compose, _, err := agentwire.RenderCompose(project, "svc_1", []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.4", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4"},
	})
	if err != nil {
		panic(err)
	}
	return string(compose)
}

// Un service neuf (R-D1-7) : son dossier a deux étages, son projet Compose
// s'en déduit.
const (
	nestedFolder  = "jiffy/nextcloud-production"
	nestedProject = "jiffy_nextcloud-production"
)

// fakeCompose tient lieu de Docker Compose : il ne lance rien.
type fakeCompose struct {
	version    string
	versionErr error
	lines      []agentwire.OutputLine
	upErr      error
	upDirs     []string
	projects   []string
	// onUp est appelé à chaque Up, avec son rang (de 1 à N) ; son erreur fait
	// échouer ce Up.
	onUp func(rank int) error
	// networks compte les créations de kagu-proxy.
	networks        int
	networkErr      error
	networkRemovals int
	removalErr      error
	// downErr fait échouer Down (docker.remove).
	downErr error
	// Les réseaux de service créés (« id subnet ») et retirés, les liens du
	// proxy (« connect réseau projet », « disconnect … ») dans l'ordre, et
	// les Up qui les suivent (« up projet »).
	serviceNetworks       []string
	serviceNetworkErr     error
	serviceNetworkRemoved []string
	proxyLinks            []string
}

func (f *fakeCompose) Version(context.Context) (string, error) { return f.version, f.versionErr }

func (f *fakeCompose) Up(_ context.Context, dir, project string) ([]agentwire.OutputLine, error) {
	f.upDirs = append(f.upDirs, dir)
	f.proxyLinks = append(f.proxyLinks, "up "+project)
	f.projects = append(f.projects, project)
	if f.onUp != nil {
		if err := f.onUp(len(f.upDirs)); err != nil {
			return f.lines, err
		}
	}
	return f.lines, f.upErr
}

func (f *fakeCompose) Stop(context.Context, string, string) ([]agentwire.OutputLine, error) {
	return nil, nil
}
func (f *fakeCompose) Start(context.Context, string, string) ([]agentwire.OutputLine, error) {
	return nil, nil
}
func (f *fakeCompose) Down(context.Context, string, string) ([]agentwire.OutputLine, error) {
	return nil, f.downErr
}
func (f *fakeCompose) EraseAsRoot(context.Context, string) ([]agentwire.OutputLine, error) {
	return nil, nil
}
func (f *fakeCompose) Run(context.Context, string, string, string, bool, []string) ([]agentwire.OutputLine, error) {
	return nil, nil
}

func (f *fakeCompose) RemoveProxyNetwork(context.Context) ([]agentwire.OutputLine, error) {
	f.networkRemovals++
	return nil, f.removalErr
}

func (f *fakeCompose) CreateServiceNetwork(_ context.Context, serviceID, subnet string) ([]agentwire.OutputLine, error) {
	f.serviceNetworks = append(f.serviceNetworks, serviceID+" "+subnet)
	f.proxyLinks = append(f.proxyLinks, "create "+agentwire.ProxyNetworkOf(serviceID))
	return nil, f.serviceNetworkErr
}

func (f *fakeCompose) RemoveServiceNetwork(_ context.Context, serviceID string) ([]agentwire.OutputLine, error) {
	f.serviceNetworkRemoved = append(f.serviceNetworkRemoved, serviceID)
	f.proxyLinks = append(f.proxyLinks, "rm "+agentwire.ProxyNetworkOf(serviceID))
	return nil, nil
}

func (f *fakeCompose) LinkProxy(_ context.Context, network, proxyProject string) ([]agentwire.OutputLine, error) {
	f.proxyLinks = append(f.proxyLinks, "connect "+network+" "+proxyProject)
	return nil, nil
}

func (f *fakeCompose) UnlinkProxy(_ context.Context, network, proxyProject string) ([]agentwire.OutputLine, error) {
	f.proxyLinks = append(f.proxyLinks, "disconnect "+network+" "+proxyProject)
	return nil, nil
}

func (f *fakeCompose) CreateProxyNetwork(context.Context) ([]agentwire.OutputLine, error) {
	f.networks++
	return nil, f.networkErr
}

// dockerBench : des outils sans Docker, sur une racine temporaire qui
// n'existe pas encore.
type dockerBench struct {
	tools   dockerTools
	compose *fakeCompose
	root    string
	free    uint64
}

var discardLogger = slog.New(slog.DiscardHandler)

func newDockerBench(t *testing.T) *dockerBench {
	t.Helper()
	b := &dockerBench{
		compose: &fakeCompose{version: "2.29.7", lines: []agentwire.OutputLine{{Stream: "stderr", Line: "Container nextcloud-app-1  Started"}}},
		root:    filepath.Join(cleanTempDir(t), "workspace"),
		free:    10 << 30,
	}
	b.tools = dockerTools{
		compose:    b.compose,
		checks:     allowAll(),
		freeBytes:  func(string) (uint64, error) { return b.free, nil },
		writeFiles: writeServiceFiles,
		// Un Docker sans conteneur : le rapport n'y lit aucune empreinte.
		engine: &imageEngine{containers: func() []dockerapi.Container { return nil }},
		now:    time.Now,
		logger: discardLogger,
	}
	return b
}

// cleanTempDir : un dossier dont le chemin passe le juge des racines (ni
// accent ni virgule, que le nom d'un sous-test mettrait dans t.TempDir()).
func cleanTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "workspace")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func (b *dockerBench) job(update bool) dockerJob {
	return dockerJob{
		params: agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app", "db"}},
		update: update, root: b.root, trail: &deployTrail{},
	}
}

// nestedJob est job, pour un service rangé sous le dossier de son projet.
func (b *dockerBench) nestedJob(update bool) dockerJob {
	job := b.job(update)
	job.params.Folder, job.params.Project, job.params.Compose = nestedFolder, nestedProject, composeFor(nestedProject)
	return job
}

func (b *dockerBench) path(parts ...string) string {
	return filepath.Join(append([]string{b.root}, parts...)...)
}

func mode(t *testing.T, name string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func lineTexts(output []agentwire.OutputLine) string {
	texts := make([]string, 0, len(output))
	for _, line := range output {
		texts = append(texts, line.Line)
	}
	return strings.Join(texts, "\n")
}

func deployReasonOf(t *testing.T, err error) string {
	t.Helper()
	var failed *orderError
	if !errors.As(err, &failed) {
		t.Fatalf("not an order error: %v", err)
	}
	return failed.reason
}

func TestDeployService_WritesComposeAndEnvThenRunsUp(t *testing.T) {
	b := newDockerBench(t)
	job := b.job(false)
	setEnv(&job, map[string]string{"CLE": "une valeur de test"}) // gitleaks:allow

	output, err := b.tools.deployAndJudge(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}

	// La racine est neuve : créée en 0755 avec son témoin.
	if got := mode(t, b.root); got != 0o755 {
		t.Errorf("root mode %v", got)
	}
	if info, err := os.Lstat(b.path(brand.WorkspaceMarker)); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the witness file is missing: %v", err)
	}
	if got := mode(t, b.path("nextcloud")); got != 0o700 {
		t.Errorf("service folder mode %v", got)
	}
	if content, err := os.ReadFile(b.path("nextcloud", "compose.yml")); err != nil || string(content) != testCompose || mode(t, b.path("nextcloud", "compose.yml")) != 0o644 {
		t.Errorf("compose.yml %q %v", content, err)
	}
	if content, err := os.ReadFile(b.path("nextcloud", ".env")); err != nil || string(content) != "CLE='une valeur de test'\n" || mode(t, b.path("nextcloud", ".env")) != 0o600 {
		t.Errorf(".env %q %v", content, err)
	}
	for _, name := range []string{"data", "data/app", "data/db"} {
		if got := mode(t, b.path("nextcloud", filepath.FromSlash(name))); got != 0o755 {
			t.Errorf("%s mode %v", name, got)
		}
	}
	if len(b.compose.upDirs) != 1 || b.compose.upDirs[0] != b.path("nextcloud") || b.compose.projects[0] != "nextcloud" {
		t.Errorf("compose up ran in %v as %v", b.compose.upDirs, b.compose.projects)
	}
	text := lineTexts(output)
	for _, want := range []string{"compose 2.29.7", "written compose.yml", "written .env", "data app db", "Container nextcloud-app-1  Started"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "valeur de test") {
		t.Errorf("the .env reached the output:\n%s", text)
	}
	// Aucun reste d'écriture à côté des fichiers.
	entries, _ := os.ReadDir(b.path("nextcloud"))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != ".env compose.yml data" {
		t.Errorf("the folder holds %v", names)
	}
}

func TestDeployService_WithoutEnvWritesNone(t *testing.T) {
	b := newDockerBench(t)
	if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(b.path("nextcloud", ".env")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an .env was written without one: %v", err)
	}
}

func TestDeployService_RefusesAnExistingDirectory(t *testing.T) {
	b := newDockerBench(t)
	if err := os.MkdirAll(b.path("nextcloud"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.path("nextcloud", "compose.yml"), []byte("à la main"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
	if deployReasonOf(t, err) != agentwire.ReasonServiceDirExists {
		t.Fatalf("got %v", err)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", "compose.yml")); string(content) != "à la main" {
		t.Fatal("the existing folder was touched")
	}
	if len(b.compose.upDirs) != 0 {
		t.Fatal("compose ran")
	}
	result := dockerResultOf("run1", nil, deployTrail{}, err)
	if result.State != agentwire.ActionRefused || result.Reason != agentwire.ReasonServiceDirExists {
		t.Fatalf("result %+v", result)
	}
}

func TestUpdateService_RefusesAMissingDirectory(t *testing.T) {
	b := newDockerBench(t)
	_, err := b.tools.deployAndJudge(context.Background(), b.job(true))
	if deployReasonOf(t, err) != agentwire.ReasonServiceDirMissing {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Lstat(b.root); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("a refusal created the root: %v", statErr)
	}
}

// Un redéploiement réécrit le compose.yml et laisse l'.env en place s'il n'en
// vient pas un neuf ; un dossier de données qui existe garde son mode.
func TestUpdateService_KeepsTheEnvWithoutSecret(t *testing.T) {
	b := newDockerBench(t)
	first := b.job(false)
	setEnv(&first, map[string]string{"CLE": "ancienne"}) // gitleaks:allow
	if _, err := b.tools.deployAndJudge(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b.path("nextcloud", "data", "db"), 0o700); err != nil {
		t.Fatal(err)
	}

	second := b.job(true)
	second.params.Compose = strings.Replace(testCompose, "29.0.4", "30.0.0", 1)
	output, err := b.tools.deployAndJudge(context.Background(), second)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", "compose.yml")); !strings.Contains(string(content), "30.0.0") {
		t.Errorf("compose.yml not replaced: %s", content)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", ".env")); string(content) != "CLE='ancienne'\n" {
		t.Errorf(".env changed: %q", content)
	}
	if got := mode(t, b.path("nextcloud", "data", "db")); got != 0o700 {
		t.Errorf("an existing data folder changed mode: %v", got)
	}
	if strings.Contains(lineTexts(output), "written .env") {
		t.Errorf("output says an .env was written:\n%s", lineTexts(output))
	}
	if len(b.compose.upDirs) != 2 {
		t.Errorf("compose ran %d times", len(b.compose.upDirs))
	}

	// Un .env neuf remplace l'ancien.
	third := b.job(true)
	setEnv(&third, map[string]string{"CLE": "neuve"}) // gitleaks:allow
	if _, err := b.tools.deployAndJudge(context.Background(), third); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", ".env")); string(content) != "CLE='neuve'\n" || mode(t, b.path("nextcloud", ".env")) != 0o600 {
		t.Errorf(".env %q", content)
	}
}

func TestDeployService_JudgesTheRoot(t *testing.T) {
	foreign := func(t *testing.T, b *dockerBench) {
		if err := os.MkdirAll(b.root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b.path("autre-chose"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("non vide sans témoin : refusée, rien n'est écrit", func(t *testing.T) {
		b := newDockerBench(t)
		foreign(t, b)
		_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
		if deployReasonOf(t, err) != agentwire.ReasonRootNotOurs {
			t.Fatalf("got %v", err)
		}
		entries, _ := os.ReadDir(b.root)
		if len(entries) != 1 || len(b.compose.upDirs) != 0 {
			t.Fatalf("the foreign root was touched: %v", entries)
		}
	})
	t.Run("non vide avec témoin : la nôtre", func(t *testing.T) {
		b := newDockerBench(t)
		foreign(t, b)
		if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("vide : adoptée, le témoin est posé", func(t *testing.T) {
		b := newDockerBench(t)
		if err := os.MkdirAll(b.root, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(b.path(brand.WorkspaceMarker)); err != nil {
			t.Fatalf("no witness: %v", err)
		}
	})
	t.Run("témoin qui est un lien : pas un témoin", func(t *testing.T) {
		b := newDockerBench(t)
		foreign(t, b)
		if err := os.Symlink(b.path("autre-chose"), b.path(brand.WorkspaceMarker)); err != nil {
			t.Fatal(err)
		}
		_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
		if deployReasonOf(t, err) != agentwire.ReasonRootNotOurs {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("racine mal écrite dans le fichier", func(t *testing.T) {
		b := newDockerBench(t)
		job := b.job(false)
		job.root = "/srv/../etc"
		_, err := b.tools.deployAndJudge(context.Background(), job)
		if deployReasonOf(t, err) != agentwire.ReasonPathUnwritable {
			t.Fatalf("got %v", err)
		}
	})
}

func TestDeployService_StopsOnMissingPrerequisites(t *testing.T) {
	cases := []struct {
		name   string
		change func(*dockerBench)
		reason string
	}{
		{"docker absent", func(b *dockerBench) { b.compose.versionErr = errDockerMissing }, agentwire.ReasonDockerMissing},
		{"greffon compose absent", func(b *dockerBench) { b.compose.versionErr = errors.New("'compose' is not a docker command") }, agentwire.ReasonComposeTooOld},
		{"compose 2.23", func(b *dockerBench) { b.compose.version = "2.23.3" }, agentwire.ReasonComposeTooOld},
		{"compose 1.29", func(b *dockerBench) { b.compose.version = "1.29.2" }, agentwire.ReasonComposeTooOld},
		{"version illisible", func(b *dockerBench) { b.compose.version = "dev" }, agentwire.ReasonComposeTooOld},
		{"disque presque plein", func(b *dockerBench) { b.free = 2<<30 - 1 }, agentwire.ReasonDiskFull},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newDockerBench(t)
			c.change(b)
			_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
			if deployReasonOf(t, err) != c.reason {
				t.Fatalf("got %v, want %s", err, c.reason)
			}
			if _, statErr := os.Lstat(b.root); !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("a refused deployment left the root behind: %v", statErr)
			}
			if len(b.compose.upDirs) != 0 {
				t.Fatal("compose ran")
			}
			if result := dockerResultOf("r", nil, deployTrail{}, err); result.State != agentwire.ActionRefused {
				t.Fatalf("state %s, nothing was written: it is a refusal", result.State)
			}
		})
	}
}

func TestIsComposeNewEnough(t *testing.T) {
	for version, want := range map[string]bool{
		"2.24.0": true, "2.24.0\n": true, "v2.24.0": true, "2.29.7": true, "2.24.0-desktop.1": true, "3.0.0": true,
		"2.100.1": true, "2.23.9": false, "1.99.9": false, "2.24": false, "": false, "latest": false,
	} {
		if got := isComposeNewEnough(version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}

// Compose qui échoue : le dossier reste (le redéploiement le reprend), la fin
// de sa sortie part avec la raison.
func TestDeployService_ComposeFailureKeepsTheFolderAndTheOutput(t *testing.T) {
	b := newDockerBench(t)
	b.compose.lines = []agentwire.OutputLine{{Stream: "stderr", Line: "pull access denied for nextcloud"}}
	b.compose.upErr = errors.New("exit status 1")
	output, err := b.tools.deployAndJudge(context.Background(), b.job(false))
	if deployReasonOf(t, err) != agentwire.ReasonComposeFailed {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(lineTexts(output), "pull access denied") {
		t.Errorf("the output of compose is lost:\n%s", lineTexts(output))
	}
	if _, statErr := os.Lstat(b.path("nextcloud", "compose.yml")); statErr != nil {
		t.Errorf("the folder must stay after a compose failure: %v", statErr)
	}
	result := dockerResultOf("r", output, deployTrail{}, err)
	if result.State != agentwire.ActionFailed || result.Reason != agentwire.ReasonComposeFailed || len(result.Output) != len(output) {
		t.Errorf("result %+v", result)
	}
}

// Une écriture qui manque avant Compose retire le dossier qu'elle venait de
// créer : le déploiement suivant ne trouvera pas « service_dir_exists ».
func TestDeployService_AWriteFailureRemovesTheNewFolder(t *testing.T) {
	b := newDockerBench(t)
	b.tools.writeFiles = func(dir *os.Root, job dockerJob) ([]agentwire.OutputLine, error) {
		if err := dir.WriteFile("compose.yml", []byte("à moitié"), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil, failWith(agentwire.ReasonPathUnwritable, errors.New("disque en lecture seule"))
	}
	_, err := b.tools.deployAndJudge(context.Background(), b.job(false))
	if deployReasonOf(t, err) != agentwire.ReasonPathUnwritable {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Lstat(b.path("nextcloud")); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("the half-written folder stayed: %v", statErr)
	}
	if len(b.compose.upDirs) != 0 {
		t.Fatal("compose ran after a failed write")
	}
	// Un redéploiement, lui, ne retire jamais le dossier d'un déploiement.
	b2 := newDockerBench(t)
	if _, err := b2.tools.deployAndJudge(context.Background(), b2.job(false)); err != nil {
		t.Fatal(err)
	}
	b2.tools.writeFiles = func(*os.Root, dockerJob) ([]agentwire.OutputLine, error) {
		return nil, failWith(agentwire.ReasonPathUnwritable, errors.New("disque en lecture seule"))
	}
	if _, err := b2.tools.deployAndJudge(context.Background(), b2.job(true)); err == nil {
		t.Fatal("the failure was swallowed")
	}
	if _, statErr := os.Lstat(b2.path("nextcloud", "compose.yml")); statErr != nil {
		t.Fatalf("a failed redeploy removed the deployed folder: %v", statErr)
	}
}

// Aucun lien symbolique n'est suivi : ni sur le dossier du service, ni sur
// ceux de ses données.
func TestUpdateService_FollowsNoSymbolicLink(t *testing.T) {
	outside := t.TempDir()
	t.Run("le dossier du service", func(t *testing.T) {
		b := newDockerBench(t)
		if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(b.path("nextcloud")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, b.path("nextcloud")); err != nil {
			t.Fatal(err)
		}
		_, err := b.tools.deployAndJudge(context.Background(), b.job(true))
		if deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
			t.Fatalf("got %v", err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("something was written through the link: %v", entries)
		}
	})
	t.Run("un dossier de données", func(t *testing.T) {
		b := newDockerBench(t)
		if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(b.path("nextcloud", "data", "db")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, b.path("nextcloud", "data", "db")); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(b.path("nextcloud", "compose.yml"))
		changed := b.job(true)
		changed.params.Compose = "autre chose\n"
		_, err := b.tools.deployAndJudge(context.Background(), changed)
		if deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
			t.Fatalf("got %v", err)
		}
		if after, _ := os.ReadFile(b.path("nextcloud", "compose.yml")); string(after) != string(before) {
			t.Fatal("a refused redeployment wrote the compose file")
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("something was written through the link: %v", entries)
		}
	})
}

func TestReadDockerOrder_JudgesWhatTheOrderCarries(t *testing.T) {
	good := agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}}
	encode := func(params agentwire.DockerParams) json.RawMessage {
		data, _ := json.Marshal(params)
		return data
	}
	withEnv := good
	withEnv.EnvChange = &agentwire.EnvChange{Set: []string{"A"}}
	cases := []struct {
		name   string
		params json.RawMessage
		secret string
		ok     bool
	}{
		{"valide", encode(good), "", true},
		{"valide avec .env", encode(withEnv), `{"set":{"A":"1"}}`, true},
		{"illisible", json.RawMessage(`{`), "", false},
		{"projet qui remonte", encode(agentwire.DockerParams{Project: "../etc", Compose: testCompose}), "", false},
		{"projet en majuscules", encode(agentwire.DockerParams{Project: "Next", Compose: testCompose}), "", false},
		{"projet vide", encode(agentwire.DockerParams{Compose: testCompose}), "", false},
		{"dossier à deux étages", encode(agentwire.DockerParams{ServiceID: "svc_1", Project: nestedProject, Folder: nestedFolder, Compose: composeFor(nestedProject), DataDirs: []string{"app"}}), "", true},
		{"projet qui ne se déduit pas du dossier", encode(agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: nestedFolder, Compose: testCompose, DataDirs: []string{"app"}}), "", false},
		{"dossier vide", encode(withFolder(good, "")), "", false},
		{"dossier qui remonte", encode(withFolder(good, "../x")), "", false},
		{"compose vide", encode(agentwire.DockerParams{Project: "nextcloud"}), "", false},
		{"compose trop gros", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: strings.Repeat("x", agentwire.MaxComposeBytes+1)}), "", false},
		{"compose à octet nul", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: "a\x00b"}), "", false},
		{"dossier de données qui remonte", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{".."}}), "", false},
		{"dossier de données avec barre", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"a/b"}}), "", false},
		{"dossier de données en double", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"a", "a"}}), "", false},
		{"trop de dossiers de données", encode(agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: manyNames(agentwire.MaxDataDirs + 1)}), "", false},
		{"un secret que les paramètres ne disent pas", encode(good), `{"set":{"A":"1"}}`, false},
		{"changement annoncé mais secret absent", encode(withEnv), "", false},
		{"changement annoncé mais secret vide", encode(withEnv), `{"set":{}}`, false},
		{"valeur à octet nul", encode(withEnv), `{"set":{"A":"a\u0000b"}}`, false},
		{"l'ancien secret, le .env entier", encode(withEnv), `{"env":"A=1\n"}`, false},
		// Le compose est rejugé par l'agent : signé ou non, un fichier qui
		// n'est pas celui que le serveur rend est refusé.
		{"compose écrit à la main", encode(agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: "name: nextcloud\nservices:\n  app:\n    image: nextcloud:29.0.4\n", DataDirs: []string{"app"}}), "", false},
		{"compose privilégié", encode(withCompose(good, strings.Replace(testCompose, "    restart: unless-stopped\n", "    restart: unless-stopped\n    privileged: true\n", 1))), "", false},
		{"compose qui monte l'hôte", encode(withCompose(good, strings.Replace(testCompose, "./data/app:/var/www/html", "/:/host", 1))), "", false},
		{"compose d'un autre projet", encode(withCompose(good, strings.Replace(testCompose, "name: nextcloud", "name: autre", 1))), "", false},
		{"compose d'un autre service", encode(agentwire.DockerParams{ServiceID: "svc_2", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}}), "", false},
		{"dossiers de données qui ne sont pas ceux du compose", encode(agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app", "db"}}), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := agentwire.OrderBody{RunID: "run1", Kind: agentwire.KindDockerDeploy, Params: c.params}
			if c.secret != "" {
				body.Secret = json.RawMessage(c.secret)
			}
			judged, err := decodeOrder(body)
			if err != nil {
				// Ce qui ne se lit pas, le juge le refuse bad_order : l'exécuteur ne le voit pas.
				if c.ok {
					t.Fatalf("a valid order does not decode: %v", err)
				}
				return
			}
			job, refused := readDockerOrder(judged, "/srv/workspace", false)
			if c.ok != (refused == nil) {
				t.Fatalf("job %+v refused %+v", job, refused)
			}
			if refused != nil && (refused.State != agentwire.ActionFailed || refused.Reason != agentwire.ReasonBadOrder || refused.RunID != "run1") {
				t.Fatalf("refusal %+v", refused)
			}
		})
	}
}

func withFolder(params agentwire.DockerParams, folder string) agentwire.DockerParams {
	params.Folder = folder
	return params
}

// Un service déployé avant R-D1-7 garde son dossier à un étage, qui n'est
// pas forcément son projet Compose : une montée ne l'exige pas.
func TestReadDockerOrder_AnUpdateKeepsItsFolder(t *testing.T) {
	params, _ := json.Marshal(agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "ancien", Compose: testCompose, DataDirs: []string{"app"}})
	judged := judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: agentwire.KindDockerUpdate, Params: params})
	if _, refused := readDockerOrder(judged, "/srv/workspace", true); refused != nil {
		t.Fatalf("update refused: %+v", refused)
	}
	if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
		t.Fatalf("a deploy whose project is not its folder's: %+v", refused)
	}
}

func withCompose(params agentwire.DockerParams, compose string) agentwire.DockerParams {
	params.Compose = compose
	return params
}

func manyNames(count int) []string {
	names := make([]string, 0, count)
	for index := range count {
		names = append(names, fmt.Sprintf("unit%02d", index))
	}
	return names
}

// dockerFlow : le juge d'ordres, son worker, et des outils sans Docker.
type dockerFlow struct {
	*orderBench
	*dockerBench
	logs *bytes.Buffer
}

func newDockerFlow(t *testing.T, rights ...string) *dockerFlow {
	t.Helper()
	b := newOrderBenchWithRights(t, append([]string{"observe"}, rights...))
	tools := newDockerBench(t)
	b.runner.identity.RootDir = tools.root
	b.runner.docker = tools.tools
	logs := &bytes.Buffer{}
	b.runner.logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.runner.worker.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &dockerFlow{orderBench: b, dockerBench: tools, logs: logs}
}

// Le chemin d'un ordre : jugé, accepté, fait par le worker. Le .env ne se
// retrouve ni dans les résultats, ni dans le journal, ni dans l'identité.
func TestDockerDeploy_IsAcceptedThenDoneAndTheEnvStaysOnDisk(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy", "docker.update")
	const env = "MOT_DE_PASSE='une valeur de test qui ne sort pas'\n" // gitleaks:allow
	body := longOrder(1, agentwire.KindDockerDeploy, agentwire.DockerParams{
		ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}, EnvChange: &agentwire.EnvChange{Set: []string{"MOT_DE_PASSE"}},
	})
	body.Secret, _ = json.Marshal(agentwire.DockerSecret{Set: map[string]string{"MOT_DE_PASSE": "une valeur de test qui ne sort pas"}})
	f.runner.receive(f.signed(t, body))

	results := f.until(t, body.RunID)
	if len(results) != 2 || results[0].State != agentwire.ActionAccepted || results[1].State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}
	if content, err := os.ReadFile(f.path("nextcloud", ".env")); err != nil || string(content) != env {
		t.Fatalf(".env %q %v", content, err)
	}
	// Le résultat nomme la variable (la section deploy, D3 §5), jamais sa valeur.
	if names := results[1].Deploy; names == nil || !slices.Equal(names.EnvNames, []string{"MOT_DE_PASSE"}) {
		t.Fatalf("deploy section %+v", results[1].Deploy)
	}
	reported, _ := json.Marshal(results)
	if strings.Contains(string(reported), "valeur de test") || strings.Contains(f.logs.String(), "MOT_DE_PASSE") || strings.Contains(f.logs.String(), "valeur de test") {
		t.Fatalf("the .env leaked:\n%s\n%s", reported, f.logs.String())
	}
	if identity, _ := f.stateDir.ReadFile(identityFile); strings.Contains(string(identity), "MOT_DE_PASSE") {
		t.Fatal("the .env reached the identity file")
	}

	// Le même dossier existe : le second déploiement est refusé par l'agent.
	again := longOrder(2, agentwire.KindDockerDeploy, agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}})
	f.runner.receive(f.signed(t, again))
	results = f.until(t, again.RunID)
	last := results[len(results)-1]
	if last.State != agentwire.ActionRefused || last.Reason != agentwire.ReasonServiceDirExists {
		t.Fatalf("second deploy: %+v", results)
	}

	// Redéployer passe par docker.update.
	update := longOrder(3, agentwire.KindDockerUpdate, agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}})
	f.runner.receive(f.signed(t, update))
	results = f.until(t, update.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("redeploy: %+v", results)
	}
}

// Les droits sont jugés comme pour tout ordre : sans docker.update, un
// redéploiement est refusé tout de suite, rien n'est écrit.
func TestDockerOrders_NeedTheirOwnRight(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	body := longOrder(1, agentwire.KindDockerUpdate, agentwire.DockerParams{Project: "nextcloud", Folder: "nextcloud", Compose: testCompose})
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if len(results) != 1 || results[0].State != agentwire.ActionRefused || results[0].Reason != agentwire.RightMissing("docker.update") {
		t.Fatalf("results %+v", results)
	}
	if _, err := os.Lstat(f.root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused order created the root: %v", err)
	}
}

func TestDockerDeploy_ABadOrderIsNotAccepted(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	body := longOrder(1, agentwire.KindDockerDeploy, agentwire.DockerParams{Project: "../..", Compose: testCompose})
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if len(results) != 1 || results[0].State != agentwire.ActionFailed || results[0].Reason != agentwire.ReasonBadOrder {
		t.Fatalf("results %+v", results)
	}
}

// La racine est celle du fichier de l'agent : l'ordre n'en porte aucune.
func TestIdentity_RootDefaultsAndIsKept(t *testing.T) {
	if got := (Identity{}).Root(); got != brand.WorkspaceRoot {
		t.Errorf("default root %q", got)
	}
	if got := (Identity{RootDir: "/srv/apps"}).Root(); got != "/srv/apps" {
		t.Errorf("root %q", got)
	}
	stateDir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stateDir.Close()
	if err := SaveIdentity(stateDir, Identity{MachineID: "m", RootDir: "/srv/apps"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIdentity(stateDir)
	if err != nil || loaded.RootDir != "/srv/apps" {
		t.Fatalf("loaded %+v %v", loaded, err)
	}
}

// Compose cite parfois une ligne de l'.env dans son erreur : les valeurs ne
// partent pas au serveur, que l'.env vienne de l'ordre ou de la machine.
func TestDeployService_MasksTheEnvInComposeOutput(t *testing.T) {
	const secret = "une-valeur-de-test-qui-ne-sort-pas" // gitleaks:allow
	b := newDockerBench(t)
	b.compose.lines = []agentwire.OutputLine{
		{Stream: "stderr", Line: `failed to read .env: line 2: unexpected character "-" in variable name near "MOT DE PASSE=` + secret + `"`},
		{Stream: "stderr", Line: "Container nextcloud-app-1  Error 8080"},
	}
	b.compose.upErr = errors.New("exit status 1")
	job := b.job(false)
	setEnv(&job, map[string]string{"MOT_DE_PASSE": secret, "AUTRE": "entre guillemets"})
	output, err := b.tools.deployAndJudge(context.Background(), job)
	if deployReasonOf(t, err) != agentwire.ReasonComposeFailed {
		t.Fatalf("got %v", err)
	}
	text := lineTexts(output)
	if strings.Contains(text, secret) || !strings.Contains(text, "[.env]") {
		t.Fatalf("the .env reached the output:\n%s", text)
	}
	// Une valeur courte ne se masque pas : elle n'est pas un secret, et la
	// sortie resterait lisible.
	if !strings.Contains(text, "Error 8080") {
		t.Errorf("a short value was masked:\n%s", text)
	}

	// Le redéploiement sans .env masque celui que la machine garde.
	b.compose.upErr = nil
	b.compose.lines = []agentwire.OutputLine{{Stream: "stderr", Line: "warning: " + secret + " entre guillemets"}}
	output, err = b.tools.deployAndJudge(context.Background(), b.job(true))
	if err != nil {
		t.Fatal(err)
	}
	if text := lineTexts(output); strings.Contains(text, secret) || strings.Contains(text, "entre guillemets") {
		t.Fatalf("the kept .env reached the output:\n%s", text)
	}
}

func TestEnvSecrets_ReadsTheValuesOfAnEnv(t *testing.T) {
	got := envSecrets("# commentaire ignoré\nA=1\nLONGUE=une valeur longue\n  export CLE = 'quotée ici'  \nLIGNE SANS EGAL\n\n", discardLogger)
	// Les plus longues d'abord : une valeur qui en contient une autre se
	// masque en entier.
	want := []string{"une valeur longue", "LIGNE SANS EGAL", "quotée ici"}
	for _, value := range want {
		if !slices.Contains(got, value) {
			t.Fatalf("secrets %q miss %q", got, value)
		}
	}
	if len(got[0]) < len(got[len(got)-1]) {
		t.Fatalf("secrets %q: longest first", got)
	}
}

// R-D3-9 : la valeur lue comme Compose la lit, et ses formes encodées.
func TestR_D3_9(t *testing.T) {
	const secret = "valeur-secrete"
	forms := map[string]string{
		"plain":  secret,
		"url":    url.QueryEscape(secret + " é/+"),
		"base64": base64.StdEncoding.EncodeToString([]byte(secret)),
	}
	secrets := envSecrets("A="+secret+" # c\nB=\""+secret+" é/+\" # c\n", discardLogger)
	for name, form := range forms {
		got := redact.Text("journal "+form+" fin", secrets, redact.EnvMarker)
		if strings.Contains(got, form) {
			t.Errorf("%s form not masked: %q", name, got)
		}
	}
	if got := redact.Text("c", secrets, redact.EnvMarker); got != "c" {
		t.Errorf("the comment must not be masked: %q", got)
	}

	// Négatifs : sous 6 octets rien ne se masque, ni sa forme encodée ;
	// un « # » collé à la valeur ou entre guillemets en fait partie.
	if short := envSecrets("A=abc12 # c\nB=true\n", discardLogger); len(short) != 0 {
		t.Errorf("short values must not be masked: %q", short)
	}
	for env, want := range map[string]string{
		"A=ab#cdefgh # c":  "ab#cdefgh",
		`A="ab # cdef" #c`: "ab # cdef",
	} {
		if got := envSecrets(env, discardLogger); !slices.Contains(got, want) {
			t.Errorf("%q: %q missing from %q", env, want, got)
		}
	}
	if got := envSecrets("A="+secret+" # c\n", discardLogger); slices.Contains(got, secret+" # c") {
		t.Errorf("the comment is part of the secret: %q", got)
	}

	// Les deux fuites de l'ancien lecteur : un guillemet échappé, et un
	// « # » après une tabulation (Compose garde tout, commentaire compris).
	// Une valeur sur plusieurs lignes : entière et ligne par ligne. Une valeur
	// interpolée : telle que Compose la lit.
	env := "K=\"echap \\\" guillemet\" # c\n" +
		"E=tabsecret1\t# commentaire apres tab\n" +
		"H=\"multi\nligne-secrete\"\n" +
		"A=" + secret + "\nM=pre${A}post\n"
	got := envSecrets(env, discardLogger)
	for _, want := range []string{
		"echap \" guillemet", "tabsecret1\t# commentaire apres tab",
		"multi\nligne-secrete", "ligne-secrete", "prevaleur-secretepost",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("%q missing from %q", want, got)
		}
	}
	if slices.Contains(got, "tabsecret1") {
		t.Errorf("Compose keeps the tab comment, the secret is not cut: %q", got)
	}

	// Un .env que dotenv refuse ne donne jamais « rien à masquer ».
	if refused := envSecrets("A=\"jamais fermee\n", discardLogger); !slices.Contains(refused, "jamais fermee") {
		t.Errorf("a refused .env is read cautiously: %q", refused)
	}
}

// Les 15 lignes de l'essai, avec la lecture réelle de « docker compose config »
// (Compose v5.8.0) : une ligne, la valeur que Compose lit.
func TestEnvSecrets_ReadsLikeCompose(t *testing.T) {
	// Les 15 lignes sont le premier cas doré, lu aussi par le navigateur.
	env := readDotenvGoldens(t)["essai-compose"].env
	secrets := envSecrets(env, discardLogger)
	for line, want := range map[string]string{
		"A": "valeur-secrete",
		"B": "valeur-secrete é/+",
		"C": "ab#cdefgh",
		"D": "ab # cdef",
		"E": "tabsecret1\t# commentaire apres tab",
		"F": "simple # entre quotes",
		"G": "espaces-autour",
		"H": "multi\nligne-secrete",
		"I": "valeur#collee",
		"J": "quote\"dedans\"valeur",
		"K": "echap \" guillemet",
		"L": "dollar $PAS_INTERPOLE",
		"M": "prevaleur-secretepost",
		"N": "valeur-exportee",
		"O": "valeur-sans-commentaire",
	} {
		if !slices.Contains(secrets, want) {
			t.Errorf("%s: %q missing from %q", line, want, secrets)
		}
		if got := redact.Text("sortie "+want+" fin", secrets, redact.EnvMarker); strings.Contains(got, want) {
			t.Errorf("%s: value not masked: %q", line, got)
		}
	}
	// Une valeur sur plusieurs lignes se masque aussi ligne par ligne.
	if !slices.Contains(secrets, "ligne-secrete") {
		t.Errorf("each line of a multi-line value is a secret: %q", secrets)
	}
}

// Un .env que dotenv refuse ne donne jamais « rien à masquer » : lecture
// prudente de ce qui suit le premier « = », et un WARN sans aucune valeur.
func TestEnvSecrets_RefusedEnvIsReadCautiously(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	env := "BON=bonne-valeur\nMAL=\"jamais fermee # secret-apres\nCASSE ligne\n"
	secrets := envSecrets(env, logger)
	for _, want := range []string{"bonne-valeur", "\"jamais fermee # secret-apres", "jamais fermee # secret-apres", "CASSE ligne"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("%q missing from %q", want, secrets)
		}
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("the refused .env must be noted at WARN: %q", logs.String())
	}
	for _, leaked := range []string{"bonne-valeur", "jamais", "secret-apres"} {
		if strings.Contains(logs.String(), leaked) {
			t.Errorf("the log carries a value %q: %q", leaked, logs.String())
		}
	}
}

// Compose cite la ligne refusée avec %q (compose-go, dotenv/parser.go) : un
// secret avec « \ » ou « " » sur une ligne sans « = » sort sous sa forme
// citée. Elle se masque comme la valeur brute.
func TestEnvSecrets_MasksTheQuotedFormComposeWrites(t *testing.T) {
	const secondHalf = `mZ9\vT4"wR8nLq`
	env := "DB_HOST=db\nDB_PASSWORD=Kx7pQ2aa\n" + secondHalf + "\n"
	noEnvironment := func(string) (string, bool) { return "", false }
	_, err := dotenv.UnmarshalBytesWithLookup([]byte(env), noEnvironment)
	if err == nil {
		t.Fatal("dotenv doit refuser ce fichier, sinon le test ne prouve rien")
	}
	composeLine := "failed to read /srv/app/.env: " + err.Error()
	got := redact.Text(composeLine, envSecrets(env, discardLogger), redact.EnvMarker)
	for _, fragment := range []string{"mZ9", "vT4", "wR8nLq"} {
		if strings.Contains(got, fragment) {
			t.Errorf("le fragment %q de la ligne secrète sort en clair : %s", fragment, got)
		}
	}
}

// dotenv journalise par logrus : une variable non définie, un .env refusé ou
// une lecture normale n'écrivent rien sur la sortie de l'agent.
func TestEnvSecrets_WritesNothingOnStderr(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// logrus garde le descripteur 2 : on le détourne vers le tube.
	saved, err := syscall.Dup(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Dup3(int(writer.Fd()), 2, 0); err != nil {
		t.Fatal(err)
	}
	envSecrets("A=${ABSENTE}-valeur-secrete\nB=\"x\n", discardLogger)
	envSecrets("C=${ABSENTE}-valeur-secrete\n", discardLogger)
	if err := syscall.Dup3(saved, 2, 0); err != nil {
		t.Fatal(err)
	}
	_ = syscall.Close(saved)
	_ = writer.Close()
	written, _ := io.ReadAll(reader)
	if len(written) != 0 {
		t.Errorf("stderr: %q", written)
	}
}

// R-SEC-6 : le masque a une seule définition, et la sortie d'un service libre
// n'emporte aucun secret de son .env.
func TestR_SEC_6(t *testing.T) {
	defs := 0
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		content, readErr := os.ReadFile(path)
		defs += strings.Count(string(content), "\nfunc envSecrets(")
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if defs != 1 {
		t.Fatalf("func envSecrets defined %d times, want 1", defs)
	}

	secrets := envSecrets("MDP=s3cret-long # prod\n", discardLogger)
	lines := []agentwire.OutputLine{{Line: "pull s3cret-long failed"}, {Line: "auth " + base64.StdEncoding.EncodeToString([]byte("s3cret-long"))}}
	for _, line := range redactLines(lines, secrets, redact.EnvMarker) {
		if strings.Contains(line.Line, "s3cret-long") || strings.Contains(line.Line, "czNjcmV0LWxvbmc=") {
			t.Errorf("secret left in output: %q", line.Line)
		}
	}
}

// R-D1-14 : le dossier d'un service est en 0700, et lui seul ; les fichiers
// que l'application a posés dans data/ gardent leurs droits.
func TestR_D1_14(t *testing.T) {
	for _, update := range []bool{false, true} {
		name := "deploy"
		if update {
			name = "update"
		}
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			if err := os.MkdirAll(b.path("nextcloud", "data"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			setuid := b.path("nextcloud", "data", "tool")
			if err := os.WriteFile(setuid, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(setuid, 0o644|fs.ModeSetuid); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(b.path("nextcloud", "data"), 0o750); err != nil {
				t.Fatal(err)
			}
			if !update {
				// Un déploiement refuse un dossier existant : il part d'un neuf.
				if err := os.RemoveAll(b.path("nextcloud")); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Chmod(b.path("nextcloud"), 0o755); err != nil {
				t.Fatal(err)
			}

			if _, err := b.tools.deployAndJudge(context.Background(), b.job(update)); err != nil {
				t.Fatal(err)
			}
			if got := mode(t, b.path("nextcloud")); got != 0o700 {
				t.Errorf("service folder mode %v", got)
			}
			if update {
				if got := mode(t, b.path("nextcloud", "data")); got != 0o750 {
					t.Errorf("data folder mode %v", got)
				}
				info, err := os.Lstat(setuid)
				if err != nil || info.Mode() != 0o644|fs.ModeSetuid {
					t.Errorf("a file of data/ changed rights: %v %v", info, err)
				}
			}
		})
	}
}

// R-D1-14 au dossier du projet : créé en 0700 s'il manque, refermé en 0700
// s'il était ouvert, au déploiement comme à la montée ; lui seul, jamais son
// contenu.
func TestR_D1_14_ProjectFolder(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		b := newDockerBench(t)
		if _, err := b.tools.deployAndJudge(context.Background(), b.nestedJob(false)); err != nil {
			t.Fatal(err)
		}
		for _, folder := range []string{"jiffy", nestedFolder} {
			if got := mode(t, b.path(filepath.FromSlash(folder))); got != 0o700 {
				t.Errorf("%s mode %v", folder, got)
			}
		}
		if len(b.compose.upDirs) != 1 || b.compose.upDirs[0] != b.path("jiffy", "nextcloud-production") || b.compose.projects[0] != nestedProject {
			t.Errorf("compose up ran in %v as %v", b.compose.upDirs, b.compose.projects)
		}
	})
	for _, update := range []bool{false, true} {
		name := "closed on deploy"
		if update {
			name = "closed on update"
		}
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			if err := os.MkdirAll(b.path("jiffy", "other-production"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			setuid := b.path("jiffy", "nextcloud-production", "data", "tool")
			if update {
				if err := os.MkdirAll(filepath.Dir(setuid), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(setuid, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(setuid, 0o644|fs.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(b.path("jiffy"), 0o755); err != nil {
				t.Fatal(err)
			}

			if _, err := b.tools.deployAndJudge(context.Background(), b.nestedJob(update)); err != nil {
				t.Fatal(err)
			}
			for _, folder := range []string{"jiffy", nestedFolder} {
				if got := mode(t, b.path(filepath.FromSlash(folder))); got != 0o700 {
					t.Errorf("%s mode %v", folder, got)
				}
			}
			// Un autre service du projet n'est pas touché.
			if got := mode(t, b.path("jiffy", "other-production")); got != 0o755 {
				t.Errorf("another service folder changed rights: %v", got)
			}
			if update {
				info, err := os.Lstat(setuid)
				if err != nil || info.Mode() != 0o644|fs.ModeSetuid {
					t.Errorf("a file of data/ changed rights: %v %v", info, err)
				}
			}
		})
	}
}

// Un lien symbolique à la place du dossier du projet, même vers un dossier
// sous la racine (jiffy -> acme) : os.Root le suivrait, l'agent le refuse à
// chaque étage, et rien ne s'écrit sous acme/.
func TestServiceDir_RefusesALinkInPlaceOfTheProject(t *testing.T) {
	linked := func(t *testing.T) *dockerBench {
		b := newDockerBench(t)
		if err := os.MkdirAll(b.path("acme"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("acme", b.path("jiffy")); err != nil {
			t.Fatal(err)
		}
		return b
	}
	t.Run("deploy", func(t *testing.T) {
		b := linked(t)
		_, err := b.tools.deployAndJudge(context.Background(), b.nestedJob(false))
		if deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
			t.Fatalf("got %v", err)
		}
		if entries, _ := os.ReadDir(b.path("acme")); len(entries) != 0 {
			t.Fatalf("something was written through the link: %v", entries)
		}
	})
	t.Run("update", func(t *testing.T) {
		b := linked(t)
		if err := os.MkdirAll(b.path("acme", "nextcloud-production"), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := b.tools.deployAndJudge(context.Background(), b.nestedJob(true))
		if deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
			t.Fatalf("got %v", err)
		}
		if entries, _ := os.ReadDir(b.path("acme", "nextcloud-production")); len(entries) != 0 {
			t.Fatalf("something was written through the link: %v", entries)
		}
		if len(b.compose.upDirs) != 0 {
			t.Fatal("compose ran through the link")
		}
	})
}

// Une écriture qui manque retire le dossier du service neuf, jamais celui du
// projet, qui porte d'autres services.
func TestDeployService_AWriteFailureKeepsTheProjectFolder(t *testing.T) {
	b := newDockerBench(t)
	if err := os.MkdirAll(b.path("jiffy", "other-production"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b.tools.writeFiles = func(*os.Root, dockerJob) ([]agentwire.OutputLine, error) {
		return nil, failWith(agentwire.ReasonPathUnwritable, errors.New("disque en lecture seule"))
	}
	if _, err := b.tools.deployAndJudge(context.Background(), b.nestedJob(false)); deployReasonOf(t, err) != agentwire.ReasonPathUnwritable {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(b.path("jiffy", "nextcloud-production")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the half-written folder stayed: %v", err)
	}
	if _, err := os.Lstat(b.path("jiffy", "other-production")); err != nil {
		t.Fatalf("the project lost another service: %v", err)
	}
}

// Un service déployé avant R-D1-7 : son dossier à un étage est son projet
// Compose, et sa montée passe comme avant.
func TestUpdateService_AOneLevelFolderStillWorks(t *testing.T) {
	b := newDockerBench(t)
	if _, err := b.tools.deployAndJudge(context.Background(), b.job(false)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.tools.deployAndJudge(context.Background(), b.job(true)); err != nil {
		t.Fatal(err)
	}
	if len(b.compose.upDirs) != 2 || b.compose.upDirs[1] != b.path("nextcloud") || b.compose.projects[1] != "nextcloud" {
		t.Fatalf("compose up ran in %v as %v", b.compose.upDirs, b.compose.projects)
	}
}

// Défense en profondeur (ARB-50) : le conteneur jetable efface sans
// traverser un montage. Un système de fichiers monté dans le dossier du
// service fait échouer la purge au lieu d'être vidé.
func TestR_D1_8_PurgeEraseDoesNotCrossAMount(t *testing.T) {
	program := fakeDocker(t, "exit 0\n")
	dir := filepath.Join(t.TempDir(), "jiffy", "nextcloud-production")
	if _, err := (execCompose{path: program}).EraseAsRoot(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(filepath.Dir(program), "args"))
	if err != nil {
		t.Fatal(err)
	}
	arguments := strings.Split(strings.TrimSpace(string(content)), "\n")
	xdev, remove := slices.Index(arguments, "-xdev"), slices.Index(arguments, "-delete")
	if xdev < 0 || remove < 0 || xdev > remove {
		t.Errorf("find without -xdev before -delete: %q", arguments)
	}
	if !slices.Contains(arguments, "type=bind,source="+dir+",target="+purgeMount) {
		t.Errorf("the only mount is not the service folder: %q", arguments)
	}
}

// Les cas dorés de testdata/dotenv/ (R-SEC-8, C-13) : un .env et ce que la
// bibliothèque dotenv de Compose en lit, nom et valeur. Le navigateur
// (web/src/lib/dotenv.ts) les lit aussi : les deux lectures disent la même
// chose, ou le cas dit la ligne refusée par le navigateur (browser:
// "refused", un nom hors du motif de D1). La référence est la bibliothèque,
// jamais envSecrets ni la fiche.
const dotenvGoldenDir = "../../../testdata/dotenv"

type dotenvGoldenVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Browser : vide, le navigateur lit la ligne comme Compose ; "refused",
	// il la montre refusée dans l'aperçu.
	Browser string `json:"browser,omitempty"`
}

type dotenvGolden struct {
	Refused   bool                   `json:"refused"`
	Variables []dotenvGoldenVariable `json:"variables"`
}

type dotenvGoldenCase struct {
	env  string
	want dotenvGolden
}

// readDotenvGoldens lit chaque paire <cas>.env / <cas>.json du dossier.
func readDotenvGoldens(t *testing.T) map[string]dotenvGoldenCase {
	t.Helper()
	envFiles, err := filepath.Glob(filepath.Join(dotenvGoldenDir, "*.env"))
	if err != nil || len(envFiles) == 0 {
		t.Fatalf("no golden .env in %s: %v", dotenvGoldenDir, err)
	}
	cases := map[string]dotenvGoldenCase{}
	for _, envFile := range envFiles {
		name := strings.TrimSuffix(filepath.Base(envFile), ".env")
		env, err := os.ReadFile(envFile) // #nosec G304 -- un cas doré du dépôt.
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(strings.TrimSuffix(envFile, ".env") + ".json") // #nosec G304 -- son pendant.
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		var want dotenvGolden
		if err := decoder.Decode(&want); err != nil {
			t.Fatalf("%s.json: %v", name, err)
		}
		cases[name] = dotenvGoldenCase{env: string(env), want: want}
	}
	return cases
}

func (golden dotenvGolden) values() map[string]string {
	values := map[string]string{}
	for _, variable := range golden.Variables {
		values[variable.Name] = variable.Value
	}
	return values
}

// R-SEC-8 : la lecture de l'agent (envEntries, la seule lecture dotenv) donne, pour chaque cas, les noms et les valeurs
// du fichier doré ; un cas refusé est refusé. Le test n'écrit pas de second
// découpeur : il appelle la lecture de l'agent.
func TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases(t *testing.T) {
	for name, golden := range readDotenvGoldens(t) {
		got, err := envEntries(golden.env)
		if golden.want.Refused {
			if err == nil {
				t.Errorf("%s: Compose refuses this file, the agent read %q", name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: refused by the agent: %v", name, err)
			continue
		}
		if want := golden.want.values(); !maps.Equal(got, want) {
			t.Errorf("%s: the agent reads %q, the golden case says %q", name, got, want)
		}
	}
}

// Une ligne que le navigateur refuse est un nom que le serveur refuse : le
// motif de D1 (agentwire.IsComposeEnvKey), un seul. Le cas doré ne le recopie pas, il
// le dit ligne par ligne.
func TestR_SEC_8_TheBrowserRefusesExactlyTheNamesTheServerRefuses(t *testing.T) {
	allowed := agentwire.IsComposeEnvKey
	refusedSeen := 0
	for name, golden := range readDotenvGoldens(t) {
		for _, variable := range golden.want.Variables {
			refused := variable.Browser == "refused"
			if refused {
				refusedSeen++
			}
			if refused == allowed(variable.Name) {
				t.Errorf("%s: %q browser %q, the server allows it: %v", name, variable.Name, variable.Browser, allowed(variable.Name))
			}
		}
	}
	if refusedSeen == 0 {
		t.Fatal("no name refused by the browser: the test proves nothing")
	}
}

// Les cas dorés se tiennent : chaque .env a son .json et l'inverse, un nom
// n'y paraît qu'une fois, un cas refusé n'a aucune variable, browser ne
// prend que "refused". Les 15 lignes de TestEnvSecrets_ReadsLikeCompose sont
// le premier cas (le ticket les y range).
func TestDotenvGoldens_EveryCaseHoldsItsShape(t *testing.T) {
	cases := readDotenvGoldens(t)
	jsonFiles, err := filepath.Glob(filepath.Join(dotenvGoldenDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, jsonFile := range jsonFiles {
		if _, paired := cases[strings.TrimSuffix(filepath.Base(jsonFile), ".json")]; !paired {
			t.Errorf("%s has no .env", jsonFile)
		}
	}
	refusedCases, browserRefused := 0, 0
	for name, golden := range cases {
		if golden.want.Refused {
			refusedCases++
			if len(golden.want.Variables) != 0 {
				t.Errorf("%s: a refused file gives no variable", name)
			}
		}
		seen := map[string]bool{}
		for _, variable := range golden.want.Variables {
			if seen[variable.Name] {
				t.Errorf("%s: %q twice", name, variable.Name)
			}
			seen[variable.Name] = true
			switch variable.Browser {
			case "":
			case "refused":
				browserRefused++
			default:
				t.Errorf("%s: %q browser %q", name, variable.Name, variable.Browser)
			}
		}
	}
	if refusedCases == 0 || browserRefused == 0 {
		t.Fatalf("%d refused files, %d names refused by the browser: both are needed", refusedCases, browserRefused)
	}
	essai, found := cases["essai-compose"]
	if !found {
		t.Fatal("essai-compose: the 15 lines of the Compose trial are the first case")
	}
	names := slices.Sorted(maps.Keys(essai.want.values()))
	if want := strings.Split("A B C D E F G H I J K L M N O", " "); !slices.Equal(names, want) {
		t.Fatalf("essai-compose names %q, want %q", names, want)
	}
}

// Ce qui tourne déjà : chaque valeur dorée d'au moins redact.MinSecretBytes est
// une valeur qu'envSecrets masque. C'est la
// preuve que les cas ont été écrits d'après la bibliothèque et non à la main.
func TestDotenvGoldens_EnvSecretsMasksEveryGoldenValue(t *testing.T) {
	for name, golden := range readDotenvGoldens(t) {
		if golden.want.Refused {
			continue
		}
		secrets := envSecrets(golden.env, discardLogger)
		for _, variable := range golden.want.Variables {
			if len(variable.Value) >= redact.MinSecretBytes && !slices.Contains(secrets, variable.Value) {
				t.Errorf("%s: %s=%q is not what envSecrets reads (%q)", name, variable.Name, variable.Value, secrets)
			}
		}
	}
	// Négatif : Compose garde le commentaire après une tabulation ; le cas
	// doré ne le coupe pas.
	essai := readDotenvGoldens(t)["essai-compose"].want.values()
	if essai["E"] != "tabsecret1\t# commentaire apres tab" {
		t.Fatalf("E = %q: the tab comment belongs to the value", essai["E"])
	}
}
