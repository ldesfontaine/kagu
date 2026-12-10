package agent

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le critère 1 d'E3 sur MinIO, avec le vrai restic, pour la partie « un
// service » (la base est celle de T09-09). Les deux binaires viennent de
// `make test-tools` (bin/, versions et sommes épinglées), que `make test` pose
// et exporte (KAGU_TEST_MINIO, KAGU_TEST_RESTIC), ou du PATH. Sans eux, le test
// saute en local ; avec CI dans l'environnement, il échoue : le critère 1 ne se
// tient pas par un test qui saute.

const (
	minioUser     = "kagu-minio-admin"
	minioPassword = "kagu-minio-password-0906" // gitleaks:allow -- faux secret de test, serveur local jetable
)

// minioFixture est un MinIO jetable sur la boucle locale ; le seau est créé
// par restic init (le dépôt S3 de restic crée le seau absent).
type minioFixture struct {
	Endpoint string // http://127.0.0.1:<port>
	Bucket   string
	Region   string
	User     string
	Password string
}

// lookTool rend le binaire d'un outil, par la variable d'environnement puis
// par le PATH. Absent : le test saute, sauf en CI où il échoue.
func lookTool(t *testing.T, variable, name string) string {
	t.Helper()
	if path := os.Getenv(variable); path != "" {
		return path
	}
	path, err := exec.LookPath(name)
	if err != nil {
		testkit.SkipOutsideCI(t,
			fmt.Sprintf("%s absent (%s, PATH) : la CI doit poser les outils de test (make test-tools) avant les tests", name, variable),
			fmt.Sprintf("%s absent du PATH (ou %s) : make test-tools le pose, le critère 1 d'E3 ne se joue qu'avec lui", name, variable))
	}
	return path
}

func startMinIO(t *testing.T) minioFixture {
	t.Helper()
	binary := lookTool(t, "KAGU_TEST_MINIO", "minio")
	t.Setenv(brand.TestPlainS3Env, "1")
	port, console := freeLoopbackPort(t), freeLoopbackPort(t)
	command := exec.CommandContext(t.Context(), binary, "server", t.TempDir(),
		"--address", "127.0.0.1:"+strconv.Itoa(port), "--console-address", "127.0.0.1:"+strconv.Itoa(console), "--quiet")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "MINIO_ROOT_USER=" + minioUser, "MINIO_ROOT_PASSWORD=" + minioPassword}
	if err := command.Start(); err != nil {
		t.Fatalf("minio : %v", err)
	}
	// Tuer le processus lancé ici, par son PID : jamais pkill.
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	fixture := minioFixture{Endpoint: "http://127.0.0.1:" + strconv.Itoa(port), Bucket: "kagu-test", Region: "us-east-1", User: minioUser, Password: minioPassword}
	waittest.Until(t, "minio to answer ready", func() bool {
		response, err := http.Get(fixture.Endpoint + "/minio/health/ready") // #nosec G107 -- boucle locale du test.
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	})
	return fixture
}

// minioProvisionOrder : restic.external.provision vers ce MinIO, dépôt
// « kagu/vps-0a1b2c3d », mot de passe `password` dans le secret.
func minioProvisionOrder(s3 minioFixture, password string) externalOrder {
	params := externalParams()
	params.Endpoint, params.Bucket, params.Region = s3.Endpoint, s3.Bucket, s3.Region
	return externalOrder{
		kind: agentwire.KindResticExternalProvision, params: params,
		secret: agentwire.ResticExternalProvisionSecret{AccessKey: s3.User, SecretKey: s3.Password, RepoPassword: password},
	}
}

const minioRepoPath = "kagu/vps-0a1b2c3d"

type snapshotListed struct {
	ID    string   `json:"id"`
	Paths []string `json:"paths"`
}

