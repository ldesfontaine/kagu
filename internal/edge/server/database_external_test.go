package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/backup"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La nuit de la base vers la destination externe (T09-09, ARB-69), jouée sur
// le banc serveur avec l'agent de la MACHINE KAGU (LocalID) comme faux agent.

// readyDatabase pose ce qu'il faut pour que la nuit envoie la base à cette
// destination : la clé des sauvegardes et le plan « database » (son archive est
// celle qui part). La case « base » de la destination est cochée d'avance.
func readyDatabase(t *testing.T, bench *externalBench) {
	t.Helper()
	if err := bench.state.WriteFile(brand.SecretKeyFile, []byte("une clé de test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := callAPI(bench.Server, http.MethodPost, "/api/backups/keyring", map[string]any{"passphrase": backupPassphrase}); got.Code != http.StatusCreated {
		t.Fatalf("keyring : %d %s", got.Code, got.Body.String())
	}
	created := callAPI(bench.Server, http.MethodPost, "/api/backups/destinations", map[string]any{"name": "store-1", "machine_id": machine.LocalID, "path": brand.AgentDatabaseBackupsDir})
	if created.Code != http.StatusCreated {
		t.Fatalf("destination de l'archive : %d %s", created.Code, created.Body.String())
	}
	var destination backupDestinationJSON
	decodeAPI(t, created, &destination)
	if got := callAPI(bench.Server, http.MethodPut, "/api/backups/plans/database", map[string]any{"source_kind": "database", "destination_id": destination.ID, "keep": 14}); got.Code != http.StatusOK {
		t.Fatalf("plan : %d %s", got.Code, got.Body.String())
	}
}

// uncheckDatabase décoche la base pour la destination, comme la page.
func uncheckDatabase(t *testing.T, bench *externalBench, destination externalDestination) {
	t.Helper()
	got := callAPI(bench.Server, http.MethodPut, "/api/backups/external-destinations/"+destination.ID+"/database", map[string]any{"included": false})
	if got.Code != http.StatusNoContent {
		t.Fatalf("décocher la base : %d %s", got.Code, got.Body.String())
	}
}

// localRights : les droits que la machine Kagu porte sous ce jeu, plus
// backup.receive sur le dossier des archives et restic.database, posés par
// `setup` quel que soit le jeu (R-SAUV-2). Le jeu est celui de l'agentpolicy, pas une chaîne recopiée.
func localRights(set agentpolicy.Set) string {
	rights := append(set.Rights(agentpolicy.SetHost{ServicesRoot: "/srv/workspace"}),
		agentpolicy.Capability{Name: agentpolicy.CapabilityBackupReceive, Paths: []string{brand.AgentDatabaseBackupsDir}},
		agentpolicy.Capability{Name: agentpolicy.CapabilityResticDatabase})
	return agentpolicy.FormatCapabilities(rights)
}

// newDatabaseBench : un serveur, l'agent de la machine Kagu connecté avec ces
// droits, et un robinet sur son flux. Aucun service, aucune autre machine : la
// nuit n'a que la base à faire.
func newDatabaseBench(t *testing.T, rights string) *externalBench {
	t.Helper()
	server := newTestServer(t)
	local, err := server.machines.Get(context.Background(), machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := server.machines.Connect(context.Background(), local.Machine, "192.0.2.10", "v0.2.0", rights, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	storetest.AnnounceKinds(t, server.machines, local.Machine.Agent.ID)
	bench := &externalBench{resticBench: &resticBench{testServer: server, source: session}}
	bench.source = tapOrders(t, session)
	return bench
}

// createLocalDestination crée la destination externe de la machine Kagu (ses
// identifiants, bornés à son préfixe) et joue « Tester ».
func (b *externalBench) createLocalDestination(t *testing.T) externalDestination {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
		"name": "coffre", "endpoint": "https://s3.example.org", "bucket": "kagu-bucket", "region": "eu-west-1",
		"sources": []map[string]string{{"machine_id": machine.LocalID, "access_key": externalAccessKey, "secret_key": externalSecretKey}},
	})
	if got.Code != http.StatusCreated {
		t.Fatalf("créer la destination : %d %s", got.Code, got.Body.String())
	}
	var created externalDestinationCreatedJSON
	decodeAPI(t, got, &created)
	destination := externalDestination(created)
	b.testDestination(t, destination)
	return destination
}

// databaseNight joue ce que font les deux boucles du serveur à 3 h, ensemble :
// celle de la base (backup.Watch) et celle de restic (restic.Watch). Les deux
// partent à la même heure (T09-02) : c'est le piège du ticket. Le test attend
// la fin avec le rendu.
func (b *externalBench) databaseNight(t *testing.T) (passed <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		var loops sync.WaitGroup
		for _, run := range []func(context.Context){b.backups.RunIfDue, b.restic.RunIfDue} {
			loops.Add(1)
			go func() {
				defer loops.Done()
				run(context.Background())
			}()
		}
		loops.Wait()
		close(done)
	}()
	return done
}

