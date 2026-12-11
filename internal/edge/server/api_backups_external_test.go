package server

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les critères 2, 8, 19 et 20 d'E3 et R-E3-7 / R-E3-10, joués sur le banc
// serveur (`resticBench` : un faux agent par machine, dont on lit les ordres et
// dont on rapporte les issues). Le critère 1 (MinIO) est côté agent :
// internal/edge/agent/restic_external_minio_test.go.

// Faux secrets de la destination, saisis à la création.
const (
	externalAccessKey = "AKIAWITNESS0T0906ACCESS"             // gitleaks:allow -- faux secret de test
	externalSecretKey = "secret-key-witness-77d2b3f01a9c4e55" // gitleaks:allow -- faux secret de test
)

// externalBench : le banc de restic, avec un service GÉRÉ qui a des données
// (le plan d'office ne prend que ceux-là) rangé dans le projet « jiffy ».
type externalBench struct {
	*resticBench
	source *orderTap
	// Le principal du projet, où ranger les services déclarés ensuite.
	environmentID string
}

func newExternalBench(t *testing.T) *externalBench {
	t.Helper()
	return newExternalBenchWith(t, "observe")
}

// newExternalBenchWith : le même banc, la seconde machine aux droits donnés.
func newExternalBenchWith(t *testing.T, targetRights string) *externalBench {
	t.Helper()
	return newExternalBenchRights(t, "observe,restic.produce", targetRights)
}

// newExternalBenchRights : le même banc, chaque machine aux droits donnés.
func newExternalBenchRights(t *testing.T, sourceRights, targetRights string) *externalBench {
	t.Helper()
	bench := &externalBench{resticBench: newResticBench(t, sourceRights, targetRights)}
	project, err := bench.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "jiffy", Title: "Jiffy"})
	if err != nil {
		t.Fatal(err)
	}
	bench.environmentID = project.Environments[0].ID
	if _, err := bench.directory.MoveService(context.Background(), bench.serviceID, directory.Destination{EnvironmentID: bench.environmentID}); err != nil {
		t.Fatal(err)
	}
	bench.succeededDeploy(t, bench.serviceID)
	bench.source = tapOrders(t, bench.resticBench.source)
	return bench
}

// declareManaged déclare un second service géré, rangé dans le même
// environnement, qui a un dossier de données.
func (b *externalBench) declareManaged(t *testing.T, name string) string {
	t.Helper()
	request := nextcloudRequest(resticSourceID)
	request.Name, request.ComposeProject, request.Title, request.PublicURL = name, name, name, ""
	request.Units = []unitRequest{{Name: "app", Image: "ghost", Version: "5"}}
	definition := declaredServiceDefinition(request)
	definition.EnvironmentID = b.environmentID
	service, err := b.directory.CreateService(context.Background(), definition)
	if err != nil {
		t.Fatal(err)
	}
	b.succeededDeploy(t, service.ID)
	return service.ID
}

// destination est ce que la création d'une destination rend, une fois.
type externalDestination struct {
	ID          string
	RecoveryKey string
}

// createDestination crée une destination S3 par la route, pour la machine
// source du banc, avec les identifiants témoins.
func (b *externalBench) createDestination(t *testing.T) externalDestination {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
		"name": "coffre", "endpoint": "https://s3.example.org", "bucket": "kagu-bucket", "region": "eu-west-1",
		"sources": []map[string]string{{"machine_id": resticSourceID, "access_key": externalAccessKey, "secret_key": externalSecretKey}},
	})
	if got.Code != http.StatusCreated {
		t.Fatalf("créer la destination : %d %s", got.Code, got.Body.String())
	}
	var created externalDestinationCreatedJSON
	decodeAPI(t, got, &created)
	return externalDestination(created)
}

