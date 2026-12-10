package agent

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que l'agent source fait d'une destination S3, sur le banc `resticBench`
// (faux restic joué sans être lancé). Les identifiants sont des témoins :
// aucun ne sort de l'agent, sauf dans l'environnement du processus fils de
// restic et dans des fichiers 0600.

const (
	// Faux secrets d'une destination : cherchés partout sauf là où ils ont le
	// droit d'être (l'environnement de restic, l'état 0600).
	witnessAccessKey  = "AKIAWITNESS0T0906ACCESS"              // gitleaks:allow -- faux secret de test
	witnessSecretKey  = "secret-key-witness-77d2b3f01a9c4e55"  // gitleaks:allow -- faux secret de test
	witnessRepoSecret = "repo-password-witness-a41b8c0d92e7f3" // gitleaks:allow -- faux secret de test
)

// externalOrder est un ordre prêt à jouer sur le banc.
type externalOrder struct {
	kind   agentwire.Kind
	params any
	secret any
}

// externalProvisionOrder : restic.external.provision d'une destination « dst1 »,
// les trois témoins dans le secret.
func externalProvisionOrder(t *testing.T) externalOrder {
	t.Helper()
	return externalOrder{kind: agentwire.KindResticExternalProvision, params: externalParams(), secret: externalSecret()}
}

const externalDestination = "0123456789abcdef"

func externalParams() agentwire.ResticExternalProvisionParams {
	return agentwire.ResticExternalProvisionParams{
		DestinationID: externalDestination, Kind: agentwire.ExternalKindS3, Endpoint: "https://s3.example.org",
		Bucket: "kagu-bucket", Region: "eu-west-1", RepoPath: "kagu/vps-0a1b2c3d",
	}
}

func externalSecret() agentwire.ResticExternalProvisionSecret {
	return agentwire.ResticExternalProvisionSecret{AccessKey: witnessAccessKey, SecretKey: witnessSecretKey, RepoPassword: witnessRepoSecret}
}

// externalBackupOrder : restic.backup du service `service` vers `external:dst1`.
func externalBackupOrder(t *testing.T, service string) externalOrder {
	t.Helper()
	return externalOrder{kind: agentwire.KindResticBackup, params: agentwire.ResticBackupParams{
		Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeService, Service: service,
	}}
}

// externalRetainOrder : restic.retain vers `external:dst1` avec ces comptes.
func externalRetainOrder(t *testing.T, keepLast, keepDaily int) externalOrder {
	t.Helper()
	return externalOrder{kind: agentwire.KindResticRetain, params: agentwire.ResticRetainParams{
		Repo: agentwire.ExternalRepoFor(externalDestination), KeepLast: keepLast, KeepDaily: keepDaily,
	}}
}

// externalVerifyOrder : restic.verify vers `external:dst1`.
func externalVerifyOrder(t *testing.T) externalOrder {
	t.Helper()
	return externalOrder{kind: agentwire.KindResticVerify, params: agentwire.ResticVerifyParams{Repo: agentwire.ExternalRepoFor(externalDestination)}}
}

func (b *resticBench) play(t *testing.T, order externalOrder) []agentwire.ActionResult {
	t.Helper()
	if order.secret == nil {
		return b.run(t, order.kind, order.params)
	}
	return b.runWithSecret(t, order.kind, order.params, order.secret)
}

// witnesses : ce qui ne doit sortir de l'agent par aucune porte.
func witnesses() []string {
	return []string{witnessAccessKey, witnessSecretKey, witnessRepoSecret}
}

// environmentNames : les seules variables que l'environnement d'un restic
// externe porte. Remplacé, jamais hérité (command.go) ; les deux identifiants
// sont les seuls secrets qu'une variable ait le droit de porter, parce que
// restic ne les lit nulle part ailleurs.
func isAllowedResticVariable(name string) bool {
	switch name {
	case "PATH", "LC_ALL", "RESTIC_PASSWORD_FILE", "RESTIC_REPOSITORY", "RESTIC_REPOSITORY_FILE", "RESTIC_CACHE_DIR",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "AWS_REGION":
		return true
	}
	return false
}