// settleNight répond aux ordres qui suivent la sauvegarde (rétention,
// vérification) jusqu'à la fin de la nuit, et rend les genres qu'elle a vus.
func (b *externalBench) settleNight(t *testing.T, passed <-chan struct{}) (seen []agentwire.Kind) {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case <-passed:
			return seen
		case order := <-b.source.orders:
			seen = append(seen, order.Kind)
			if order.Kind == agentwire.KindResticVerify {
				b.sourceNoted(t, order, verifyRun)
				b.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded, Verify: &agentwire.ResticVerifyReport{Snapshots: 1, Files: 1, Bytes: 1}})
				continue
			}
			b.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionSucceeded})
		case <-timeout:
			t.Fatal("la nuit n'a pas fini")
		}
	}
}

// receiveOf lit l'ordre backup.receive de la nuit et ses paramètres, puis
// l'élagage du dossier qui le suit dans le même envoi (backup.prune), auquel
// l'agent répond tout de suite.
func (b *externalBench) receiveOf(t *testing.T) (agentwire.OrderBody, agentwire.BackupReceiveParams) {
	t.Helper()
	order := b.source.next(t, agentwire.KindBackupReceive)
	var params agentwire.BackupReceiveParams
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatalf("paramètres de backup.receive : %v", err)
	}
	prune := b.source.next(t, agentwire.KindBackupPrune)
	b.reportRun(t, agentwire.ActionResult{RunID: prune.RunID, State: agentwire.ActionSucceeded})
	return order, params
}

// folderBackupOf lit l'ordre restic.backup du dossier des archives.
func (b *externalBench) folderBackupOf(t *testing.T, destination externalDestination) agentwire.OrderBody {
	t.Helper()
	order := b.source.next(t, agentwire.KindResticBackup)
	var params agentwire.ResticBackupParams
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatalf("paramètres de restic.backup : %v", err)
	}
	if params.Scope != agentwire.ResticScopeDatabase || params.Target != agentwire.ExternalRepoFor(destination.ID) {
		t.Fatalf("restic.backup de la base : portée %q, dépôt %q", params.Scope, params.Target)
	}
	if params.Service != "" || len(params.Volumes) > 0 || len(params.Databases) > 0 || strings.Contains(string(order.Params), brand.AgentDatabaseBackupsDir) {
		t.Errorf("le serveur dirige ce que l'agent sauvegarde : %s", order.Params)
	}
	return order
}

func (b *externalBench) openAlertKinds(t *testing.T) string {
	t.Helper()
	b.restic.Supervise(context.Background())
	return callAPI(b.Server, http.MethodGet, "/api/alerts?status=open", nil).Body.String()
}

// Le banc lui-même tient : l'agent de la machine Kagu se connecte avec le jeu
// donné et le robinet voit ses ordres.
func TestR_SAUV_2_TheLocalAgentBenchConnects(t *testing.T) {
	for _, set := range []agentpolicy.Set{agentpolicy.SetObserve, agentpolicy.SetManage} {
		bench := newDatabaseBench(t, localRights(set))
		local, err := bench.machines.Get(context.Background(), machine.LocalID)
		if err != nil || !local.Online {
			t.Fatalf("%s : la machine Kagu n'est pas en ligne : %+v %v", set, local.Online, err)
		}
		if fit := local.Agent.Fit(agentpolicy.CapabilityBackupReceive, brand.AgentDatabaseBackupsDir, time.Now()); fit.State != agentpolicy.FitOK {
			t.Errorf("%s : backup.receive n'est pas tenu sur le dossier des archives : %v", set, fit.State)
		}
	}
}