// testDestination joue « Tester » : la route, puis l'ordre de mise à
// disposition que la source reçoit, dont le test rapporte la réussite. Il rend
// l'ordre lu, secret ouvert comme l'agent l'ouvre.
func (b *externalBench) testDestination(t *testing.T, destination externalDestination) agentwire.OrderBody {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{})
	if got.Code != http.StatusNoContent {
		t.Fatalf("tester la destination : %d %s", got.Code, got.Body.String())
	}
	order := b.source.next(t, agentwire.KindResticExternalProvision)
	b.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded})
	// Puis l'objet témoin (T09-07) : une seule source, pas de voisin.
	witness := b.source.next(t, agentwire.KindResticExternalWitness)
	b.reportRun(t, reportedResult(t, witness.RunID, "witness", agentwire.WitnessVersionProtected))
	return order
}

// night joue la nuit du serveur sans bloquer le test : elle attend la fin de
// chaque ordre, que le test rapporte. Le test attend sa fin avec le rendu.
func (b *externalBench) night(t *testing.T) func() {
	t.Helper()
	passed := make(chan struct{})
	go func() {
		b.restic.RunIfDue(context.Background())
		close(passed)
	}()
	return func() {
		t.Helper()
		select {
		case <-passed:
		case <-time.After(30 * time.Second):
			t.Fatal("la nuit n'a pas fini")
		}
	}
}

// succeed rapporte la réussite de l'ordre de sauvegarde donné.
func (b *externalBench) succeed(t *testing.T, order agentwire.OrderBody) {
	t.Helper()
	b.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded, Restic: &agentwire.ResticRunReport{
		Path: agentwire.ResticPathDirect, Reason: agentwire.ResticReachable, SnapshotID: strings.Repeat("a", 64), BytesAdded: 1,
	}})
}

// verified joue la vérification que la nuit lance sur un dépôt jamais vérifié :
// l'ordre part à la source, qui rapporte ses comptes.
func (b *externalBench) verified(t *testing.T) {
	t.Helper()
	verify := b.source.next(t, agentwire.KindResticVerify)
	b.reportRun(t, agentwire.ActionResult{RunID: verify.RunID, State: agentwire.ActionSucceeded, Verify: &agentwire.ResticVerifyReport{Snapshots: 1, Files: 1, Bytes: 1}})
}

// tile rend la pastille de sauvegarde que l'aperçu porte pour le service
// (« service.no_backup », « backup.env_off », ou « »), telle que l'API la rend.
func (b *externalBench) tile(t *testing.T, serviceID string) string {
	t.Helper()
	for _, source := range b.overview(t).Sources {
		if source.ServiceID != nil && *source.ServiceID == serviceID {
			switch source.Coverage {
			case "no_backup":
				return "service.no_backup"
			case "env_off":
				return "backup.env_off"
			}
			return ""
		}
	}
	t.Fatalf("le service %s n'est pas dans l'aperçu", serviceID)
	return ""
}

func (b *externalBench) setExcluded(t *testing.T, destination externalDestination, serviceID string, excluded bool) {
	t.Helper()
	method := http.MethodDelete
	if excluded {
		method = http.MethodPut
	}
	if got := callAPI(b.Server, method, "/api/backups/external-destinations/"+destination.ID+"/exclusions/"+serviceID, struct{}{}); got.Code != http.StatusNoContent {
		t.Fatalf("plan du service : %d %s", got.Code, got.Body.String())
	}
}

func (b *externalBench) setEnvironmentBackup(t *testing.T, on bool) {
	t.Helper()
	if got := callAPI(b.Server, http.MethodPut, "/api/environments/"+b.environmentID+"/backup", map[string]bool{"backup": on}); got.Code != http.StatusNoContent {
		t.Fatalf("case de l'environnement : %d %s", got.Code, got.Body.String())
	}
}

// advance avance l'horloge du serveur (restic, alertes) : « une semaine
// après ».
func (b *resticBench) advance(by time.Duration) {
	at := testNow.Add(by)
	b.restic.SetClock(func() time.Time { return at })
	b.alerts.SetClock(func() time.Time { return at })
}

// decodeShownKey lit la clé de secours montrée : base64url, 32 octets (256
// bits), sinon nil.
func decodeShownKey(shown string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(shown))
	if err != nil || len(raw) != 32 {
		return nil
	}
	return raw
}