// R-E3-5, piège 1 : les identifiants passent à restic par l'environnement de
// son seul processus, jamais par un argument (lisible dans ps) ; le mot de
// passe du dépôt reste dans un fichier 0600 (RESTIC_PASSWORD_FILE), comme
// celui d'une cible.
func TestR_E3_5_ExternalCredentialsReachResticOnlyThroughItsEnvironment(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	b.service(t, "ghost")
	provision := externalProvisionOrder(t)
	backup := externalBackupOrder(t, "ghost")
	expectResult(t, b.play(t, provision), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, backup), agentwire.ActionSucceeded, "")

	calls := b.restic.callsMade()
	if len(calls) < 2 {
		t.Fatalf("%d appel(s) à restic : un init puis une sauvegarde au moins", len(calls))
	}
	sawCredentials := false
	for _, call := range calls {
		for _, arg := range call.args {
			for _, witness := range witnesses() {
				if strings.Contains(arg, witness) {
					t.Fatalf("un identifiant est dans un argument de restic (visible dans ps) : %q", arg)
				}
			}
		}
		for name, value := range call.env {
			if !isAllowedResticVariable(name) {
				t.Errorf("la variable %s n'est pas de l'environnement d'un restic externe", name)
			}
			if strings.Contains(value, witnessRepoSecret) {
				t.Errorf("le mot de passe du dépôt est dans la variable %s : il va dans RESTIC_PASSWORD_FILE", name)
			}
		}
		if call.env["AWS_ACCESS_KEY_ID"] == witnessAccessKey && call.env["AWS_SECRET_ACCESS_KEY"] == witnessSecretKey {
			sawCredentials = true
		}
	}
	if !sawCredentials {
		t.Error("aucun appel à restic ne reçoit AWS_ACCESS_KEY_ID et AWS_SECRET_ACCESS_KEY dans son environnement")
	}
	if first := calls[0].args; !slices.Contains(first, "init") {
		t.Errorf("la mise à disposition commence par restic init (jamais par une relecture qui réessaie un seau absent), pas par %v", first)
	}
}