// R-SAUV-2, critère 11, critère 1 (partie base) : sur la machine Kagu en
// « Observer » comme en « Gérer », la nuit envoie la base : l'archive part à
// l'agent LOCAL dans son dossier fixe, puis le dossier part vers la
// destination externe. Le jeu ne change rien : backup.receive est posé par setup
// quel que soit le jeu.
// « Observer » ne porte pas restic.produce : la base part par restic.database
// seul (ARB-69).
func TestR_SAUV_2_TheNightSendsTheDatabaseOnObserveAndOnManage(t *testing.T) {
	for name, set := range map[string]agentpolicy.Set{"observe": agentpolicy.SetObserve, "manage": agentpolicy.SetManage} {
		t.Run(name, func(t *testing.T) {
			bench := newDatabaseBench(t, localRights(set))
			destination := bench.createLocalDestination(t)
			readyDatabase(t, bench)

			passed := bench.databaseNight(t)
			receive, params := bench.receiveOf(t)
			if params.Path != brand.AgentDatabaseBackupsDir || params.Archive != agentwire.ArchiveDatabase {
				t.Errorf("backup.receive : dossier %q, type d'archive %q", params.Path, params.Archive)
			}
			named := false
			for _, file := range params.Files {
				named = named || agentwire.IsBackupFileOf(file.Name, agentwire.BackupFilePrefix(agentwire.DatabaseSubject, ""))
				if strings.Contains(file.Name, brand.ServerKeyFile) {
					t.Errorf("le colis porte %s", file.Name)
				}
			}
			if !named {
				t.Errorf("le colis ne porte pas l'archive de la base : %+v", params.Files)
			}
			bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})

			bench.succeed(t, bench.folderBackupOf(t, destination))
			bench.settleNight(t, passed)
		})
	}
}

// Piège du ticket (dérivé de T09-02) : la base et restic partent à la même
// heure ; restic.backup du dossier attend la FIN de backup.receive, sinon il
// envoie le dossier sans l'archive de la nuit. Tant que l'agent n'a pas
// rapporté la réception, aucun restic.backup ne part pour le dossier.
func TestR_SAUV_2_TheFolderIsBackedUpOnlyOnceTheArchiveHasArrived(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
	destination := bench.createLocalDestination(t)
	readyDatabase(t, bench)

	passed := bench.databaseNight(t)
	receive, _ := bench.receiveOf(t)
	bench.source.none(t, "avant la fin de backup.receive")
	bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})
	bench.succeed(t, bench.folderBackupOf(t, destination))
	bench.settleNight(t, passed)
}

// R-E3-7, R-E3-17 : une réception refusée par l'agent (le nom est déjà là,
// l'archive dépasse le plafond du type, le disque est plein) ouvre
// backup_failed, une seule fois, et restic ne part pas : l'archive échouée
// arrête la chaîne (échec fermé). Ce sont les trois refus de l'agent déjà durci
// (TU-17, TU-17b).
func TestR_E3_7_ARefusedReceiveOpensOneBackupFailedAndResticDoesNotStart(t *testing.T) {
	for _, reason := range []string{agentwire.ReasonPathExists, agentwire.ReasonArchiveTooLarge, agentwire.ReasonDiskFull} {
		t.Run(reason, func(t *testing.T) {
			bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
			bench.createLocalDestination(t)
			readyDatabase(t, bench)

			passed := bench.databaseNight(t)
			receive, _ := bench.receiveOf(t)
			bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionFailed, Reason: reason})
			waittest.Until(t, "backup_failed to open after "+reason, func() bool {
				return strings.Contains(bench.openAlertKinds(t), "backup_failed")
			})
			// La nuit finie, aucun restic.backup n'est parti : le dossier d'hier est
			// déjà dans l'instantané d'hier.
			if seen := bench.settleNight(t, passed); slices.Contains(seen, agentwire.KindResticBackup) {
				t.Errorf("restic.backup est parti après une archive échouée : %v", seen)
			}
			if got := strings.Count(bench.openAlertKinds(t), "backup_failed"); got != 1 {
				t.Errorf("%d alertes backup_failed, il en faut une", got)
			}
			// La nuit est passée : une tentative refusée ne se rejoue pas à la
			// boucle suivante.
			again := bench.databaseNight(t)
			if seen := bench.settleNight(t, again); slices.Contains(seen, agentwire.KindBackupReceive) || slices.Contains(seen, agentwire.KindResticBackup) {
				t.Errorf("la nuit rejouée a renvoyé la base : %v", seen)
			}
		})
	}
}