// derivedPassword : le mot de passe d'un dépôt (R-E3-4), que le test recalcule
// seul.
func derivedPassword(t *testing.T, recovery []byte, label string) string {
	t.Helper()
	derived, err := hkdf.Key(sha256.New, recovery, nil, label, 32)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(derived)
}

// R-E3-4, R-E3-5, critère 2 : le scénario complet, puis la recherche de la
// clé de secours, des identifiants et des mots de passe dérivés dans toute la
// base, l'audit, les paramètres d'ordre, l'API et le journal : zéro. Ils ne
// sont que dans le secret scellé de l'ordre de la source.
func TestR_E3_5_NothingSensibleIsFoundAnywhereAfterTheScenario(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	provision := bench.testDestination(t, destination)

	recovery := decodeShownKey(destination.RecoveryKey)
	if recovery == nil {
		t.Fatalf("la clé de secours montrée n'est pas de 256 bits en base64url : %q", destination.RecoveryKey)
	}
	password := derivedPassword(t, recovery, "kagu/restic/"+resticSourceID)

	// Les identifiants et le mot de passe dérivé voyagent dans le secret de
	// l'ordre, jamais dans ses paramètres.
	var secret agentwire.ResticExternalProvisionSecret
	if err := json.Unmarshal(provision.Secret, &secret); err != nil {
		t.Fatalf("le secret de l'ordre ne se lit pas : %v", err)
	}
	if secret.AccessKey != externalAccessKey || secret.SecretKey != externalSecretKey {
		t.Error("le secret ne porte pas les identifiants saisis")
	}
	if secret.RepoPassword != password {
		t.Error("le mot de passe du dépôt n'est pas HKDF(clé de secours, « <produit>/restic/<id machine> »)")
	}
	witnesses := map[string]string{
		"clé de secours": destination.RecoveryKey, "clé de secours (octets)": hex.EncodeToString(recovery),
		"identifiant": externalAccessKey, "clé secrète": externalSecretKey, "mot de passe dérivé": password,
	}
	for name, witness := range witnesses {
		if strings.Contains(string(provision.Params), witness) {
			t.Errorf("les paramètres de l'ordre portent %s", name)
		}
	}

	places := map[string]string{
		"journal": bench.logs.String(), "base": testkit.DumpDatabase(t, bench.state.Name()),
		"flux de la source": bench.source.streamText(),
	}
	for _, path := range []string{"/api/backups/overview", "/api/backups/runs", "/api/actions", "/api/audit?limit=500", "/api/machines/" + resticSourceID} {
		places[path] = callAPI(bench.Server, http.MethodGet, path, nil).Body.String()
	}
	for place, content := range places {
		for name, witness := range witnesses {
			if strings.Contains(content, witness) {
				t.Errorf("%s est en clair dans %s", name, place)
			}
		}
	}
	// Piège 2 : aucune route ne rend la clé de secours une seconde fois, ni à
	// l'opérateur ni à un jeton.
	bearer := bench.issueAPIToken(t, "mcp-maison")
	for _, path := range []string{"/api/backups/overview", "/api/backups/external-destinations/" + destination.ID + "/delete-plan"} {
		if body := callBearer(bench.Server, path, bearer).Body.String(); strings.Contains(body, destination.RecoveryKey) || strings.Contains(body, externalSecretKey) {
			t.Errorf("un jeton lit un secret par %s", path)
		}
	}
	if got := callAPI(bench.Server, http.MethodGet, "/api/backups/external-destinations/"+destination.ID, nil); got.Code == http.StatusOK {
		t.Errorf("une route rend la destination par son identifiant : %s", got.Body.String())
	}
}

