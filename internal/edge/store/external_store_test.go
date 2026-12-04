package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/seal"
)

func externalFixture(t *testing.T) (*DB, restic.Destination) {
	t.Helper()
	db := openTestDB(t)
	insertMachines(t, db, "m1", "m2")
	key, err := recovery.New()
	if err != nil {
		t.Fatal(err)
	}
	destination := restic.Destination{
		ID: "0123456789abcdef", Name: "coffre", Kind: restic.DestinationKindS3, Endpoint: "https://s3.example.org", Bucket: "kagu-bucket",
		Region: "eu-west-1", Prefix: "kagu", Retention: restic.ExternalRetention(), CreatedAt: time.Unix(10, 0),
	}
	sources := []restic.ExternalSource{
		{DestinationID: destination.ID, MachineID: "m1", RepoPath: "kagu/vps-m1", Secrets: restic.ExternalSecrets{AccessKey: witnessAccessKey, SecretKey: witnessSecretKey, RepoPassword: witnessRepoSecret}},
		{DestinationID: destination.ID, MachineID: "m2", RepoPath: "kagu/vps-m2", Secrets: restic.ExternalSecrets{AccessKey: "other-access-key", SecretKey: "other-secret-key", RepoPassword: "other-repo-password-0123456789abcdef"}},
	}
	if err := db.InsertExternalDestination(context.Background(), destination, key, sources); err != nil {
		t.Fatal(err)
	}
	return db, destination
}

// R-E3-5 : les secrets d'une source ne s'ouvrent que pour un ordre ; la liste
// n'en porte aucun ; chaque secret est scellé pour SA ligne.
func TestR_E3_5_ExternalSecretsAreOpenedForAnOrderAndNeverListed(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	listed, err := db.ListExternalSources(ctx)
	if err != nil || len(listed) != 2 {
		t.Fatalf("liste : %d %v", len(listed), err)
	}
	for _, source := range listed {
		if source.Secrets != (restic.ExternalSecrets{}) {
			t.Errorf("une source listée porte ses secrets : %+v", source.Secrets)
		}
	}
	opened, err := db.GetExternalSource(ctx, destination.ID, "m1")
	if err != nil || opened.Secrets.AccessKey != witnessAccessKey || opened.Secrets.SecretKey != witnessSecretKey || opened.Secrets.RepoPassword != witnessRepoSecret {
		t.Fatalf("la source ne s'ouvre pas : %v", err)
	}
	if opened.RepoPath != "kagu/vps-m1" || opened.MachineName != "vps-m1" {
		t.Errorf("source %+v", opened)
	}
	if _, err := db.GetExternalSource(ctx, destination.ID, "absente"); !errors.Is(err, restic.ErrDestinationNotFound) {
		t.Errorf("une source absente : %v", err)
	}
	// Un chiffré de m1 recopié sur m2 ne s'ouvre pas : il est lié à sa ligne.
	exec(t, db, `UPDATE external_sources SET repo_password = (SELECT repo_password FROM external_sources WHERE machine_id = 'm1') WHERE machine_id = 'm2'`)
	if _, err := db.GetExternalSource(ctx, destination.ID, "m2"); !errors.Is(err, ErrSecretUnreadable) {
		t.Errorf("un secret recopié sur une autre ligne s'ouvre : %v", err)
	}
}

