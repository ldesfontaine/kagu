package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les critères 13 et 14 d'E3 sur un vrai MinIO, avec le vrai restic et `mc`
// (le client de MinIO) pour poser utilisateurs, politiques, versions et
// rétention. Le test saute sans les trois binaires (KAGU_TEST_MINIO,
// KAGU_TEST_RESTIC, KAGU_TEST_MC, ou le PATH) ; `make test-tools` les pose, et
// `make test` les passe ; en CI, leur absence fait échouer.

const (
	pathA = "kagu/machine-a-0a1b2c3d"
	pathB = "kagu/machine-b-1a2b3c4d"
)

type minioAdmin struct {
	minioFixture
	mc     string
	config string
}

// mc joue une commande du client avec l'alias administrateur ou celui d'un
// compte ; rend sa sortie et son erreur.
func (m minioAdmin) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, m.mc, append([]string{"--config-dir", m.config, "--no-color", "--quiet"}, args...)...)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + m.config}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	return output.String(), err
}

func (m minioAdmin) must(t *testing.T, args ...string) string {
	t.Helper()
	output, err := m.run(args...)
	if err != nil {
		t.Fatalf("mc %s : %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

func newMinioAdmin(t *testing.T) minioAdmin {
	t.Helper()
	admin := minioAdmin{mc: lookTool(t, "KAGU_TEST_MC", "mc"), config: t.TempDir()}
	admin.minioFixture = startMinIO(t)
	// /minio/health/ready répond avant que MinIO accepte des identifiants
	// (« Server not initialized yet ») : l'alias se pose dès qu'il les accepte.
	waittest.Until(t, "minio to accept the admin alias", func() bool {
		_, err := admin.run("alias", "set", "admin", admin.Endpoint, admin.User, admin.Password)
		return err == nil
	})
	return admin
}

// account crée un compte du seau sous une politique, et l'alias qui l'emploie.
func (m minioAdmin) account(t *testing.T, name, secret, policy string) {
	t.Helper()
	file := filepath.Join(m.config, name+"-policy.json")
	if err := os.WriteFile(file, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	m.must(t, "admin", "user", "add", "admin", name, secret)
	m.must(t, "admin", "policy", "create", "admin", name, file)
	m.must(t, "admin", "policy", "attach", "admin", name, "--user", name)
	m.must(t, "alias", "set", name, m.Endpoint, name, secret)
}

// scopedPolicy : une politique par PRÉFIXE (R-E3-14) : lire, écrire, effacer
// un objet sous le préfixe, relire une version ; lister (objets et versions)
// sous le préfixe seulement. `deleteVersion` donne en plus
// s3:DeleteObjectVersion : le cas d'un compte qui peut lever ses versions ;
// sans lui, ce droit est refusé explicitement.
func scopedPolicy(bucket, prefix string, deleteVersion bool) string {
	actions := []string{"s3:GetObject", "s3:GetObjectVersion", "s3:PutObject", "s3:DeleteObject"}
	if deleteVersion {
		actions = append(actions, "s3:DeleteObjectVersion")
	}
	policy := map[string]any{"Version": "2012-10-17", "Statement": []any{
		map[string]any{"Effect": "Allow", "Action": []string{"s3:GetBucketLocation"}, "Resource": []string{"arn:aws:s3:::" + bucket}},
		map[string]any{
			"Effect": "Allow", "Action": []string{"s3:ListBucket", "s3:ListBucketVersions"}, "Resource": []string{"arn:aws:s3:::" + bucket},
			"Condition": map[string]any{"StringLike": map[string]any{"s3:prefix": []string{prefix, prefix + "/*"}}},
		},
		map[string]any{"Effect": "Allow", "Action": actions, "Resource": []string{"arn:aws:s3:::" + bucket + "/" + prefix + "/*"}},
	}}
	if !deleteVersion {
		// MinIO laisse s3:DeleteObject effacer une version : sans ce refus
		// explicite, le compte lèverait ses versions.
		policy["Statement"] = append(policy["Statement"].([]any), map[string]any{
			"Effect": "Deny", "Action": []string{"s3:DeleteObjectVersion"}, "Resource": []string{"arn:aws:s3:::" + bucket + "/*"},
		})
	}
	encoded, err := json.Marshal(policy)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// agentOn : un agent source (banc, vrai restic) provisionné sur ce seau, au
// chemin et avec les identifiants donnés.
func (m minioAdmin) agentOn(t *testing.T, resticBinary, path, access, secret, password string) *resticBench {
	t.Helper()
	b := newResticBench(t, "restic.produce")
	b.runner.restic.source.runner = execResticRunner{}
	b.runner.checks.findRestic = func() (string, error) { return resticBinary, nil }
	params := externalParams()
	params.Endpoint, params.Bucket, params.Region, params.RepoPath = m.Endpoint, m.Bucket, m.Region, path
	expectResult(t, b.play(t, externalOrder{
		kind: agentwire.KindResticExternalProvision, params: params,
		secret: agentwire.ResticExternalProvisionSecret{AccessKey: access, SecretKey: secret, RepoPassword: password},
	}), agentwire.ActionSucceeded, "")
	return b
}

const (
	passwordA = "password-of-machine-a-0t0907-aaaaaaaaaaaa" // gitleaks:allow -- faux secret de test
	passwordB = "password-of-machine-b-0t0907-bbbbbbbbbbbb" // gitleaks:allow -- faux secret de test
	keyA      = "machine-a"
	keyB      = "machine-b"
	secretA   = "secret-of-machine-a-0t0907" // gitleaks:allow -- faux secret de test
	secretB   = "secret-of-machine-b-0t0907" // gitleaks:allow -- faux secret de test
)

// resticAs joue une commande restic du test (l'oracle) avec les identifiants
// d'un compte ; rend sa sortie et son erreur.
func resticAs(t *testing.T, resticBinary string, fixture minioFixture, path, access, secret, password string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, resticBinary, append([]string{"-r", "s3:" + fixture.Endpoint + "/" + fixture.Bucket + "/" + path, "--no-cache"}, args...)...)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "AWS_ACCESS_KEY_ID=" + access, "AWS_SECRET_ACCESS_KEY=" + secret, "RESTIC_PASSWORD=" + password}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	return output.String(), err
}

// Critère 13 (R-E3-14, R-SAUV-9), première moitié : deux machines A et B sur
// MinIO, une politique PAR PRÉFIXE. Avec les identifiants de A : lister le
// dépôt de B (`restic snapshots`) échoue, effacer un objet de B échoue ; et
// l'essai du voisin de l'agent de A dit « refused ». Le jugement serveur
// (`scoped = 1`) est celui de TestR_E3_14_ScopedOnlyWhenEveryNeighbourListingIsRefused.
func TestR_E3_14_OnMinIO_APolicyPerPrefixRefusesTheNeighbourAndTheTestSaysScoped(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	admin := newMinioAdmin(t)
	admin.must(t, "mb", "admin/"+admin.Bucket)
	admin.account(t, keyA, secretA, scopedPolicy(admin.Bucket, pathA, false))
	admin.account(t, keyB, secretB, scopedPolicy(admin.Bucket, pathB, false))
	agentA := admin.agentOn(t, resticBinary, pathA, keyA, secretA, passwordA)
	admin.agentOn(t, resticBinary, pathB, keyB, secretB, passwordB)

	// L'oracle de la fiche : avec les identifiants de A, le dépôt de B est fermé.
	if output, err := resticAs(t, resticBinary, admin.minioFixture, pathB, keyA, secretA, passwordB, "snapshots"); err == nil {
		t.Errorf("`restic -r <dépôt de B> snapshots` réussit avec les identifiants de A :\n%s", output)
	}
	if output, err := admin.run("rm", keyA+"/"+admin.Bucket+"/"+pathB+"/config"); err == nil {
		t.Errorf("effacer un objet de B réussit avec les identifiants de A :\n%s", output)
	}
	// Et l'objet de B est toujours là.
	if output := admin.must(t, "ls", "admin/"+admin.Bucket+"/"+pathB+"/"); !strings.Contains(output, "config") {
		t.Errorf("le dépôt de B a perdu sa config :\n%s", output)
	}

	result := expectResult(t, agentA.play(t, neighbourOrder(pathB)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != "refused" {
		t.Errorf("l'essai du voisin dit %q, il faut refused (scoped)", got)
	}
}

// Critère 13, seconde moitié : UN identifiant pour tout le seau. L'agent de A
// liste le préfixe de B : « listed » → `single_machine = 1` (jugement serveur),
// et une seconde source est refusée (TestR_SAUV_9_…).
func TestR_E3_14_OnMinIO_OneKeyForTheWholeBucketIsListedAsSingleMachine(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	admin := newMinioAdmin(t)
	admin.must(t, "mb", "admin/"+admin.Bucket)
	admin.account(t, "everyone", "secret-of-everyone-0t0907", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::`+admin.Bucket+`","arn:aws:s3:::`+admin.Bucket+`/*"]}]}`)
	agentA := admin.agentOn(t, resticBinary, pathA, "everyone", "secret-of-everyone-0t0907", passwordA)
	admin.agentOn(t, resticBinary, pathB, "everyone", "secret-of-everyone-0t0907", passwordB)

	result := expectResult(t, agentA.play(t, neighbourOrder(pathB)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != "listed" {
		t.Errorf("l'essai du voisin dit %q, il faut listed (single_machine)", got)
	}
}

func versionedBucket(m minioAdmin, t *testing.T) {
	t.Helper()
	m.must(t, "mb", "admin/"+m.Bucket)
	m.must(t, "version", "enable", "admin/"+m.Bucket)
}

// lockedBucket : un seau à versions et à rétention de 30 jours en mode
// conformité (Object Lock), ce que la fiche appelle verrouillé.
func (m minioAdmin) lockedBucket(t *testing.T) {
	t.Helper()
	m.must(t, "mb", "--with-lock", "admin/"+m.Bucket)
	m.must(t, "retention", "set", "--default", "compliance", "30d", "admin/"+m.Bucket)
}

// Critère 14 (R-E3-15) : « Tester » efface le témoin, une version demeure, la
// source la relit puis tente de l'effacer ; seul un refus 403 fait
// version_protected (`locked = 1`, ARB-67). Les autres seaux disent ce qui
// manque.
//
// ÉCART (rapport de T09-07, à Lucas) : quand le compte A le droit d'effacer
// une version et que seul Object Lock en conformité l'arrête, MinIO refuse
// par un 400 InvalidRequest (« Object is WORM protected »), pas par un 403.
// ARB-67 ne retient que le 403 et n'entre pas le corps dans le verdict : ce
// seau-là est lu inconclusive (`locked = 0`, bande orange), jamais un faux
// « verrouillé ». Réglé comme la fiche le demande (compte sans ce droit), le
// même seau répond 403 : version_protected.
func TestR_E3_15_OnMinIO_TheWitnessSaysLockedOnlyOnARefusal(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	for name, tested := range map[string]struct {
		prepare       func(minioAdmin, *testing.T)
		deleteVersion bool
		outcome       string
	}{
		"versions, compte sans droit d'effacer une version":                        {versionedBucket, false, "version_protected"},
		"versions et rétention":                                                    {func(m minioAdmin, t *testing.T) { m.lockedBucket(t) }, false, "version_protected"},
		"rétention seule, compte qui peut effacer une version (WORM rendu en 400)": {func(m minioAdmin, t *testing.T) { m.lockedBucket(t) }, true, "inconclusive"},
		"sans versions": {func(m minioAdmin, t *testing.T) { m.must(t, "mb", "admin/"+m.Bucket) }, false, "versions_off"},
		"versions sans rétention, compte qui efface les versions": {versionedBucket, true, "version_deletable"},
	} {
		t.Run(name, func(t *testing.T) {
			admin := newMinioAdmin(t)
			tested.prepare(admin, t)
			admin.account(t, keyA, secretA, scopedPolicy(admin.Bucket, pathA, tested.deleteVersion))
			agentA := admin.agentOn(t, resticBinary, pathA, keyA, secretA, passwordA)
			result := finalOf(t, agentA.play(t, witnessOrder()))
			if got := witnessOutcomeOf(t, result); got != tested.outcome {
				t.Errorf("issue %q, il faut %q (résultat %+v)", got, tested.outcome, result)
			}
		})
	}
}

// Critère 14, fin (ARB-67 : un instantané ordinaire ; celui de sûreté est à
// T09-10) : sur une destination verrouillée, un instantané purgé par la
// rétention de la source (forget --prune) se restaure depuis sa version
// (R-E3-15, R-E3-6). Cinq sauvegardes, rétention demandée à 1 (le plancher de
// l'agent en garde 3 : deux sont purgés) ; l'administrateur lève les
// marqueurs d'effacement ; `restic snapshots` revoit les cinq et le plus
// ancien se restaure avec son contenu d'origine.
func TestR_SAUV_8_OnMinIO_APurgedSnapshotIsRestoredFromItsVersion(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	admin := newMinioAdmin(t)
	admin.lockedBucket(t)
	admin.account(t, keyA, secretA, scopedPolicy(admin.Bucket, pathA, false))
	agentA := admin.agentOn(t, resticBinary, pathA, keyA, secretA, passwordA)
	dir := agentA.service(t, "ghost")
	for i := range 5 {
		if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("version "+string(rune('0'+i))), 0o600); err != nil {
			t.Fatal(err)
		}
		expectResult(t, agentA.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionSucceeded, "")
	}
	before := snapshotsOf(t, resticBinary, admin, keyA, secretA)
	if len(before) != 5 {
		t.Fatalf("%d instantané(s) avant la purge, il en faut 5", len(before))
	}
	oldest := before[0].ID

	agentA.play(t, externalRetainOrder(t, 1, 0))
	if after := snapshotsOf(t, resticBinary, admin, keyA, secretA); len(after) >= 5 || len(after) < 3 {
		t.Fatalf("%d instantané(s) après la rétention : elle devait en purger au moins un, sans passer sous trois", len(after))
	}

	// L'administrateur (et seul lui : la source ne le peut pas) lève les
	// marqueurs d'effacement du dépôt : les versions précédentes reviennent.
	listing := admin.must(t, "ls", "--versions", "--recursive", "--json", "admin/"+admin.Bucket+"/"+pathA)
	scanner := bufio.NewScanner(strings.NewReader(listing))
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var entry struct {
			Key            string `json:"key"`
			VersionID      string `json:"versionId"`
			IsDeleteMarker bool   `json:"isDeleteMarker"`
		}
		// Les verrous effacés de restic restent effacés : relevé, celui de
		// prune fermerait le dépôt.
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || !entry.IsDeleteMarker || strings.HasPrefix(entry.Key, "locks/") {
			continue
		}
		admin.must(t, "rm", "--version-id", entry.VersionID, "admin/"+admin.Bucket+"/"+pathA+"/"+entry.Key)
	}
	restored := snapshotsOf(t, resticBinary, admin, keyA, secretA)
	if len(restored) != 5 {
		t.Fatalf("%d instantané(s) après avoir levé les marqueurs, il en faut 5", len(restored))
	}
	target := t.TempDir()
	if output, err := resticAs(t, resticBinary, admin.minioFixture, pathA, keyA, secretA, passwordA, "restore", oldest, "--target", target); err != nil {
		t.Fatalf("le plus ancien instantané ne se restaure pas : %v\n%s", err, output)
	}
	found := false
	_ = filepath.WalkDir(target, func(path string, entry os.DirEntry, _ error) error {
		if entry != nil && entry.Name() == "note.txt" {
			content, _ := os.ReadFile(path) // #nosec G304 -- dossier du test.
			found = string(content) == "version 0"
		}
		return nil
	})
	if !found {
		t.Error("le plus ancien instantané restauré n'a pas son contenu d'origine (« version 0 »)")
	}
}

func snapshotsOf(t *testing.T, resticBinary string, admin minioAdmin, access, secret string) []snapshotListed {
	t.Helper()
	output, err := resticAs(t, resticBinary, admin.minioFixture, pathA, access, secret, passwordA, "snapshots", "--json")
	if err != nil {
		t.Fatalf("restic snapshots : %v\n%s", err, output)
	}
	var snapshots []snapshotListed
	if err := json.Unmarshal([]byte(output), &snapshots); err != nil {
		t.Fatalf("sortie de restic snapshots : %v", err)
	}
	return snapshots
}