// R-E3-5 : ce qui touche la sécurité se refuse : un jeton n'a aucune route vers
// la création, le test, la suppression, ni la case d'un environnement ; une
// adresse qui porterait des identifiants ou du texte clair est refusée ;
// supprimer demande le nom.
func TestR_E3_5_ADestinationIsNeverReachedByATokenAndRefusesWhatIsNotAnAddress(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	bearer := bench.issueAPIToken(t, "mcp-maison")
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/backups/external-destinations"},
		{http.MethodPost, "/api/backups/external-destinations/" + destination.ID + "/actions/test"},
		{http.MethodGet, "/api/backups/external-destinations/" + destination.ID + "/delete-plan"},
		{http.MethodDelete, "/api/backups/external-destinations/" + destination.ID},
		{http.MethodPut, "/api/backups/external-destinations/" + destination.ID + "/exclusions/" + bench.serviceID},
		{http.MethodPut, "/api/environments/" + bench.environmentID + "/backup"},
	} {
		if got := callBearerBody(bench.Server, route.method, route.path, bearer, `{}`); got.Code != http.StatusForbidden {
			t.Errorf("%s %s avec un jeton : %d, il faut 403", route.method, route.path, got.Code)
		}
	}
	for name, endpoint := range map[string]string{
		"identifiants dans l'adresse": "https://" + externalAccessKey + ":" + externalSecretKey + "@s3.example.org",
		"http hors boucle locale":     "http://s3.example.org",
		"un chemin":                   "https://s3.example.org/seau",
	} {
		got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
			"name": "autre", "endpoint": endpoint, "bucket": "kagu-bucket", "region": "eu-west-1",
			"sources": []map[string]string{{"machine_id": resticSourceID, "access_key": externalAccessKey, "secret_key": externalSecretKey}},
		})
		if got.Code != http.StatusUnprocessableEntity || strings.Contains(got.Body.String(), externalSecretKey) {
			t.Errorf("%s : %d %s", name, got.Code, got.Body.String())
		}
	}
	if got := callAPI(bench.Server, http.MethodDelete, "/api/backups/external-destinations/"+destination.ID, map[string]string{"confirm_name": "autre"}); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("supprimer sans retaper le nom : %d", got.Code)
	}
	if got := callAPI(bench.Server, http.MethodDelete, "/api/backups/external-destinations/"+destination.ID, map[string]string{"confirm_name": "coffre"}); got.Code != http.StatusNoContent {
		t.Errorf("supprimer en retapant le nom : %d %s", got.Code, got.Body.String())
	}
	if got := testkit.DumpDatabase(t, bench.state.Name()); strings.Contains(got, "restic_backups") && strings.Contains(got, externalSecretKey) {
		t.Error("une identifiant reste en base après la suppression")
	}
}

// R-SAUV-1, critère 8 : une destination existe ; un service géré déclaré
// ENSUITE entre dans le plan sans geste ; sorti du plan, plus rien la nuit
// suivante et la tuile dit « sans sauvegarde » (service.no_backup) ; remis dans
// le plan, il repart.
func TestR_SAUV_1_AServiceDeclaredAfterTheDestinationEntersThePlanByItself(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	bench.testDestination(t, destination)
	later := bench.declareManaged(t, "ghost")

	passed := bench.night(t)
	targets := map[string]bool{}
	for range 2 {
		order := bench.source.next(t, agentwire.KindResticBackup)
		targets[string(order.Params)] = true
		bench.succeed(t, order)
	}
	retain := bench.source.next(t, agentwire.KindResticRetain)
	bench.reportRun(t, agentwire.ActionResult{RunID: retain.RunID, State: agentwire.ActionSucceeded})
	bench.verified(t)
	passed()
	if len(targets) != 2 {
		t.Fatalf("les deux services du plan ne sont pas sauvegardés : %v", targets)
	}
	for params := range targets {
		if !strings.Contains(params, `"target":"external:`+destination.ID+`"`) {
			t.Errorf("une sauvegarde d'office ne vise pas external:%s : %s", destination.ID, params)
		}
	}
	if got := bench.tile(t, later); got != "" {
		t.Errorf("le service déclaré après la destination, sauvegardé, porte « %s »", got)
	}

	bench.setExcluded(t, destination, later, true)
	if got := bench.tile(t, later); got != "service.no_backup" {
		t.Errorf("un service sorti du plan porte « %s », il faut service.no_backup", got)
	}
	bench.advance(24 * time.Hour)
	passed = bench.night(t)
	order := bench.source.next(t, agentwire.KindResticBackup)
	if strings.Contains(string(order.Params), "ghost") {
		t.Error("un service sorti du plan est sauvegardé la nuit suivante")
	}
	bench.succeed(t, order)
	retain = bench.source.next(t, agentwire.KindResticRetain)
	bench.reportRun(t, agentwire.ActionResult{RunID: retain.RunID, State: agentwire.ActionSucceeded})
	passed()

	bench.setExcluded(t, destination, later, false)
	if got := bench.tile(t, later); got != "service.no_backup" {
		t.Errorf("remis dans le plan mais jamais sauvegardé : « %s »", got)
	}
}