// R-E3-5, critère 2 : rien ne sort de la machine ; les trois témoins sont
// absents des résultats d'ordres, du journal, de ce que restic bavard écrit
// sur sa sortie d'erreur ; dans l'état de l'agent, ils ne sont que dans des
// fichiers 0600.
func TestR_E3_5_ExternalCredentialsNeverLeakFromTheAgent(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	b.service(t, "ghost")
	b.restic.answer = func(call fakeCall, number int, stdout, stderr io.Writer) int {
		// Une erreur bavarde : restic recopie ce qu'il a reçu.
		_, _ = io.WriteString(stderr, "Fatal: unable to open repository: AWS_ACCESS_KEY_ID="+call.env["AWS_ACCESS_KEY_ID"]+" AWS_SECRET_ACCESS_KEY="+call.env["AWS_SECRET_ACCESS_KEY"]+" password "+witnessRepoSecret+"\n")
		if slices.Contains(call.args, "cat") || number%2 == 0 {
			return writeSummary(stdout)
		}
		return 1
	}
	var outputs []string
	for _, order := range []externalOrder{externalProvisionOrder(t), externalBackupOrder(t, "ghost"), externalRetainOrder(t, 3, 7), externalVerifyOrder(t)} {
		encoded, err := json.Marshal(b.play(t, order))
		if err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, string(encoded))
	}
	outputs = append(outputs, b.logs.String())
	for _, text := range outputs {
		for _, witness := range witnesses() {
			if strings.Contains(text, witness) {
				t.Errorf("%q est sorti de l'agent (résultat ou journal) : %.200s", witness, text)
			}
		}
	}
	// L'état : un témoin n'y est que dans un fichier privé.
	state := b.runner.restic.source.stateDir.Name()
	err := filepath.WalkDir(state, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		content, err := os.ReadFile(path) // #nosec G304 -- l'état du banc.
		if err != nil {
			return err
		}
		for _, witness := range witnesses() {
			if !strings.Contains(string(content), witness) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s porte un identifiant avec le mode %v, il faut 0600", path, info.Mode().Perm())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// R-E3-6, Q-T09-06-2, piège 3 : l'agent tient le plancher des trois derniers
// instantanés, quoi que demande le serveur. Un restic.retain externe qui en
// garderait moins est borné (restic reçoit --keep-last 3 au moins) ou refusé ;
// jamais exécuté tel quel. Même quand les comptes quotidiens sont grands : sept
// quotidiens peuvent ne garder qu'un instantané si les sauvegardes sont du
// même jour.
func TestR_E3_6_TheAgentNeverPurgesBelowTheThreeLastSnapshots(t *testing.T) {
	for _, tested := range []struct{ keepLast, keepDaily int }{{1, 0}, {2, 0}, {0, 7}, {1, 365}, {3, 0}} {
		b := newResticBench(t, "restic.produce")
		expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
		before := len(b.restic.callsMade())
		results := b.play(t, externalRetainOrder(t, tested.keepLast, tested.keepDaily))
		final := finalOf(t, results)
		calls := b.restic.callsMade()[before:]
		var forgets [][]string
		for _, call := range calls {
			if slices.Contains(call.args, "forget") {
				forgets = append(forgets, call.args)
			}
		}
		if final.State == agentwire.ActionRefused {
			if len(forgets) != 0 {
				t.Errorf("keep_last=%d keep_daily=%d : refusé, mais restic forget a été lancé : %v", tested.keepLast, tested.keepDaily, forgets)
			}
			continue
		}
		if len(forgets) != 1 {
			t.Fatalf("keep_last=%d keep_daily=%d : %d restic forget, il en faut un (résultats %+v)", tested.keepLast, tested.keepDaily, len(forgets), results)
		}
		args := forgets[0]
		if !slices.Contains(args, "--prune") {
			t.Errorf("keep_last=%d : la rétention à la source est forget --prune (R-E3-6) : %v", tested.keepLast, args)
		}
		if kept := keepLastOf(t, args); kept < 3 {
			t.Errorf("keep_last=%d keep_daily=%d : restic reçoit --keep-last %d, le plancher est 3 : %v", tested.keepLast, tested.keepDaily, kept, args)
		}
	}
}

func keepLastOf(t *testing.T, args []string) int {
	t.Helper()
	i := slices.Index(args, "--keep-last")
	if i < 0 || i+1 >= len(args) {
		return 0
	}
	count, err := strconv.Atoi(args[i+1])
	if err != nil {
		t.Fatalf("--keep-last %q", args[i+1])
	}
	return count
}

// Q-T09-06-2 : le plancher n'est pas un réglage du serveur : aucun fichier de
// l'état ne l'abaisse, aucun ordre non plus. (Celui de la cible, lui, se pose
// par restic.target.setup et ne s'abaisse pas : il reste à part.)
func TestR_E3_6_TheExternalFloorIsNotLoweredByAnythingTheServerSends(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	// Un fichier retention-floor.json de cible, abaissé à la main dans l'état,
	// ne change pas le plancher externe.
	resticDir := filepath.Join(b.runner.restic.source.stateDir.Name(), resticDir)
	if err := os.MkdirAll(resticDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resticDir, retentionFloorFile), []byte(`{"keep_daily":1,"keep_weekly":0,"keep_monthly":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(b.restic.callsMade())
	b.play(t, externalRetainOrder(t, 1, 1))
	for _, call := range b.restic.callsMade()[before:] {
		if slices.Contains(call.args, "forget") && keepLastOf(t, call.args) < 3 {
			t.Errorf("le plancher externe s'abaisse par un fichier de l'état : %v", call.args)
		}
	}
}

// R-E3-19, ARB-69 : vérifier, élaguer et mettre à disposition son propre dépôt
// externe demandent restic.database, que restic.produce couvre ; sans l'un ni
// l'autre, refusé (right_missing). restic.verify et restic.target (droits d'une
// cible) ne sont pas demandés.
func TestR_E3_19_ExternalVerifyAndRetainNeedOnlyTheDatabaseRight(t *testing.T) {
	withProduce := newResticBench(t, "restic.produce")
	expectResult(t, withProduce.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	for name, order := range map[string]externalOrder{"verify": externalVerifyOrder(t), "retain": externalRetainOrder(t, 3, 7)} {
		final := finalOf(t, withProduce.play(t, order))
		if final.Reason == agentwire.ReasonRightMissing {
			t.Errorf("%s vers un dépôt externe avec restic.produce : refusé pour un droit manquant (%+v)", name, final)
		}
	}

	withoutProduce := newResticBench(t)
	for name, order := range map[string]externalOrder{"provision": externalProvisionOrder(t), "verify": externalVerifyOrder(t), "retain": externalRetainOrder(t, 3, 7)} {
		final := finalOf(t, withoutProduce.play(t, order))
		if final.State != agentwire.ActionRefused || final.Reason != agentwire.RightMissing(agentpolicy.CapabilityResticDatabase) {
			t.Errorf("%s sans restic.database : %+v, il faut right_missing:restic.database", name, final)
		}
	}
	if calls := withoutProduce.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic a été lancé %d fois sans le droit", len(calls))
	}
}

// R-E3-19 : la vérification par la source est un restic check, puis la
// relecture d'un échantillon ; elle ne rapporte au serveur que des comptes.
func TestR_E3_19_ExternalVerifyChecksThenReadsASampleAndReportsCounts(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	before := len(b.restic.callsMade())
	b.restic.answer = answerVerification
	final := expectResult(t, b.play(t, externalVerifyOrder(t)), agentwire.ActionSucceeded, "")
	calls := b.restic.callsMade()[before:]
	if len(calls) == 0 || !slices.Contains(calls[0].args, "check") {
		t.Fatalf("la vérification commence par restic check : %+v", calls)
	}
	if final.Verify == nil || *final.Verify != (agentwire.ResticVerifyReport{Snapshots: 1, Files: 1, Bytes: 10}) {
		t.Errorf("le résultat ne porte pas les comptes de la vérification : %+v", final.Verify)
	}
}

// answerVerification joue les quatre commandes de la vérification : check,
// le dernier instantané, son contenu, la relecture d'un fichier de dix octets.
func answerVerification(call fakeCall, _ int, stdout, _ io.Writer) int {
	switch {
	case slices.Contains(call.args, "check"):
		_, _ = io.WriteString(stdout, "no errors were found\n")
	case slices.Contains(call.args, "snapshots"):
		_, _ = io.WriteString(stdout, `[{"id":"`+testSnapshotID+`","time":"2026-11-01T02:00:00Z"}]`)
	case slices.Contains(call.args, "ls"):
		_, _ = io.WriteString(stdout, `{"struct_type":"node","type":"file","path":"/srv/ghost/note.txt","size":10}`+"\n")
	case slices.Contains(call.args, "dump"):
		_, _ = io.WriteString(stdout, "0123456789")
	}
	return 0
}

// R-E3-5 : sans mise à disposition réussie, la source ne sauvegarde pas, ne
// purge pas, ne vérifie pas ; un restic qui échoue à la relecture laisse la
// destination non mise à disposition, et ses identifiants n'en sortent pas.
func TestR_E3_5_ASourceNeverRunsAgainstADestinationItHasNotProvisioned(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	b.service(t, "ghost")
	for _, order := range map[string]externalOrder{
		"backup": externalBackupOrder(t, "ghost"), "retain": externalRetainOrder(t, 3, 7), "verify": externalVerifyOrder(t),
	} {
		expectResult(t, b.play(t, order), agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	}
	if calls := b.restic.callsMade(); len(calls) != 0 {
		t.Fatalf("restic lancé %d fois sans mise à disposition", len(calls))
	}

	b.restic.answer = func(call fakeCall, _ int, _, stderr io.Writer) int {
		_, _ = io.WriteString(stderr, "Fatal: unable to open config file: AccessDenied key "+call.env["AWS_ACCESS_KEY_ID"]+"\n")
		return 1
	}
	result := finalOf(t, b.play(t, externalProvisionOrder(t)))
	if result.State != agentwire.ActionFailed || result.Reason != agentwire.ReasonResticFailed {
		t.Fatalf("une relecture en échec : %+v", result)
	}
	for _, line := range result.Output {
		for _, witness := range witnesses() {
			if strings.Contains(line.Line, witness) {
				t.Errorf("un identifiant est dans la sortie : %q", line.Line)
			}
		}
	}
	if b.runner.restic.source.isExternalProvisioned(externalDestination) {
		t.Error("la destination est dite mise à disposition après un échec")
	}
	expectResult(t, b.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
}

// R-E3-5 : un état dont le mode a été desserré, ou dont un secret a changé de
// forme, n'est pas un état : la source refuse plutôt que d'envoyer ce qu'elle
// lit.
func TestR_E3_5_ALooseOrMalformedStateIsRefused(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	b.service(t, "ghost")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	state := filepath.Join(b.runner.restic.source.stateDir.Name(), resticDir, externalDir, externalDestination)
	if !b.runner.restic.source.isExternalProvisioned(externalDestination) {
		t.Fatal("la mise à disposition n'a rien posé")
	}
	for _, name := range []string{externalAccessKeyFile, externalSecretKeyFile, externalRepoPasswordFile, externalStateFile} {
		info, err := os.Stat(filepath.Join(state, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s : %v %v, il faut 0600", name, info, err)
		}
	}
	if err := os.Chmod(filepath.Join(state, externalSecretKeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if b.runner.restic.source.isExternalProvisioned(externalDestination) {
		t.Error("une clé lisible d'autres comptes est acceptée")
	}
	if err := os.Chmod(filepath.Join(state, externalSecretKeyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, externalRepoPasswordFile), []byte("pas un mot de passe restic !"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b.runner.restic.source.isExternalProvisioned(externalDestination) {
		t.Error("un mot de passe hors forme est accepté")
	}
}

// R-E3-5 : des paramètres ou un secret mal formés, ou une adresse en http hors
// de la boucle locale, ne lancent rien.
func TestR_E3_5_AMalformedProvisionOrderLaunchesNothing(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	badEndpoint := externalParams()
	badEndpoint.Endpoint = "http://s3.example.org"
	badSecret := externalSecret()
	badSecret.AccessKey = "AKIA WITNESS"
	for _, order := range map[string]externalOrder{
		"adresse en http":  {kind: agentwire.KindResticExternalProvision, params: badEndpoint, secret: externalSecret()},
		"secret mal formé": {kind: agentwire.KindResticExternalProvision, params: externalParams(), secret: badSecret},
		"sans secret":      {kind: agentwire.KindResticExternalProvision, params: externalParams()},
	} {
		expectResult(t, b.play(t, order), agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	if calls := b.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic lancé %d fois", len(calls))
	}
}

// R-E3-8 : un seul passage restic à la fois par dépôt ; un ordre qui arrive
// pendant un autre est refusé « busy », sans lancer restic.
func TestR_E3_8_OneResticPassAtATimePerExternalRepository(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	b.service(t, "ghost")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	if !b.runner.restic.source.claimExternal(externalDestination) {
		t.Fatal("le dépôt est déjà pris")
	}
	before := len(b.restic.callsMade())
	for name, order := range map[string]externalOrder{
		"backup": externalBackupOrder(t, "ghost"), "retain": externalRetainOrder(t, 3, 7), "verify": externalVerifyOrder(t), "provision": externalProvisionOrder(t),
	} {
		final := finalOf(t, b.play(t, order))
		if final.Reason != agentwire.ReasonBusy {
			t.Errorf("%s pendant un autre passage : %+v", name, final)
		}
	}
	if got := len(b.restic.callsMade()); got != before {
		t.Errorf("restic lancé %d fois pendant un autre passage", got-before)
	}
	b.runner.restic.source.releaseExternal(externalDestination)
	expectResult(t, b.play(t, externalRetainOrder(t, 3, 7)), agentwire.ActionSucceeded, "")
}

// Q-T09-06-2 : l'agent borne par le bas, jamais par le haut : une rétention qui
// garde plus de trois instantanés garde ses comptes tels que demandés.
func TestR_E3_6_TheFloorNeverLowersWhatTheServerAsksToKeep(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	before := len(b.restic.callsMade())
	expectResult(t, b.play(t, externalRetainOrder(t, 9, 7)), agentwire.ActionSucceeded, "")
	var forget []string
	for _, call := range b.restic.callsMade()[before:] {
		if slices.Contains(call.args, "forget") {
			forget = call.args
		}
	}
	if keepLastOf(t, forget) != 9 || !slices.Contains(forget, "--keep-daily") {
		t.Errorf("la rétention demandée est changée : %v", forget)
	}
	// Une rétention qui porte un secret n'est pas celle du serveur : refusée.
	order := externalRetainOrder(t, 3, 7)
	order.secret = agentwire.ResticRetainSecret{RepoPassword: witnessRepoSecret}
	expectResult(t, b.play(t, order), agentwire.ActionFailed, agentwire.ReasonBadOrder)
}

// R-E3-5 : restic.external.provision refuse un stockage en http, même vers la
// boucle locale, tant que l'indicateur de banc n'est pas posé : la production
// n'envoie jamais ses identifiants en clair.
func TestR_E3_5_ProvisionRefusesPlainHTTPWithoutTheBenchFlag(t *testing.T) {
	t.Setenv(brand.TestPlainS3Env, "")
	b := newResticBench(t, "restic.produce")
	order := externalProvisionOrder(t)
	params := order.params.(agentwire.ResticExternalProvisionParams)
	params.Endpoint = "http://127.0.0.1:9000"
	order.params = params
	expectResult(t, b.play(t, order), agentwire.ActionFailed, agentwire.ReasonBadOrder)
	if calls := b.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic lancé %d fois pour un stockage en clair", len(calls))
	}
	if _, err := os.Stat(filepath.Join(b.runner.restic.source.stateDir.Name(), resticDir, externalDir, externalDestination)); err == nil {
		t.Error("un dossier de destination a été posé pour un stockage en clair")
	}

	t.Setenv(brand.TestPlainS3Env, "1")
	expectResult(t, b.play(t, order), agentwire.ActionSucceeded, "")
}

// R-E3-5 : une destination déjà posée qui change d'adresse ou de chemin laisse
// une ligne Warn ; la même destination rejouée n'en laisse aucune.
func TestR_E3_5_ReplacingAProvisionedDestinationLeavesAWarning(t *testing.T) {
	b := newResticBench(t, "restic.produce")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	if strings.Contains(b.logs.String(), "destination replaced") {
		t.Fatalf("une destination inchangée est signalée : %s", b.logs.String())
	}

	moved := externalProvisionOrder(t)
	params := moved.params.(agentwire.ResticExternalProvisionParams)
	params.Endpoint = "https://autre.example.org"
	moved.params = params
	expectResult(t, b.play(t, moved), agentwire.ActionSucceeded, "")
	logged := b.logs.String()
	for _, want := range []string{"level=WARN", "destination replaced", "s3.example.org", "autre.example.org"} {
		if !strings.Contains(logged, want) {
			t.Errorf("le journal ne porte pas %q : %s", want, logged)
		}
	}
	for _, witness := range witnesses() {
		if strings.Contains(logged, witness) {
			t.Errorf("un secret est dans la ligne Warn : %s", witness)
		}
	}
}