// R-E3-7 : un échec de restic sur le dossier (la destination injoignable, le
// dépôt occupé) ouvre backup_failed aussi ; la réussite de la nuit suivante le
// reprend.
func TestR_E3_7_AFailedFolderBackupOpensBackupFailedAndTheNextSuccessResolvesIt(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
	destination := bench.createLocalDestination(t)
	readyDatabase(t, bench)

	passed := bench.databaseNight(t)
	receive, _ := bench.receiveOf(t)
	bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})
	order := bench.folderBackupOf(t, destination)
	bench.noted(t, order)
	bench.reportRun(t, agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonResticFailed})
	bench.settleNight(t, passed)
	if body := bench.openAlertKinds(t); !strings.Contains(body, "backup_failed") {
		t.Fatalf("un échec de restic sur le dossier n'ouvre pas backup_failed : %s", body)
	}

	bench.advance(24 * time.Hour)
	passed = bench.databaseNight(t)
	receive, _ = bench.receiveOf(t)
	bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})
	bench.succeed(t, bench.folderBackupOf(t, destination))
	bench.settleNight(t, passed)
	if body := bench.openAlertKinds(t); strings.Contains(body, "backup_failed") {
		t.Errorf("la réussite suivante ne reprend pas backup_failed : %s", body)
	}
}

// « Lancer maintenant » reste backup.plan.run (R-SAUV-2) : la même route, la
// même chaîne (archive, puis dossier). Le bouton n'a pas de seconde route.
func TestR_SAUV_2_RunNowKeepsItsRouteAndRunsTheWholeChain(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
	destination := bench.createLocalDestination(t)
	readyDatabase(t, bench)

	got := callAPI(bench.Server, http.MethodPost, "/api/backups/plans/"+backup.SubjectDatabase+"/actions/run", struct{}{})
	if got.Code/100 != 2 {
		t.Fatalf("lancer maintenant : %d %s", got.Code, got.Body.String())
	}
	receive, params := bench.receiveOf(t)
	if params.Path != brand.AgentDatabaseBackupsDir {
		t.Errorf("le bouton envoie à %q", params.Path)
	}
	bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})
	bench.succeed(t, bench.folderBackupOf(t, destination))
}

// Case décochée : la base ne part pas vers la destination externe ; la nuit
// ne lance aucun restic.backup du dossier, et ce n'est pas une alerte (un choix,
// R-E3-18).
func TestR_SAUV_2_AnUncheckedDatabaseStaysOutOfTheExternalNight(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
	destination := bench.createLocalDestination(t)
	readyDatabase(t, bench)
	uncheckDatabase(t, bench, destination)

	passed := bench.databaseNight(t)
	bench.settleNight(t, passed)
	if body := bench.openAlertKinds(t); strings.Contains(body, "backup_failed") {
		t.Errorf("une base décochée ouvre backup_failed : %s", body)
	}
	for _, event := range strings.Split(bench.source.text(), "\n") {
		if strings.Contains(event, string(agentwire.KindResticBackup)) && strings.Contains(event, agentwire.ResticScopeDatabase) {
			t.Errorf("la base décochée est partie : %s", event)
		}
	}
}