// R-E3-10 : sans destination, un service géré qui a des données le dit sur sa
// tuile.
func TestR_E3_10_AManagedServiceWithDataAndNoBackupSaysSo(t *testing.T) {
	bench := newExternalBench(t)
	if got := bench.tile(t, bench.serviceID); got != "service.no_backup" {
		t.Errorf("sans destination, la tuile porte « %s », il faut service.no_backup", got)
	}
}

// R-E3-18, R-SAUV-1, critère 19 : décocher l'environnement sort ses services
// du plan ; aucun instantané la nuit suivante ; la tuile dit « non sauvegardé,
// par choix » (backup.env_off) et AUCUNE alerte de sauvegarde ne s'ouvre ;
// recocher les remet.
func TestR_E3_18_AnEnvironmentSwitchedOffLeavesThePlanWithoutAnAlert(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	bench.testDestination(t, destination)

	bench.setEnvironmentBackup(t, false)
	bench.advance(24 * time.Hour)
	passed := bench.night(t)
	bench.verified(t)
	passed()
	bench.source.none(t, "un environnement décoché : aucun ordre de sauvegarde la nuit suivante")
	if got := bench.tile(t, bench.serviceID); got != "backup.env_off" {
		t.Errorf("la tuile porte « %s », il faut backup.env_off (et non service.no_backup : c'est un choix)", got)
	}
	bench.restic.Supervise(t.Context())
	body := callAPI(bench.Server, http.MethodGet, "/api/alerts?status=open", nil).Body.String()
	for _, kind := range []string{"backup_stale", "backup_failed", "source_unprotected"} {
		if strings.Contains(body, kind) {
			t.Errorf("un environnement décoché ouvre une alerte %s : %s", kind, body)
		}
	}

	bench.setEnvironmentBackup(t, true)
	bench.advance(48 * time.Hour)
	passed = bench.night(t)
	order := bench.source.next(t, agentwire.KindResticBackup)
	bench.succeed(t, order)
	retain := bench.source.next(t, agentwire.KindResticRetain)
	bench.reportRun(t, agentwire.ActionResult{RunID: retain.RunID, State: agentwire.ActionSucceeded})
	passed()
}