// listSnapshots joue `restic snapshots --json` avec le mot de passe donné :
// l'oracle du critère 1. Les identifiants vont à restic par l'environnement.
func listSnapshots(t *testing.T, resticBinary string, s3 minioFixture, password string) []snapshotListed {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, resticBinary, "-r", "s3:"+s3.Endpoint+"/"+s3.Bucket+"/"+minioRepoPath, "snapshots", "--json", "--no-cache")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "AWS_ACCESS_KEY_ID=" + s3.User, "AWS_SECRET_ACCESS_KEY=" + s3.Password, "RESTIC_PASSWORD=" + password}
	output, err := command.Output()
	if err != nil {
		t.Fatalf("restic snapshots avec le mot de passe dérivé : %v", err)
	}
	var snapshots []snapshotListed
	if err := json.Unmarshal(output, &snapshots); err != nil {
		t.Fatalf("sortie de restic snapshots : %v", err)
	}
	return snapshots
}

// Critère 1 d'E3 (partie service), R-E3-2, R-E3-6, R-E3-19 sur MinIO, avec
// le vrai restic : la mise à disposition crée le dépôt (init) et le relit ;
// la sauvegarde du service y met un instantané que `restic snapshots` montre
// avec le mot de passe dérivé ; la rétention à la source ne descend jamais
// sous trois instantanés ; la vérification de la source réussit.
func TestR_E3_2_OnMinIO_ProvisionBackupRetainAndVerifyWithTheRealRestic(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	s3 := startMinIO(t)

	recovery := []byte("0123456789abcdef0123456789abcdef") // 256 bits fixes : le test refait la dérivation
	derived, err := hkdf.Key(sha256.New, recovery, nil, "kagu/restic/vps", 32)
	if err != nil {
		t.Fatal(err)
	}
	password := base64.RawURLEncoding.EncodeToString(derived)

	b := newResticBench(t, "restic.produce")
	b.runner.restic.source.runner = execResticRunner{}
	b.runner.checks.findRestic = func() (string, error) { return resticBinary, nil }
	dir := b.service(t, "ghost")
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("une note à sauvegarder"), 0o600); err != nil {
		t.Fatal(err)
	}

	expectResult(t, b.play(t, minioProvisionOrder(s3, password)), agentwire.ActionSucceeded, "")
	for i := range 4 {
		if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("version "+strconv.Itoa(i)), 0o600); err != nil {
			t.Fatal(err)
		}
		expectResult(t, b.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionSucceeded, "")
	}
	snapshots := listSnapshots(t, resticBinary, s3, password)
	if len(snapshots) != 4 {
		t.Fatalf("%d instantané(s) dans le dépôt, il en faut 4", len(snapshots))
	}
	if !strings.Contains(strings.Join(snapshots[0].Paths, " "), "ghost") {
		t.Errorf("l'instantané ne porte pas le dossier du service : %v", snapshots[0].Paths)
	}

	// Un mot de passe faux ne lit rien : le dépôt est bien chiffré par celui
	// qui vient de la clé de secours.
	command := exec.CommandContext(t.Context(), resticBinary, "-r", "s3:"+s3.Endpoint+"/"+s3.Bucket+"/"+minioRepoPath, "snapshots", "--no-cache")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "AWS_ACCESS_KEY_ID=" + s3.User, "AWS_SECRET_ACCESS_KEY=" + s3.Password, "RESTIC_PASSWORD=wrong-" + password}
	if command.Run() == nil {
		t.Error("un mot de passe faux ouvre le dépôt")
	}

	// Q-T09-06-2 : le serveur demande de ne garder qu'un instantané ; l'agent
	// en garde trois (borné) ou refuse, mais ne purge jamais sous trois.
	b.play(t, externalRetainOrder(t, 1, 0))
	if remaining := len(listSnapshots(t, resticBinary, s3, password)); remaining < 3 {
		t.Errorf("%d instantané(s) après la rétention, le plancher de l'agent est 3", remaining)
	}

	expectResult(t, b.play(t, externalVerifyOrder(t)), agentwire.ActionSucceeded, "")
}

