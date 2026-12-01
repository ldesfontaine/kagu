package restic

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que le domaine restic tient pour la destination S3 : le plan d'office,
// les constats de la supervision, les bornes de la vérification et l'absence
// de route vers la purge.

// planService : un service tel que le plan le lit. Le dossier de projet fait
// ses « données » ; sans lui, le service n'a rien à sauvegarder.
type planService struct {
	ID            string
	Managed       bool
	HasData       bool
	EnvironmentID string // vide : service non rangé
}

func planOfTheState(services []planService, environmentsOff []string, excluded []string) []string {
	refs := []ServiceRef{}
	for _, service := range services {
		ref := ServiceRef{ID: service.ID, Managed: service.Managed, EnvironmentID: service.EnvironmentID, EnvironmentBackup: !slices.Contains(environmentsOff, service.EnvironmentID)}
		if service.HasData {
			ref.Project = "app-" + service.ID
		}
		refs = append(refs, ref)
	}
	excludedSet := map[string]bool{}
	for _, id := range excluded {
		excludedSet[id] = true
	}
	planned := []string{}
	for _, service := range PlanOf(refs, nil, excludedSet) {
		planned = append(planned, service.ID)
	}
	return planned
}

// externalProtection : la protection d'un service vers une destination
// externe, telle que l'aperçu la rend : pas de machine cible.
func externalProtection(verify *VerifyView) Protection {
	protection := resticProtectionOf("b1", hoursAgo(10), verify)
	protection.TargetMachineID, protection.TargetMachineName = "", ""
	protection.DestinationID, protection.DestinationName = "0123456789abcdef", "coffre"
	return protection
}

// R-E3-7  : un échec de sauvegarde est un constat, qu'il y ait
// eu une réussite récente ou non. Aujourd'hui seul « pas de réussite depuis
// 36 h » existe (backup_stale) : un échec d'hier soir ne dit rien avant
// demain soir.
func TestR_E3_7_AFailedBackupIsAFinding(t *testing.T) {
	failed := resticProtectionOf("b1", hoursAgo(10), nil)
	failed.State, failed.Reason = ProtectionFailed, "restic_failed"
	findings := FindingsOf(Overview{Sources: []Source{serviceSource(failed)}}, now)
	i := slices.IndexFunc(findings, func(f Finding) bool { return f.Kind == "backup_failed" })
	if i < 0 {
		t.Fatalf("aucun constat backup_failed pour un dernier essai en échec : %+v", findings)
	}
	got := findings[i]
	if got.ObjectID != "restic:b1" || got.MachineID != "vps" || got.ServiceID != "s1" || got.Reason != "restic_failed" {
		t.Errorf("le constat ne dit pas son objet, sa machine, son service et sa raison : %+v", got)
	}

	fine := resticProtectionOf("b1", hoursAgo(10), nil)
	if findings := FindingsOf(Overview{Sources: []Source{serviceSource(fine)}}, now); slices.ContainsFunc(findings, func(f Finding) bool { return f.Kind == "backup_failed" }) {
		t.Errorf("une sauvegarde qui réussit a un constat backup_failed : %+v", findings)
	}
}

// R-SAUV-10, Q-T09-06-1 : deux bornes, 14 jours (attention) et
// 30 jours (danger). Le critère 20 les vérifie toutes deux ; E3:29 et le
// critère 20 de la fiche sont corrigés pour les dire (PREP, écarts).
func TestR_SAUV_10_VerifyAlertOpensAt14DaysAndIsDangerAt30(t *testing.T) {
	if VerifyStaleAfter != 14*24*time.Hour || VerifyDangerAfter != 30*24*time.Hour {
		t.Fatalf("bornes %v et %v : la décision Q-T09-06-1 est 14 et 30 jours", VerifyStaleAfter, VerifyDangerAfter)
	}
	// Sur un dépôt de cible, tel qu'aujourd'hui : le code de T09-06 ne casse
	// ni l'un ni l'autre.
	for _, tested := range []struct {
		days   int
		stale  bool
		danger bool
	}{{13, false, false}, {15, true, false}, {29, true, false}, {31, true, true}} {
		verify := &VerifyView{State: StateSucceeded, SuccessAt: hoursAgo(24 * tested.days), IsStale: tested.stale}
		findings := FindingsOf(Overview{Sources: []Source{serviceSource(resticProtectionOf("b1", hoursAgo(10), verify))}}, now)
		var got *Finding
		for i := range findings {
			if findings[i].Kind == FindingRestoreStale {
				got = &findings[i]
			}
		}
		switch {
		case !tested.stale && got != nil:
			t.Errorf("%d jours : alerte de vérification trop tôt", tested.days)
		case tested.stale && got == nil:
			t.Errorf("%d jours : pas d'alerte de vérification", tested.days)
		case got != nil && got.Danger != tested.danger:
			t.Errorf("%d jours : danger = %v, il faut %v", tested.days, got.Danger, tested.danger)
		}
	}
}