// R-E3-19, R-SAUV-10, critère 20 : une semaine après, la SOURCE vérifie son
// dépôt (restic.verify envoyé à la source, au droit restic.produce, aucune
// cible) et la page le dit ; sans vérification réussie, alerte d'attention à
// 14 jours, de danger à 30 (Q-T09-06-1).
func TestR_E3_19_TheSourceVerifiesItsOwnRepositoryEveryWeekAndTheAlertHasTwoBounds(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	bench.testDestination(t, destination)

	bench.advance(7*24*time.Hour + time.Hour)
	passed := bench.night(t)
	var verify agentwire.OrderBody
	for range 4 {
		var order agentwire.OrderBody
		select {
		case order = <-bench.source.orders:
		case <-time.After(30 * time.Second):
			t.Fatal("aucun ordre poussé à la source")
		}
		if order.Kind == agentwire.KindResticVerify {
			verify = order
			break
		}
		bench.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded})
	}
	if verify.Kind != agentwire.KindResticVerify {
		t.Fatal("une semaine après, la source n'a reçu aucun restic.verify")
	}
	if !strings.Contains(string(verify.Params), "external:"+destination.ID) || len(verify.Secret) != 0 {
		t.Errorf("restic.verify doit viser external:%s et ne porter aucun secret (l'agent a les siens) : %s / %d octets de secret", destination.ID, verify.Params, len(verify.Secret))
	}
	bench.reportRun(t, agentwire.ActionResult{RunID: verify.RunID, State: agentwire.ActionSucceeded, Verify: &agentwire.ResticVerifyReport{Snapshots: 1, Files: 2, Bytes: 10}})
	passed()
	if at := bench.verifiedAt(t, destination); at.IsZero() {
		t.Fatal("la page ne dit pas « vérifiée » après la réussite")
	}

	// Plus de vérification réussie : 15 jours après, attention ; 31 jours,
	// danger. L'objet de l'alerte est le dépôt de la source.
	for _, tested := range []struct {
		after  time.Duration
		danger bool
	}{{7*24*time.Hour + 15*24*time.Hour, false}, {7*24*time.Hour + 31*24*time.Hour, true}} {
		bench.advance(tested.after)
		bench.restic.Supervise(t.Context())
		body := callAPI(bench.Server, http.MethodGet, "/api/alerts?status=open", nil).Body.String()
		if !strings.Contains(body, "restore_test_stale") {
			t.Fatalf("après %v sans vérification réussie : pas d'alerte restore_test_stale : %s", tested.after, body)
		}
		if severity := severityOf(t, body, "restore_test_stale"); (severity == "danger") != tested.danger {
			t.Errorf("après %v : la gravité est « %s », danger attendu : %v", tested.after, severity, tested.danger)
		}
		if !strings.Contains(body, "external:"+destination.ID) {
			t.Errorf("l'objet de l'alerte ne nomme pas le dépôt externe : %s", body)
		}
	}
}