// R-E3-5 : la clé de secours est scellée, jamais lue par aucune requête du
// store ; une destination au même nom est refusée.
func TestR_E3_5_TheRecoveryKeyIsSealedAndANameIsTakenOnce(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	if stored := rawColumn(t, db, `SELECT recovery_key FROM external_destinations`); !seal.IsSealed(stored) {
		t.Fatalf("clé de secours non scellée : %q", stored)
	}
	again := destination
	again.ID = "fedcba9876543210"
	if err := db.InsertExternalDestination(ctx, again, recovery.Key{}, nil); !errors.Is(err, restic.ErrDestinationExists) {
		t.Fatalf("même nom : %v", err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM external_destinations`); got != 1 {
		t.Errorf("%d destinations, une seule : un refus n'écrit rien", got)
	}
	listed, err := db.ListExternalDestinations(ctx)
	if err != nil || len(listed) != 1 || listed[0].Retention != restic.ExternalRetention() {
		t.Errorf("liste %+v %v", listed, err)
	}
}

// R-E3-19 : la vérification d'un dépôt externe garde sa dernière réussite
// quand un essai échoue ; les ordres se retrouvent par leur run.
func TestR_E3_19_ExternalVerifyKeepsTheLastSuccessThroughAFailure(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	success := restic.VerifyOutcome{RunID: "run1", State: restic.StateSucceeded, At: time.Unix(100, 0), Snapshots: 1, Files: 2, Bytes: 3}
	if err := db.NoteExternalVerify(ctx, destination.ID, "m1", success); err != nil {
		t.Fatal(err)
	}
	failure := restic.VerifyOutcome{RunID: "run2", State: restic.StateFailed, Reason: "check_failed", At: time.Unix(200, 0), SuccessAt: time.Unix(100, 0)}
	if err := db.NoteExternalVerify(ctx, destination.ID, "m1", failure); err != nil {
		t.Fatal(err)
	}
	found, err := db.FindExternalSourceByVerifyRun(ctx, "m1", "run2")
	if err != nil || found.Verify.State != restic.StateFailed || !found.Verify.SuccessAt.Equal(time.Unix(100, 0)) {
		t.Fatalf("après l'échec : %+v %v", found.Verify, err)
	}
	if _, err := db.FindExternalSourceByVerifyRun(ctx, "m2", "run2"); !errors.Is(err, restic.ErrDestinationNotFound) {
		t.Errorf("le run d'une autre machine se retrouve : %v", err)
	}
	if _, err := db.FindExternalSourceByVerifyRun(ctx, "m1", ""); !errors.Is(err, restic.ErrDestinationNotFound) {
		t.Errorf("un run vide se retrouve : %v", err)
	}
}

// La mise à disposition : réussie, la source est prête à l'instant donné ; un
// échec ensuite ne la défait pas.
func TestExternalProvisionMarksTheSourceReadyOnlyOnSuccess(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	if err := db.NoteExternalProvision(ctx, destination.ID, "m1", restic.ProvisionOutcome{RunID: "p1", State: restic.StateSent}, time.Unix(50, 0)); err != nil {
		t.Fatal(err)
	}
	source, err := db.FindExternalSourceByProvisionRun(ctx, "m1", "p1")
	if err != nil || !source.ProvisionedAt.IsZero() || source.Provision.State != restic.StateSent {
		t.Fatalf("envoyée : %+v %v", source, err)
	}
	if err := db.NoteExternalProvision(ctx, destination.ID, "m1", restic.ProvisionOutcome{RunID: "p1", State: restic.StateSucceeded}, time.Unix(60, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.NoteExternalProvision(ctx, destination.ID, "m1", restic.ProvisionOutcome{RunID: "p2", State: restic.StateFailed, Reason: "restic_failed"}, time.Unix(70, 0)); err != nil {
		t.Fatal(err)
	}
	source, err = db.GetExternalSource(ctx, destination.ID, "m1")
	if err != nil || !source.ProvisionedAt.Equal(time.Unix(60, 0)) || source.Provision.State != restic.StateFailed {
		t.Fatalf("après un échec : %+v %v", source, err)
	}
}

// R-SAUV-1 : retirer une destination efface ses sources (et leurs secrets), ses
// exclusions et ses sauvegardes d'office ; sortir un service deux fois garde la
// première ligne.
func TestR_SAUV_1_DeletingADestinationTakesItsSourcesExclusionsAndBackups(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'm1', 'ghost', '', 'application', 'container', 'operator', 1, 1)`)
	exclusion := restic.Exclusion{DestinationID: destination.ID, ServiceID: "svc_a", CreatedBy: "lucas", CreatedAt: time.Unix(5, 0)}
	if err := db.InsertExternalExclusion(ctx, exclusion); err != nil {
		t.Fatal(err)
	}
	exclusion.CreatedBy = "autre"
	if err := db.InsertExternalExclusion(ctx, exclusion); err != nil {
		t.Fatal(err)
	}
	if listed, err := db.ListExternalExclusions(ctx); err != nil || len(listed) != 1 || listed[0].CreatedBy != "lucas" {
		t.Fatalf("exclusions %+v %v", listed, err)
	}
	if err := db.InsertResticBackup(ctx, restic.Backup{
		ID: "b1", Name: "ghost → coffre", SourceMachineID: "m1", Scope: "service", ServiceID: "svc_a", DestinationID: destination.ID,
		RepoUser: "m1", Schedule: restic.ScheduleDaily, Retention: restic.ExternalRetention(), CreatedAt: time.Unix(6, 0),
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetResticBackup(ctx, "b1"); err != nil || got.DestinationID != destination.ID || got.DestinationName != "coffre" || got.TargetMachineID != "" {
		t.Fatalf("la sauvegarde d'office : %+v %v", got, err)
	}
	if err := db.DeleteExternalDestination(ctx, destination.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"external_sources", "external_exclusions", "restic_backups", "external_destinations"} {
		if got := count(t, db, `SELECT COUNT(*) FROM `+table); got != 0 { // #nosec G202 -- noms du test.
			t.Errorf("%s garde %d ligne(s) après la suppression", table, got)
		}
	}
	if err := db.DeleteExternalDestination(ctx, destination.ID); !errors.Is(err, restic.ErrDestinationNotFound) {
		t.Errorf("seconde suppression : %v", err)
	}
}

// R-E3-5 : la clé du serveur perdue (kagu secrets forget) vide les secrets des
// destinations ; la source garde les siens, le serveur ne peut plus les lui
// renvoyer.
func TestR_E3_5_ForgettingTheServerKeyEmptiesTheExternalSecrets(t *testing.T) {
	db, destination := externalFixture(t)
	ctx := context.Background()
	forgotten, err := db.ForgetSecrets(ctx, func() (string, error) { return "renewed", nil })
	if err != nil || forgotten.ExternalSources != 2 {
		t.Fatalf("oubliés : %+v %v", forgotten, err)
	}
	source, err := db.GetExternalSource(ctx, destination.ID, "m1")
	if err != nil || source.Secrets != (restic.ExternalSecrets{}) {
		t.Fatalf("les secrets oubliés se lisent : %+v %v", source.Secrets, err)
	}
	if got := rawColumn(t, db, `SELECT recovery_key FROM external_destinations`); got != "" {
		t.Errorf("la clé de secours oubliée reste : %q", got)
	}
}

// R-E3-18 : la case d'un environnement se pose et se relit ; un environnement
// absent est refusé ; un service géré le dit au plan.
func TestR_E3_18_TheEnvironmentBackupBoxIsWrittenAndRead(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	insertMachines(t, db, "m1")
	exec(t, db, `INSERT INTO projects (id, name, title, slug, created_at, updated_at) VALUES ('prj_a', 'blog', 'Blog', 'blog', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_prod', 'prj_a', 'production', 1, 1, 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, declared_by, environment_id, mode, folder, created_at, updated_at)
		VALUES ('svc_a', 'm1', 'ghost', '', 'application', 'compose', 'operator', 'env_prod', 'managed', 'blog/ghost-production', 1, 1)`)
	before, err := db.SetEnvironmentBackup(ctx, "env_prod", false)
	if err != nil || !before.Backup || before.Name != "production" || before.ProjectName != "blog" {
		t.Fatalf("avant : %+v %v", before, err)
	}
	environments, err := db.ListResticEnvironments(ctx)
	if err != nil || len(environments) != 1 || environments[0].Backup || !environments[0].Main {
		t.Fatalf("liste : %+v %v", environments, err)
	}
	service, err := db.ResticService(ctx, "svc_a")
	if err != nil || !service.Managed || service.EnvironmentBackup || service.EnvironmentID != "env_prod" {
		t.Fatalf("le service ne dit pas sa case : %+v %v", service, err)
	}
	if _, err := db.SetEnvironmentBackup(ctx, "env_absent", true); err == nil {
		t.Error("un environnement absent est accepté")
	}
}

// R-E3-14 : chez SFTP, la clé publique de chaque source se garde sur sa ligne
// et l'empreinte de l'hôte s'épingle sur la destination, une seule fois ; le
// compte se scelle comme une clé d'accès, sans clé secrète.
func TestR_E3_14_TheSFTPPublicKeyIsKeptPerSourceAndTheHostKeyIsPinnedOnce(t *testing.T) {
	db := openTestDB(t)
	insertMachines(t, db, "m1", "m2")
	key, err := recovery.New()
	if err != nil {
		t.Fatal(err)
	}
	destination := restic.Destination{
		ID: "fedcba9876543210", Name: "chez-moi", Kind: restic.DestinationKindSFTP, Endpoint: "sftp.example.org:2222", Prefix: "kagu",
		Retention: restic.ExternalRetention(), CreatedAt: time.Unix(10, 0),
	}
	sources := []restic.ExternalSource{
		{DestinationID: destination.ID, MachineID: "m1", RepoPath: "kagu/vps-m1", Secrets: restic.ExternalSecrets{AccessKey: "compte-m1", RepoPassword: witnessRepoSecret}},
		{DestinationID: destination.ID, MachineID: "m2", RepoPath: "kagu/vps-m2", Secrets: restic.ExternalSecrets{AccessKey: "compte-m2", RepoPassword: witnessRepoSecret}},
	}
	ctx := context.Background()
	if err := db.InsertExternalDestination(ctx, destination, key, sources); err != nil {
		t.Fatal(err)
	}
	opened, err := db.GetExternalSource(ctx, destination.ID, "m1")
	if err != nil || opened.Secrets.AccessKey != "compte-m1" || opened.Secrets.SecretKey != "" {
		t.Fatalf("le compte SFTP ne se relit pas : %+v %v", opened.Secrets, err)
	}

	const first, second = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	if err := db.NoteExternalSFTP(ctx, destination.ID, "m1", "ssh-ed25519 AAAA-m1", first); err != nil {
		t.Fatal(err)
	}
	if err := db.NoteExternalSFTP(ctx, destination.ID, "m2", "ssh-ed25519 AAAA-m2", second); !errors.Is(err, restic.ErrHostKeyPinnedOther) {
		t.Fatalf("une autre empreinte que l'épinglée : %v", err)
	}
	if err := db.NoteExternalSFTP(ctx, destination.ID, "m2", "ssh-ed25519 AAAA-m2", first); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetExternalDestination(ctx, destination.ID)
	if err != nil || got.SFTPHostKeyFP != first {
		t.Errorf("l'empreinte épinglée est %q, la première posée %q reste (%v)", got.SFTPHostKeyFP, first, err)
	}
	listed, err := db.ListExternalSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range listed {
		if want := "ssh-ed25519 AAAA-" + source.MachineID; source.SFTPPublicKey != want {
			t.Errorf("%s : clé publique %q, il faut %q", source.MachineID, source.SFTPPublicKey, want)
		}
	}
	if err := db.NoteExternalSFTP(ctx, destination.ID, "absente", "ssh-ed25519 AAAA", first); !errors.Is(err, restic.ErrDestinationNotFound) {
		t.Errorf("une source absente : %v", err)
	}
	// Une destination SFTP ne s'écrit pas verrouillée, même par un composant qui se tromperait.
	if err := db.NoteExternalVerdict(ctx, destination.ID, restic.Verdict{Locked: new(true)}); err == nil {
		t.Error("la base garde une destination SFTP verrouillée")
	}
	if err := db.NoteExternalVerdict(ctx, destination.ID, restic.Verdict{Locked: new(false), UnlockedReason: restic.UnlockedSFTP}); err != nil {
		t.Errorf("le verdict d'une destination SFTP non verrouillée : %v", err)
	}
}

// R-E3-14 : deux rapports d'empreintes différentes, en même temps : un seul
// épingle, l'autre est refusé et sa clé publique n'est pas gardée.
func TestR_E3_14_TwoConcurrentHostKeysPinOnlyOne(t *testing.T) {
	db := openTestDB(t)
	insertMachines(t, db, "m1", "m2")
	key, err := recovery.New()
	if err != nil {
		t.Fatal(err)
	}
	destination := restic.Destination{
		ID: "fedcba9876543210", Name: "chez-moi", Kind: restic.DestinationKindSFTP, Endpoint: "sftp.example.org:2222", Prefix: "kagu",
		Retention: restic.ExternalRetention(), CreatedAt: time.Unix(10, 0),
	}
	sources := []restic.ExternalSource{
		{DestinationID: destination.ID, MachineID: "m1", RepoPath: "kagu/vps-m1", Secrets: restic.ExternalSecrets{AccessKey: "compte-m1", RepoPassword: witnessRepoSecret}},
		{DestinationID: destination.ID, MachineID: "m2", RepoPath: "kagu/vps-m2", Secrets: restic.ExternalSecrets{AccessKey: "compte-m2", RepoPassword: witnessRepoSecret}},
	}
	ctx := context.Background()
	if err := db.InsertExternalDestination(ctx, destination, key, sources); err != nil {
		t.Fatal(err)
	}
	fingerprints := map[string]string{
		"m1": "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"m2": "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
	}
	errs := make(map[string]error)
	var group sync.WaitGroup
	var mutex sync.Mutex
	start := make(chan struct{})
	for machineID, fingerprint := range fingerprints {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			err := db.NoteExternalSFTP(ctx, destination.ID, machineID, "ssh-ed25519 AAAA-"+machineID, fingerprint)
			mutex.Lock()
			errs[machineID] = err
			mutex.Unlock()
		}()
	}
	close(start)
	group.Wait()

	var winner string
	for machineID, err := range errs {
		switch {
		case err == nil && winner == "":
			winner = machineID
		case err == nil:
			t.Fatalf("les deux rapports ont épinglé : %q et %q", winner, machineID)
		case !errors.Is(err, restic.ErrHostKeyPinnedOther):
			t.Errorf("%s : %v, il faut ErrHostKeyPinnedOther", machineID, err)
		}
	}
	if winner == "" {
		t.Fatal("aucun rapport n'a épinglé")
	}
	got, err := db.GetExternalDestination(ctx, destination.ID)
	if err != nil || got.SFTPHostKeyFP != fingerprints[winner] {
		t.Errorf("empreinte épinglée %q, celle de %s est %q (%v)", got.SFTPHostKeyFP, winner, fingerprints[winner], err)
	}
	listed, err := db.ListExternalSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range listed {
		if kept := source.SFTPPublicKey != ""; kept != (source.MachineID == winner) {
			t.Errorf("%s : clé publique gardée %v, gagnant %s", source.MachineID, kept, winner)
		}
	}
}