// R-E3-19, R-SAUV-10 : vers une destination, le constat « test
// de restauration périmé » est celui du dépôt de la SOURCE : objet
// « repo:<source>>external:<id> », même gravité (14 j attention, 30 j
// danger), même alerte, rattachée à la source, sans machine cible.
func TestR_SAUV_10_ExternalRepositoryIsJudgedLikeATargetRepository(t *testing.T) {
	for _, tested := range []struct {
		days   int
		want   bool
		danger bool
	}{{13, false, false}, {15, true, false}, {31, true, true}} {
		verify := &VerifyView{State: StateSucceeded, SuccessAt: hoursAgo(24 * tested.days), IsStale: tested.days >= 14}
		protection := externalProtection(verify)
		findings := FindingsOf(Overview{Sources: []Source{serviceSource(protection)}}, now)
		var got *Finding
		for i := range findings {
			if findings[i].Kind == FindingRestoreStale {
				got = &findings[i]
			}
		}
		if (got != nil) != tested.want {
			t.Fatalf("%d jours : constat = %v, il faut %v", tested.days, got != nil, tested.want)
		}
		if got == nil {
			continue
		}
		if got.Danger != tested.danger || got.MachineID != "vps" || !strings.HasPrefix(got.ObjectID, "repo:vps>external:") {
			t.Errorf("%d jours : %+v (objet attendu repo:vps>external:<id>, machine vps)", tested.days, got)
		}
		if strings.Contains(got.Reason, "verify_right") {
			t.Errorf("la source vérifie avec restic.produce : le droit restic.verify (d'une cible) n'est pas la raison : %q", got.Reason)
		}
	}
}

// R-SAUV-1, R-E3-2, R-E3-18 : le plan d'office. Tout service
// géré qui a des données, moins ceux d'un environnement décoché, moins les
// exclusions de cette destination.
func TestR_SAUV_1_PlanIsEveryManagedServiceWithDataMinusEnvironmentsOffMinusExclusions(t *testing.T) {
	services := []planService{
		{ID: "svc_blog", Managed: true, HasData: true, EnvironmentID: "env_prod"},
		{ID: "svc_blog_pre", Managed: true, HasData: true, EnvironmentID: "env_pre"},
		{ID: "svc_observed", Managed: false, HasData: true, EnvironmentID: "env_prod"},
		{ID: "svc_stateless", Managed: true, HasData: false, EnvironmentID: "env_prod"},
		{ID: "svc_excluded", Managed: true, HasData: true, EnvironmentID: "env_prod"},
		{ID: "svc_unplaced", Managed: true, HasData: true},
	}
	got := planOfTheState(services, []string{"env_pre"}, []string{"svc_excluded"})
	slices.Sort(got)
	want := []string{"svc_blog", "svc_unplaced"}
	if !slices.Equal(got, want) {
		t.Errorf("plan %v, il faut %v : un service observé, sans données, d'un environnement décoché ou exclu n'y est pas ; un service non rangé y est", got, want)
	}
	// Un service déclaré plus tard entre d'office : le plan est une fonction
	// de l'état, pas une liste figée à la création.
	later := append(services, planService{ID: "svc_later", Managed: true, HasData: true, EnvironmentID: "env_prod"})
	if got := planOfTheState(later, []string{"env_pre"}, []string{"svc_excluded"}); !slices.Contains(got, "svc_later") {
		t.Errorf("un service déclaré plus tard n'entre pas d'office : %v", got)
	}
	// Recocher l'environnement le remet dans le plan.
	if got := planOfTheState(services, nil, []string{"svc_excluded"}); !slices.Contains(got, "svc_blog_pre") {
		t.Errorf("l'environnement recoché ne remet pas ses services : %v", got)
	}
}