// Négatif de sécurité (R-E3-5) : ni les identifiants ni la clé de secours ne
// sont dans les ordres de la base, dans l'audit, la base ni le journal. (Le
// refus aux jetons de la case « base » dépend de la route : point ouvert 2.)
func TestR_E3_5_TheDatabaseNightLeaksNoSecret(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetManage))
	destination := bench.createLocalDestination(t)
	readyDatabase(t, bench)

	passed := bench.databaseNight(t)
	receive, _ := bench.receiveOf(t)
	bench.reportRun(t, agentwire.ActionResult{RunID: receive.RunID, State: agentwire.ActionSucceeded})
	folder := bench.folderBackupOf(t, destination)
	bench.succeed(t, folder)
	bench.settleNight(t, passed)

	for name, witness := range map[string]string{
		"clé de secours": destination.RecoveryKey, "identifiant": externalAccessKey, "clé secrète": externalSecretKey,
	} {
		for place, content := range map[string]string{
			"paramètres de backup.receive": string(receive.Params), "paramètres de restic.backup": string(folder.Params),
			"journal": bench.logs.String(), "base": dumpDatabase(t, bench.resticBench),
			"audit": callAPI(bench.Server, http.MethodGet, "/api/audit?limit=500", nil).Body.String(),
		} {
			if strings.Contains(content, witness) {
				t.Errorf("%s est en clair dans %s", name, place)
			}
		}
	}
}

// databaseProtections rend les protections restic de la source « base » de
// l'aperçu, et la case de la destination.
func (b *externalBench) databaseProtections(t *testing.T, destination externalDestination) (protections []overviewProtectionJSON, included bool) {
	t.Helper()
	overview := b.overview(t)
	for _, source := range overview.Sources {
		if source.Kind != backup.KindDatabase {
			continue
		}
		for _, protection := range source.Protections {
			if protection.Origin == restic.OriginRestic {
				protections = append(protections, protection)
			}
		}
	}
	for _, listed := range overview.Destinations {
		if listed.ID == destination.ID {
			included = listed.DatabaseIncluded
		}
	}
	return protections, included
}

// R-E3-2 : la base est cochée d'avance : la destination naît avec sa
// sauvegarde de portée « database » au plan, que l'aperçu montre sur la source
// « base ». La décocher la retire, sans alerte (un choix, R-E3-18) ; la cocher
// de nouveau la remet. Une destination inconnue est refusée.
func TestR_E3_2_TheDatabaseIsTickedAtFirstAndTheCaseTakesItOutOfThePlan(t *testing.T) {
	bench := newDatabaseBench(t, localRights(agentpolicy.SetObserve))
	destination := bench.createLocalDestination(t)

	protections, included := bench.databaseProtections(t, destination)
	if !included || len(protections) != 1 || protections[0].Scope != agentwire.ResticScopeDatabase || protections[0].DestinationID != destination.ID {
		t.Fatalf("la base n'est pas au plan d'office : coche %v, %+v", included, protections)
	}

	set := func(included bool) int {
		return callAPI(bench.Server, http.MethodPut, "/api/backups/external-destinations/"+destination.ID+"/database", map[string]any{"included": included}).Code
	}
	if code := set(false); code != http.StatusNoContent {
		t.Fatalf("décocher : %d", code)
	}
	if protections, included = bench.databaseProtections(t, destination); included || len(protections) != 0 {
		t.Errorf("la base décochée est encore au plan : coche %v, %+v", included, protections)
	}
	if body := bench.openAlertKinds(t); strings.Contains(body, "backup_failed") || strings.Contains(body, "source_unprotected") {
		t.Errorf("décocher la base ouvre une alerte : %s", body)
	}
	if code := set(true); code != http.StatusNoContent {
		t.Fatalf("cocher : %d", code)
	}
	if protections, included = bench.databaseProtections(t, destination); !included || len(protections) != 1 {
		t.Errorf("la base recochée n'est pas revenue : coche %v, %+v", included, protections)
	}
	if got := callAPI(bench.Server, http.MethodPut, "/api/backups/external-destinations/0000000000000000/database", map[string]any{"included": false}); got.Code != http.StatusNotFound {
		t.Errorf("une destination inconnue : %d %s", got.Code, got.Body.String())
	}
}