// severityOf rend la gravité de l'alerte ouverte d'un type, dans la liste que
// l'API rend ; vide s'il n'y en a pas.
func severityOf(t *testing.T, body, kind string) string {
	t.Helper()
	var listed struct {
		Alerts []struct {
			Kind     string `json:"kind"`
			Severity string `json:"severity"`
		} `json:"alerts"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatal(err)
	}
	for _, alert := range listed.Alerts {
		if alert.Kind == kind {
			return alert.Severity
		}
	}
	return ""
}

// verifiedAt rend le moment de la dernière vérification réussie du dépôt de la
// destination, tel que la page Sauvegardes le dit (zéro : jamais).
func (b *externalBench) verifiedAt(t *testing.T, destination externalDestination) time.Time {
	t.Helper()
	for _, listed := range b.overview(t).Destinations {
		if listed.ID == destination.ID && len(listed.Sources) == 1 && listed.Sources[0].Verify.SuccessAt != nil {
			return *listed.Sources[0].Verify.SuccessAt
		}
	}
	return time.Time{}
}

// R-E3-7 : un échec de la sauvegarde d'un service vers la destination ouvre
// backup_failed ; la réussite suivante la reprend.
func TestR_E3_7_AFailedExternalBackupOpensBackupFailed(t *testing.T) {
	bench := newExternalBench(t)
	destination := bench.createDestination(t)
	bench.testDestination(t, destination)

	passed := bench.night(t)
	order := bench.source.next(t, agentwire.KindResticBackup)
	bench.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonResticFailed})
	// La nuit vérifie ensuite le dépôt, jamais vérifié.
	bench.verified(t)
	passed()
	bench.restic.Supervise(t.Context())
	if body := callAPI(bench.Server, http.MethodGet, "/api/alerts?status=open", nil).Body.String(); !strings.Contains(body, "backup_failed") {
		t.Fatalf("un échec de sauvegarde n'ouvre pas backup_failed : %s", body)
	}
}

// R-E3-4 : la clé de secours se rend dans la seule réponse de la création, qui
// ne se met en cache nulle part ; un refus (un nom pris) n'en rend aucune, et
// la destination déjà là garde la sienne.
func TestR_E3_4_TheRecoveryKeyIsInTheCreationAnswerAloneAndNeverCached(t *testing.T) {
	bench := newExternalBench(t)
	body := map[string]any{
		"name": "coffre", "endpoint": "https://s3.example.org", "bucket": "kagu-bucket", "region": "eu-west-1",
		"sources": []map[string]string{{"machine_id": resticSourceID, "access_key": externalAccessKey, "secret_key": externalSecretKey}},
	}
	created := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", body)
	if created.Code != http.StatusCreated || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("création : %d, Cache-Control %q", created.Code, created.Header().Get("Cache-Control"))
	}
	var shown externalDestinationCreatedJSON
	decodeAPI(t, created, &shown)
	if decodeShownKey(shown.RecoveryKey) == nil {
		t.Fatalf("la clé montrée n'est pas de 256 bits : %q", shown.RecoveryKey)
	}
	again := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", body)
	if again.Code != http.StatusConflict || strings.Contains(again.Body.String(), shown.RecoveryKey) || strings.Contains(again.Body.String(), "recovery_key") {
		t.Errorf("un nom pris : %d %s", again.Code, again.Body.String())
	}
	if got := testkit.DumpDatabase(t, bench.state.Name()); strings.Contains(got, shown.RecoveryKey) {
		t.Error("la clé de secours est en clair en base")
	}
}

// notingSender joue l'agent le plus prompt : au moment où le run est écrit
// (Locked), la ligne que son rapport cherche doit déjà porter ce run. Un ordre
// qui part sans Locked, ou que Locked ne note pas, laisse la fenêtre ouverte :
// un rapport reçu avant la note serait jeté.
type notingSender struct {
	restic.Sender
	bench *externalBench
	mu    sync.Mutex
	noted map[agentwire.Kind]bool
}

func (n *notingSender) SendForService(ctx context.Context, order action.ServiceOrder) (action.Run, error) {
	locked := order.Locked
	order.Locked = func(ctx context.Context, run action.Run) {
		if locked != nil {
			locked(ctx, run)
		}
		found := n.carriesRun(ctx, order.MachineID, run.ID)
		n.mu.Lock()
		defer n.mu.Unlock()
		n.noted[order.Kind] = found
	}
	return n.Sender.SendForService(ctx, order)
}

// carriesRun dit si une ligne que RecordResults lit porte déjà le run.
func (n *notingSender) carriesRun(ctx context.Context, machineID, runID string) bool {
	db := n.bench.db
	if _, err := db.FindResticBackupByRun(ctx, machineID, runID); err == nil {
		return true
	}
	if _, err := db.FindExternalSourceByProvisionRun(ctx, machineID, runID); err == nil {
		return true
	}
	if _, err := db.FindExternalSourceByVerifyRun(ctx, machineID, runID); err == nil {
		return true
	}
	_, err := db.FindExternalSourceByProbeRun(ctx, restic.TestProbeWitness, machineID, runID)
	return err == nil
}

// R-SAUV-x : chaque ordre dont le rapport se rattache par son run (mise à
// disposition, objet témoin, sauvegarde de la nuit, vérification) est noté
// avant de partir. Le banc ne fait plus attendre la note.
func TestR_SAUV_x_EveryReportedOrderIsNotedBeforeItLeaves(t *testing.T) {
	bench := newExternalBench(t)
	sender := &notingSender{Sender: bench.actions, bench: bench, noted: map[agentwire.Kind]bool{}}
	bench.restic.SetSender(sender)
	destination := bench.createDestination(t)
	bench.testDestination(t, destination)
	passed := bench.night(t)
	bench.succeed(t, bench.source.next(t, agentwire.KindResticBackup))
	retain := bench.source.next(t, agentwire.KindResticRetain)
	bench.reportRun(t, agentwire.ActionResult{RunID: retain.RunID, State: agentwire.ActionSucceeded})
	bench.verified(t)
	passed()

	sender.mu.Lock()
	defer sender.mu.Unlock()
	for _, kind := range []agentwire.Kind{
		agentwire.KindResticExternalProvision, agentwire.KindResticExternalWitness, agentwire.KindResticBackup, agentwire.KindResticVerify,
	} {
		if !sender.noted[kind] {
			t.Errorf("%s leaves before its row carries the run", kind)
		}
	}
}