// R-E3-6, Q-T09-06-2 : la purge externe n'a toujours aucune
// route. Ni un verbe (jeton), ni un fichier de routes ne nomme restic.retain :
// seule la nuit du serveur l'envoie (la garde de nodelete_test.go s'élargit
// à la seule nuit externe, par le nom du fichier qui l'envoie).
func TestR_E3_6_NoRouteNorVerbReachesTheExternalPurge(t *testing.T) {
	root := filepath.Join("..", "..", "..", "internal")
	var offenders []string
	for _, dir := range []string{"gesture/verb", "edge/server"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return walkErr
			}
			content, err := os.ReadFile(path) // #nosec G304 -- chemins du dépôt, lus par le test.
			if err != nil {
				return err
			}
			lower := strings.ToLower(string(content))
			if strings.Contains(lower, "resticretain") || strings.Contains(lower, "restic.retain") || strings.Contains(lower, "retainexternal") {
				offenders = append(offenders, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(offenders) != 0 {
		t.Errorf("un chemin vers la purge de plus (à trancher par Lucas, voir nodelete_test.go) : %v", offenders)
	}
}

// R-E3-5, piège 1 : les identifiants S3 ne passent que par l'environnement du
// processus fils, jamais par un argument (visible dans ps) ; le mot de passe du
// dépôt reste un fichier.
func TestR_E3_5_S3CredentialsReachResticOnlyThroughItsEnvironment(t *testing.T) {
	s3 := S3Repository{
		Endpoint: "https://s3.example.test", Bucket: "kagu-bucket", Region: "eu-west-1", Path: "kagu/vps-0a1b2c3d",
		AccessKey: "AKIAWITNESS0T0906ACCESS", SecretKey: "secret-key-witness-77d2b3f01a9c4e55", // gitleaks:allow -- faux secrets de test
	}
	retention := agentwire.ResticRetainParams{Repo: "external:0123456789abcdef", KeepLast: 3, KeepDaily: 7}
	forget, err := ForgetRepository("/usr/bin/restic", S3Place(s3), "/state/restic/external/x/repo-password", retention)
	if err != nil {
		t.Fatal(err)
	}
	check, err := CheckRepository("/usr/bin/restic", S3Place(s3), "/state/restic/external/x/repo-password")
	if err != nil {
		t.Fatal(err)
	}
	backup, err := BackupDirectory("/usr/bin/restic", Repository{Path: PathS3, S3: &s3, PasswordFile: "/state/restic/external/x/repo-password"}, "/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	for name, command := range map[string]Command{"forget": forget, "check": check, "backup": backup} {
		for _, arg := range command.Args {
			if strings.Contains(arg, s3.AccessKey) || strings.Contains(arg, s3.SecretKey) {
				t.Errorf("%s : un identifiant est dans un argument : %q", name, arg)
			}
		}
		if rendered := command.String(); strings.Contains(rendered, s3.AccessKey) || strings.Contains(rendered, s3.SecretKey) {
			t.Errorf("%s : la commande journalisée porte un identifiant : %s", name, rendered)
		}
		env := strings.Join(command.Env, "\n")
		if !strings.Contains(env, "AWS_ACCESS_KEY_ID="+s3.AccessKey) || !strings.Contains(env, "AWS_SECRET_ACCESS_KEY="+s3.SecretKey) {
			t.Errorf("%s : restic ne reçoit pas les identifiants par son environnement : %v", name, command.Env)
		}
		if !strings.Contains(env, "RESTIC_PASSWORD_FILE=/state/restic/external/x/repo-password") {
			t.Errorf("%s : le mot de passe du dépôt n'est pas un fichier", name)
		}
	}
	if location := forget.Args[1]; location != "s3:https://s3.example.test/kagu-bucket/kagu/vps-0a1b2c3d" {
		t.Errorf("adresse du dépôt %q", location)
	}
	for _, rendered := range []string{fmt.Sprint(s3), fmt.Sprintf("%+v", s3), fmt.Sprintf("%#v", s3)} {
		if strings.Contains(rendered, s3.AccessKey) || strings.Contains(rendered, s3.SecretKey) {
			t.Errorf("le dépôt imprimé rend un identifiant : %s", rendered)
		}
	}
}

// R-E3-5 : un dépôt S3 hors forme ne donne aucune commande : une adresse avec
// des identifiants, un http hors boucle locale, un chemin qui sort du préfixe.
func TestR_E3_5_AMalformedS3RepositoryYieldsNoCommand(t *testing.T) {
	good := S3Repository{
		Endpoint: "https://s3.example.test", Bucket: "kagu-bucket", Region: "eu-west-1", Path: "kagu/vps-0a1b2c3d",
		AccessKey: "AKIAWITNESS0T0906ACCESS", SecretKey: "secret-key-witness-77d2b3f01a9c4e55", // gitleaks:allow -- faux secrets de test
	}
	faults := map[string]func(*S3Repository){
		"identifiants dans l'adresse": func(r *S3Repository) { r.Endpoint = "https://user:pass@s3.example.test" },
		"http hors boucle locale":     func(r *S3Repository) { r.Endpoint = "http://s3.example.test" },
		"un chemin dans l'adresse":    func(r *S3Repository) { r.Endpoint = "https://s3.example.test/seau" },
		"chemin remontant":            func(r *S3Repository) { r.Path = "kagu/../autre" },
		"seau vide":                   func(r *S3Repository) { r.Bucket = "" },
		"clé d'accès avec espace":     func(r *S3Repository) { r.AccessKey = "AKIA WITNESS" },
		"clé secrète absente":         func(r *S3Repository) { r.SecretKey = "" },
	}
	if _, err := CheckRepository("/usr/bin/restic", S3Place(good), "/state/password"); err != nil {
		t.Fatalf("le dépôt de référence est refusé : %v", err)
	}
	for name, fault := range faults {
		broken := good
		fault(&broken)
		if _, err := CheckRepository("/usr/bin/restic", S3Place(broken), "/state/password"); err == nil {
			t.Errorf("%s : une commande est rendue", name)
		}
	}
	// Un dossier local et un dépôt S3 ensemble : refusé, rien ne choisit à la place.
	both := Place{Dir: "/srv/restic/vps", S3: &good}
	if _, err := CheckRepository("/usr/bin/restic", both, "/state/password"); err == nil {
		t.Error("un dossier et un dépôt S3 ensemble sont acceptés")
	}
	// La boucle locale admet http : le MinIO des essais.
	local := good
	local.Endpoint = "http://127.0.0.1:9000"
	if _, err := CheckRepository("/usr/bin/restic", S3Place(local), "/state/password"); err != nil {
		t.Errorf("http vers la boucle locale refusé : %v", err)
	}
}

// R-E3-1 : le chemin du dépôt d'une source est « <préfixe>/<nom de la machine>-
// <8 premiers caractères de son id> », calculé une fois par le serveur.
func TestR_E3_1_TheRepositoryPathOfASourceIsPrefixNameAndShortID(t *testing.T) {
	for _, tested := range []struct{ name, id, want string }{
		{"vps-paris-1", "854af0a0-5b59-43f4-8c40-055f89d08572", "kagu/vps-paris-1-854af0a0"},
		{"Mon VPS (prod) é", "00557dea-b3e2-4e01-bde3-537ddad8b3ef", "kagu/mon-vps-prod-e-00557dea"},
		{"???", "abcd", "kagu/machine-abcd"},
	} {
		got := repoPathOf("kagu", tested.name, tested.id)
		if got != tested.want || !agentwire.IsExternalRepoPath(got) {
			t.Errorf("%q : %q, attendu %q", tested.name, got, tested.want)
		}
	}
}

// R-E3-5 : une destination mal formée est refusée avant tout ordre, sans jamais
// recopier un identifiant dans le refus.
func TestR_E3_5_ADestinationDefinitionIsJudgedBeforeAnyOrder(t *testing.T) {
	good := DestinationDefinition{
		Name: "coffre", Endpoint: "https://s3.example.test", Bucket: "kagu-bucket", Region: "eu-west-1", Prefix: "kagu",
		Sources: []SourceCredentials{{MachineID: "m1", AccessKey: "AKIAWITNESS0T0906ACCESS", SecretKey: "secret-key-witness-77d2b3f01a9c4e55"}}, // gitleaks:allow -- faux secrets de test
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("la définition de référence est refusée : %v", err)
	}
	for name, fault := range map[string]struct {
		change func(*DestinationDefinition)
		want   error
	}{
		"nom vide":           {func(d *DestinationDefinition) { d.Name = "" }, ErrDestinationNameInvalid},
		"adresse en http":    {func(d *DestinationDefinition) { d.Endpoint = "http://s3.example.test" }, ErrDestinationEndpointInvalid},
		"seau en majuscules": {func(d *DestinationDefinition) { d.Bucket = "KAGU" }, ErrDestinationBucketInvalid},
		"région vide":        {func(d *DestinationDefinition) { d.Region = "" }, ErrDestinationRegionInvalid},
		"préfixe remontant":  {func(d *DestinationDefinition) { d.Prefix = "../kagu" }, ErrDestinationPrefixInvalid},
		"aucune source":      {func(d *DestinationDefinition) { d.Sources = nil }, ErrDestinationNoSource},
		"clé trop courte":    {func(d *DestinationDefinition) { d.Sources[0].AccessKey = "court" }, ErrDestinationCredential},
		"clé avec un espace": {func(d *DestinationDefinition) { d.Sources[0].SecretKey = "deux mots ici" }, ErrDestinationCredential},
		"machine deux fois":  {func(d *DestinationDefinition) { d.Sources = append(d.Sources, d.Sources[0]) }, ErrDestinationSourceTwice},
	} {
		broken := good
		broken.Sources = slices.Clone(good.Sources)
		fault.change(&broken)
		err := broken.Validate()
		if !errors.Is(err, fault.want) {
			t.Errorf("%s : %v, attendu %v", name, err, fault.want)
			continue
		}
		if strings.Contains(err.Error(), good.Sources[0].SecretKey) || strings.Contains(err.Error(), good.Sources[0].AccessKey) {
			t.Errorf("%s : le refus recopie un identifiant : %v", name, err)
		}
	}
	for _, rendered := range []string{fmt.Sprint(good.Sources[0]), fmt.Sprintf("%+v", good.Sources), fmt.Sprintf("%#v", good.Sources[0])} {
		if strings.Contains(rendered, good.Sources[0].SecretKey) {
			t.Errorf("les identifiants saisis s'impriment : %s", rendered)
		}
	}
}

// R-E3-10 : la pastille d'un service. Un service non géré ou sans données n'en
// a pas ; un environnement décoché dit « par choix » même s'il a déjà été
// sauvegardé ; sinon, tant qu'aucune sauvegarde n'a réussi : « sans sauvegarde ».
func TestR_E3_10_CoverageSaysWhyAServiceIsNotBackedUp(t *testing.T) {
	data := ServiceRef{ID: "s", Managed: true, Project: "app", EnvironmentBackup: true}
	for name, tested := range map[string]struct {
		service ServiceRef
		success bool
		want    string
	}{
		"sauvegardé":                    {data, true, CoverageNone},
		"jamais réussie":                {data, false, CoverageNoBackup},
		"non géré":                      {ServiceRef{ID: "s", Project: "app", EnvironmentBackup: true}, false, CoverageNone},
		"sans données":                  {ServiceRef{ID: "s", Managed: true, EnvironmentBackup: true}, false, CoverageNone},
		"environnement décoché":         {ServiceRef{ID: "s", Managed: true, Project: "app"}, false, CoverageEnvOff},
		"environnement décoché, réussi": {ServiceRef{ID: "s", Managed: true, Project: "app"}, true, CoverageEnvOff},
	} {
		if got := CoverageOf(tested.service, ServiceDocker{}, tested.success); got != tested.want {
			t.Errorf("%s : « %s », attendu « %s »", name, got, tested.want)
		}
	}
}

// R-E3-19 : vers une destination, ce qui retient la vérification est le droit de
// la SOURCE (restic.produce), jamais celui d'une cible : l'alerte dit la bonne
// ligne à coller.
func TestR_E3_19_AnExternalVerificationBlockedByTheRightNamesTheSource(t *testing.T) {
	for _, tested := range []struct {
		state agentpolicy.FitState
		want  string
	}{{agentpolicy.FitMissing, ReasonSourceRightMissing}, {agentpolicy.FitUnavailable, ReasonSourceRightUnavailable}} {
		verify := &VerifyView{State: StateSucceeded, SuccessAt: hoursAgo(24 * 20), IsStale: true, Right: agentpolicy.RightFit{State: tested.state}}
		findings := FindingsOf(Overview{Sources: []Source{serviceSource(withVerify(externalProtection(verify), verify))}}, now)
		i := slices.IndexFunc(findings, func(f Finding) bool { return f.Kind == FindingRestoreStale })
		if i < 0 || findings[i].Reason != tested.want {
			t.Errorf("droit %s : %+v, la raison attendue est %s", tested.state, findings, tested.want)
		}
	}
	// Une cible garde ses raisons d'aujourd'hui.
	verify := &VerifyView{State: StateSucceeded, SuccessAt: hoursAgo(24 * 20), IsStale: true, Right: agentpolicy.RightFit{State: agentpolicy.FitMissing}}
	findings := FindingsOf(Overview{Sources: []Source{serviceSource(resticProtectionOf("b1", hoursAgo(10), verify))}}, now)
	if i := slices.IndexFunc(findings, func(f Finding) bool { return f.Kind == FindingRestoreStale }); i < 0 || findings[i].Reason != ReasonVerifyRightMissing {
		t.Errorf("une cible : %+v", findings)
	}
}

func withVerify(protection Protection, verify *VerifyView) Protection {
	protection.Verify = verify
	return protection
}