// R-E3-9 et R-E3-20 sur MinIO, avec le vrai restic : l'identifiant de partie
// que la sauvegarde rapporte suffit à restaurer ; l'essai contrôle puis
// efface sans toucher au service ; la restauration en place remplace le
// dossier par celui de l'instantané choisi (jamais « le dernier »), sans rien
// laisser ; un identifiant qui n'existe pas échoue et laisse le dossier. Le faux
// restic des autres bancs ne dit pas ce que restic stats, --include et le
// dossier hérité font vraiment : ce test le dit.
func TestR_E3_9_OnMinIO_TrialAndInPlaceWithTheRealRestic(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	s3 := startMinIO(t)
	area, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := newResticBench(t, "restic.produce", "restic.restore", "files.write="+area)
	b.runner.identity.RootDir = area
	b.root = area
	b.runner.restic.source.runner = execResticRunner{}
	b.runner.checks.findRestic = func() (string, error) { return resticBinary, nil }
	dir := b.service(t, "ghost")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("note.txt", "avant")
	write(".env", "A=1\n")

	expectResult(t, b.play(t, minioProvisionOrder(s3, "un-mot-de-passe-de-depot-0123456789")), agentwire.ActionSucceeded, "")
	saved := expectResult(t, b.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionSucceeded, "")
	if saved.Restic == nil || len(saved.Restic.Parts) != 1 || saved.Restic.Parts[0].SnapshotID == "" {
		t.Fatalf("the backup does not report the snapshot of its part: %+v", saved.Restic)
	}
	folderSnapshot := saved.Restic.Parts[0].SnapshotID

	// Le service a bougé depuis la sauvegarde.
	write("note.txt", "après")
	write("extra.txt", "écrit depuis")
	restoreOf := func(mode string, trial bool, snapshot string) externalOrder {
		return externalOrder{kind: agentwire.KindResticRestore, params: agentwire.ResticRestoreParams{
			Target: agentwire.ExternalRepoFor(externalDestination), Mode: mode, Trial: trial, Service: "ghost",
			Parts: []agentwire.RestorePart{{Kind: agentwire.ResticPartFolder, Snapshot: snapshot}},
		}}
	}
	noLeftover := func(step string) {
		t.Helper()
		entries, err := os.ReadDir(area)
		if err != nil || len(entries) != 1 || entries[0].Name() != "ghost" {
			t.Fatalf("%s: the services root holds %v (%v)", step, entries, err)
		}
	}

	// L'essai : ce qu'il retrouve est dit, le service n'a pas bougé, rien ne reste.
	trial := expectResult(t, b.play(t, restoreOf(agentwire.RestoreModeBeside, true, folderSnapshot)), agentwire.ActionSucceeded, "")
	if !hasLine(trial.Output, "trial folder files=2 bytes=") {
		t.Fatalf("the trial does not say what it found: %+v", trial.Output)
	}
	if readText(t, filepath.Join(dir, "note.txt")) != "après" || readText(t, filepath.Join(dir, "extra.txt")) != "écrit depuis" {
		t.Fatal("the trial touched the service")
	}
	noLeftover("after the trial")

	// Un instantané qui n'existe pas : échec, le dossier reste tel quel.
	expectResult(t, b.play(t, restoreOf(agentwire.RestoreModeInPlace, false, strings.Repeat("0", 64))), agentwire.ActionFailed, agentwire.ReasonRestoreFailed)
	if readText(t, filepath.Join(dir, "note.txt")) != "après" {
		t.Fatal("a failed restore changed the folder")
	}
	noLeftover("after the failed restore")

	// En place : le dossier de l'instantané remplace celui d'aujourd'hui.
	expectResult(t, b.play(t, restoreOf(agentwire.RestoreModeInPlace, false, folderSnapshot)), agentwire.ActionSucceeded, "")
	if readText(t, filepath.Join(dir, "note.txt")) != "avant" || readText(t, filepath.Join(dir, ".env")) != "A=1\n" {
		t.Fatal("the snapshot is not in place")
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("what was written since the backup survived: %v", err)
	}
	noLeftover("after the restore in place")
}
