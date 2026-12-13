package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// setup --restore (B1, E3 §3) : une première machine Kagu s'installe, sa nuit
// dépose l'archive de la base et la clé scellée dans le dépôt de sa
// destination ; la machine est perdue ; une machine neuve repart de ce dépôt.

// Les identifiants témoins de la destination, tapés à la question.
const (
	restoreAccessKey = "AKIAWITNESS0T0912ACCESS"             // gitleaks:allow -- faux secret de test
	restoreSecretKey = "secret-key-witness-0t0912-a9c4e55d7" // gitleaks:allow -- faux secret de test
)

// fakeStorage est la destination : ses dépôts, et le dossier des sauvegardes
// de la base qu'un instantané rend.
type fakeStorage struct {
	repositories []string
	folder       map[string][]byte
	// Ce que setup a demandé : le dépôt, le mot de passe du fichier.
	fetched  []string
	password string
	// Où setup a demandé de ramener, et le mode de ce dossier à ce moment.
	targets    []string
	targetMode os.FileMode
}

func (s *fakeStorage) Repositories(context.Context, restoreStorage) ([]string, error) {
	return s.repositories, nil
}

func (s *fakeStorage) FetchDatabaseFolder(_ context.Context, _ restoreStorage, repoPath, passwordFile, target string) error {
	s.fetched = append(s.fetched, repoPath)
	s.targets = append(s.targets, target)
	if info, err := os.Stat(filepath.Dir(target)); err == nil {
		s.targetMode = info.Mode().Perm()
	}
	password, err := os.ReadFile(passwordFile) // #nosec G304 -- le fichier que setup a écrit dans son dossier de travail.
	if err != nil {
		return err
	}
	s.password = string(password)
	folder := filepath.Join(target, brand.AgentDatabaseBackupsDir)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	for name, content := range s.folder {
		if err := os.WriteFile(filepath.Join(folder, name), content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// lostServer est la machine Kagu installée, puis sauvegardée : ce qu'elle
// avait, et la destination qui porte sa base.
type lostServer struct {
	bench     *setupBench
	name      string
	agentID   string
	serverKey ed25519.PublicKey
	secretKey []byte
	recovery  recovery.Key
	storage   *fakeStorage
}

// newLostServer installe une machine Kagu, puis fait la nuit de sa base :
// l'archive chiffrée pour une clé que passphrase scelle (vide : la phrase que
// la clé de secours dérive, R-E3-4).
func newLostServer(t *testing.T, passphrase string) *lostServer {
	t.Helper()
	return newLostServerWith(t, passphrase, func(*setupBench) {})
}

// newLostServerWith joue prepare sur la machine installée avant la nuit de
// sa base : ce qu'elle portait de plus que setup.
func newLostServerWith(t *testing.T, passphrase string, prepare func(*setupBench)) *lostServer {
	t.Helper()
	old := newSetupBench(t)
	if out, err := old.run(noTerminal, ""); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	prepare(old)
	ctx := context.Background()
	local, err := old.parts.machines.Get(ctx, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := old.parts.actions.ServerKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := recovery.New()
	if err != nil {
		t.Fatal(err)
	}
	if passphrase == "" {
		if passphrase, err = key.Password(recovery.DatabaseLabel); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := filepath.Join(t.TempDir(), brand.DatabaseFile)
	if err := old.parts.db.SnapshotDatabase(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	database, err := os.ReadFile(snapshot) // #nosec G304 -- la copie du test.
	if err != nil {
		t.Fatal(err)
	}
	// Le serve du banc scelle en mémoire : la clé de l'archive est un témoin.
	secret := []byte("la clé des secrets de la machine perdue")
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	// Une clé d'avant, scellée par une autre phrase, reste à côté : setup
	// essaie chacune.
	other, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	night := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	archive := packArchive(t, identity, []archiveEntry{{brand.DatabaseFile, database}, {brand.SecretKeyFile, secret}})
	return &lostServer{
		bench: old, name: local.Name, agentID: local.Agent.ID, serverKey: public, secretKey: secret, recovery: key,
		storage: &fakeStorage{
			repositories: []string{brand.ID + "/nas-22222222", brand.ID + "/" + local.Name + "-" + machine.LocalID},
			folder: map[string][]byte{
				agentwire.BackupFileName(agentwire.DatabaseSubject, night.Add(-24*time.Hour)): []byte("une archive plus ancienne"),
				agentwire.BackupFileName(agentwire.DatabaseSubject, night):                    archive,
				agentwire.BackupKeyFileName("0123456789abcdef"):                               sealIdentity(t, other, "une autre phrase de la base"),
				agentwire.BackupKeyFileName("fedcba9876543210"):                               sealIdentity(t, identity, passphrase),
			},
		},
	}
}

// restoreOn lance setup --restore sur une machine neuve, les réponses tapées
// au terminal ; secrets suit la clé secrète et la clé de secours.
func (l *lostServer) restoreOn(t *testing.T, secrets string) (*setupBench, string, error) {
	t.Helper()
	fresh := newSetupBench(t)
	fresh.storage = l.storage
	fresh.secrets = fakeTerminal(restoreSecretKey + "\n" + l.recovery.Shown() + "\n" + secrets)
	out, err := fresh.run(domainThen("", restoreQuestions), "", "--restore", "--rights", "manage")
	return fresh, out, err
}

// restoreQuestions : l'adresse, la région et la clé d'accès du stockage.
const restoreQuestions = "https://s3.example.org/kagu-bucket\neu-west-1\n" + restoreAccessKey + "\n"

// R-E3-11, critère 9 et B1 : une seule machine. setup --restore prend le dépôt
// de la machine Kagu, l'ouvre par le mot de passe que la clé de secours dérive,
// pose la base et secret.key de la dernière archive, enrôle un agent neuf sur
// la machine Kagu de la base (même identifiant, même nom, l'ancien agent
// révoqué), et la remplace : aucune ligne « trust » à taper.
func TestR_E3_11_SetupRestoreOnOneMachineAsksNoTrustLine(t *testing.T) {
	lost := newLostServer(t, "")
	fresh, out, err := lost.restoreOn(t, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Join(lost.storage.fetched, " ") != brand.ID+"/"+lost.name+"-"+machine.LocalID {
		t.Fatalf("dépôt ramené : %v", lost.storage.fetched)
	}
	derived, err := lost.recovery.Password(recovery.MachineLabel(machine.LocalID))
	if err != nil || lost.storage.password != derived {
		t.Fatalf("le dépôt s'ouvre par le mot de passe dérivé « kagu/restic/local » (%v)", err)
	}
	secret, err := os.ReadFile(filepath.Join(fresh.paths.stateDir, brand.SecretKeyFile)) // #nosec G304 -- l'état du banc.
	if err != nil || string(secret) != string(lost.secretKey) {
		t.Fatalf("secret.key restaurée : %v", err)
	}
	if strings.Contains(out, "trust set") || strings.Contains(out, "trust add") {
		t.Fatalf("une seule machine : aucune ligne trust\n%s", out)
	}
	lineOf(t, out, fresh.text(t).Get(string("step.setup.replace")))
	machines, err := fresh.parts.machines.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(machines) != 1 || machines[0].ID != machine.LocalID || machines[0].Name != lost.name {
		t.Fatalf("la fiche de l'ancienne machine est remplacée, pas doublée : %+v", machines)
	}
	if machines[0].Agent.ID == lost.agentID || !machines[0].Online {
		t.Fatalf("un agent neuf, en ligne, tient la machine Kagu : %+v", machines[0].Agent)
	}
	for place, text := range map[string]string{"la sortie": out, "setup.json": readSetupJSON(t, fresh), "le journal de serve": fresh.logs.String()} {
		for _, secret := range []string{restoreSecretKey, lost.recovery.Shown(), derived} {
			if strings.Contains(text, secret) {
				t.Errorf("un secret tapé est dans %s", place)
			}
		}
	}
}

// R-E3-3, R-A3-14, critère 15 : la clé du serveur n'est pas dans l'archive.
// serve en tire une neuve ; la politique de cette machine la porte par
// « trust set », seule : l'ancienne, peut-être volée, n'y est plus.
func TestR_E3_3_SetupRestoreLaysTheNewServerKeyAlone(t *testing.T) {
	lost := newLostServer(t, "")
	fresh, out, err := lost.restoreOn(t, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(fresh.paths.stateDir, brand.ServerKeyFile)); err == nil {
		t.Fatal("setup --restore a posé une server.key : elle ne vient jamais d'une sauvegarde")
	}
	public, _, err := fresh.parts.actions.ServerKey()
	if err != nil {
		t.Fatal(err)
	}
	if ed25519.PublicKey(public).Equal(lost.serverKey) {
		t.Fatal("la clé neuve est l'ancienne")
	}
	keys := storedPolicy(t, fresh.place).ServerKeys
	if len(keys) != 1 || !ed25519.PublicKey(public).Equal(ed25519.PublicKey(keys[0].Key)) {
		t.Fatalf("la politique porte %d clé(s), il faut la seule clé neuve", len(keys))
	}
}

// R-E3-4 : une base dont la phrase a été choisie à la main : la clé de secours
// n'ouvre pas sa clé, setup demande la phrase, et une phrase fausse ne pose
// rien.
func TestR_E3_4_SetupRestoreAsksTheHandChosenPassphrase(t *testing.T) {
	lost := newLostServer(t, restorePassphrase)
	fresh, out, err := lost.restoreOn(t, "une phrase fausse et longue\n")
	var refused *refusal
	if !errors.As(err, &refused) || !strings.Contains(out, fresh.text(t).Get("setup.restore_passphrase_refused")) {
		t.Fatalf("phrase fausse : %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(fresh.paths.stateDir, brand.DatabaseFile)); err == nil {
		t.Fatal("une phrase fausse a posé une base")
	}

	fresh, out, err = lost.restoreOn(t, restorePassphrase+"\n")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(fresh.paths.stateDir, brand.DatabaseFile)); err != nil {
		t.Fatalf("la bonne phrase ne pose pas la base : %v", err)
	}
}

// --restore ne recouvre jamais une installation : une base déjà là est
// refusée avant toute question ; sans dépôt de la machine Kagu, rien ne se pose.
func TestSetupRestore_RefusesALiveDatabaseAndAStorageWithoutTheServerRepository(t *testing.T) {
	lost := newLostServer(t, "")
	live := lost.bench
	live.storage = lost.storage
	live.secrets = fakeTerminal(restoreSecretKey + "\n" + lost.recovery.Shown() + "\n")
	out, err := live.run(domainThen("", restoreQuestions), "", "--restore")
	if err == nil || !strings.Contains(out, live.text(t).Format("setup.restore_database_present", live.paths.stateDir)) {
		t.Fatalf("setup --restore sur une machine installée doit être refusé : %v\n%s", err, out)
	}
	if len(lost.storage.fetched) != 0 {
		t.Fatalf("une installation vivante a fait lire la destination : %v", lost.storage.fetched)
	}

	lost.storage.repositories = []string{brand.ID + "/nas-22222222"}
	fresh, out, err := lost.restoreOn(t, "")
	if err == nil || !strings.Contains(out, fresh.text(t).Get("setup.restore_no_repository")) {
		t.Fatalf("sans dépôt de la machine Kagu : %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(fresh.paths.stateDir, brand.DatabaseFile)); err == nil {
		t.Fatal("une base posée sans dépôt")
	}
}

func readSetupJSON(t *testing.T, b *setupBench) string {
	t.Helper()
	content, err := os.ReadFile(b.paths.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// R-ARB136-1 : le dossier de travail est sous le dossier d'état (même système
// de fichiers que la cible, jamais /tmp en tmpfs), en 0700, et effacé en fin
// d'étape.
func TestR_ARB136_1_RestoreWorkDirIsUnderTheStateDir(t *testing.T) {
	lost := newLostServer(t, "")
	fresh, out, err := lost.restoreOn(t, "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(lost.storage.targets) != 1 {
		t.Fatalf("un seul dossier demandé : %v", lost.storage.targets)
	}
	work := filepath.Dir(lost.storage.targets[0])
	if filepath.Dir(work) != fresh.paths.stateDir {
		t.Errorf("le dossier de travail %q est hors du dossier d'état %q", work, fresh.paths.stateDir)
	}
	if lost.storage.targetMode != 0o700 {
		t.Errorf("mode du dossier de travail : %o, attendu 700", lost.storage.targetMode)
	}
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("le dossier de travail reste après l'étape : %v", err)
	}
}

// R-ARB136-2 : de l'instantané, setup ne ramène que la plus récente archive et
// les clés scellées, jamais les archives plus anciennes ni un autre fichier.
func TestR_ARB136_2_RestoreFetchesOnlyTheLatestArchiveAndTheKeys(t *testing.T) {
	dir := brand.AgentDatabaseBackupsDir
	night := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	oldest := agentwire.BackupFileName(agentwire.DatabaseSubject, night.Add(-48*time.Hour))
	older := agentwire.BackupFileName(agentwire.DatabaseSubject, night.Add(-24*time.Hour))
	latest := agentwire.BackupFileName(agentwire.DatabaseSubject, night)
	keyA, keyB := agentwire.BackupKeyFileName("0123456789abcdef"), agentwire.BackupKeyFileName("fedcba9876543210")
	var listing strings.Builder
	listing.WriteString(`{"struct_type":"snapshot","id":"x"}` + "\n")
	for _, name := range []string{oldest, latest, older, keyA, "notes.txt", keyB} {
		listing.WriteString(`{"struct_type":"node","type":"file","path":"` + dir + "/" + name + `","size":1}` + "\n")
	}
	listing.WriteString(`{"struct_type":"node","type":"file","path":"` + dir + `/sub/` + agentwire.BackupFileName(agentwire.DatabaseSubject, night.Add(time.Hour)) + `","size":1}` + "\n")
	wanted, err := databaseFilesIn([]byte(listing.String()))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{dir + "/" + latest, dir + "/" + keyA, dir + "/" + keyB}
	if strings.Join(wanted, " ") != strings.Join(want, " ") {
		t.Errorf("à ramener : %v, attendu %v", wanted, want)
	}
}

func TestR_ARB136_2_RestoreRefusesASnapshotWithoutArchiveOrKey(t *testing.T) {
	dir := brand.AgentDatabaseBackupsDir
	name := agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC))
	listing := `{"struct_type":"node","type":"file","path":"` + dir + "/" + name + `","size":1}` + "\n"
	if _, err := databaseFilesIn([]byte(listing)); !errors.Is(err, errNoDatabaseArchive) {
		t.Errorf("sans clé : %v", err)
	}
}

// declareRunningProxy donne à la machine installée le proxy de Kagu, pris en
// main et en marche : ce que la base d'une machine à domaine porte.
func declareRunningProxy(t *testing.T, b *setupBench) {
	t.Helper()
	ctx := context.Background()
	project, err := b.parts.declared.CreateProject(ctx, directory.ProjectDefinition{Name: directory.BaseProjectName})
	if err != nil {
		t.Fatal(err)
	}
	definition, err := manifest.ModelDefinition(proxymodel.Model(), machine.LocalID, "")
	if err != nil {
		t.Fatal(err)
	}
	place, err := directory.PlacementOfEnvironment([]directory.Project{project}, directory.BaseEnvironmentID([]directory.Project{project}))
	if err != nil {
		t.Fatal(err)
	}
	installed, err := b.parts.declared.InstallService(ctx, directory.Installation{
		Definition: definition, Model: proxymodel.Ref(), Place: place,
		Admit: func(context.Context) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	proxy := installed.Service
	if _, err := b.parts.declared.ManageService(ctx, proxy.ID, directory.ManagedByDeploy); err != nil {
		t.Fatal(err)
	}
	if err := b.parts.declared.SetServiceLife(ctx, proxy.ID, directory.LifeRunning); err != nil {
		t.Fatal(err)
	}
}

// okJudge : le nom pointe sur la machine Kagu, sans réseau.
type okJudge struct{}

func (okJudge) Judge(context.Context, directory.Address, directory.MachineReach) directory.Verdict {
	return directory.Verdict{Name: directory.VerdictLine{Tone: directory.ToneOK}}
}

func (okJudge) JudgeName(context.Context, string, directory.MachineReach) directory.VerdictLine {
	return directory.VerdictLine{Tone: directory.ToneOK}
}

func (okJudge) CheckBaseDomain(context.Context, directory.MachineReach) directory.BaseDomainVerdict {
	return directory.BaseDomainVerdict{VerdictLine: directory.VerdictLine{Tone: directory.ToneOK}}
}

// R-B1-1, ARB-156 : setup --restore pose la question du domaine comme un
// setup neuf. La réponse mène l'installation jusqu'au proxy, que la base
// restaurée porte déjà : il est gardé, pas redéclaré.
func TestR_B1_1_SetupRestoreAsksTheDomainAndReachesTheProxy(t *testing.T) {
	lost := newLostServerWith(t, "", func(old *setupBench) { declareRunningProxy(t, old) })
	fresh := newSetupBench(t)
	fresh.storage, fresh.publicURL, fresh.judge = lost.storage, "https://kagu.example.org", okJudge{}
	fresh.system.bridge = netip.MustParseAddr("172.17.0.1")
	fresh.secrets = fakeTerminal(restoreSecretKey + "\n" + lost.recovery.Shown() + "\n")
	out, err := fresh.run(domainThen("kagu.example.org", restoreQuestions), step.SetupProxy, "--restore", "--rights", "manage")
	if !errors.Is(err, errSetupCut) {
		t.Fatalf("setup devait aller jusqu'à l'étape du proxy : %v\n%s", err, out)
	}
	text := fresh.text(t)
	if !strings.Contains(out, text.Get("setup.domain_question")) {
		t.Fatalf("la question du domaine n'est pas posée\n%s", out)
	}
	lineOf(t, out, text.Get(string(step.SetupProxy)))
	if state := savedSetupState(t, fresh); state.Domain != "kagu.example.org" || state.Proxy != proxyManaged {
		t.Fatalf("setup.json : %+v", state)
	}
	proxy, found, err := proxyOf(t, fresh.parts.db)
	if err != nil || !found || proxy.Life != directory.LifeRunning {
		t.Fatalf("le proxy de la base restaurée est gardé : %+v %v %v", proxy, found, err)
	}
}

// R-B1-17 : un domaine refusé l'est avant que la destination soit lue ou que
// la base soit posée.
func TestR_B1_17_SetupRestoreRefusesABadDomainBeforeReadingTheStorage(t *testing.T) {
	lost := newLostServer(t, "")
	fresh := newSetupBench(t)
	fresh.storage = lost.storage
	fresh.secrets = fakeTerminal(restoreSecretKey + "\n" + lost.recovery.Shown() + "\n")
	out, err := fresh.run(domainThen("203-0-113-7.sslip.io", restoreQuestions), "", "--restore", "--rights", "manage")
	var refused *refusal
	if !errors.As(err, &refused) || refused.message != fresh.text(t).Get("setup.domain_generic") {
		t.Fatalf("un nom sous un DNS générique doit être refusé : %v\n%s", err, out)
	}
	if len(lost.storage.fetched) != 0 {
		t.Fatalf("la destination a été lue : %v", lost.storage.fetched)
	}
	if _, err := os.Stat(filepath.Join(fresh.paths.stateDir, brand.DatabaseFile)); err == nil {
		t.Fatal("une base posée malgré le refus")
	}
}
