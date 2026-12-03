package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// « Tester » vu du serveur, avec DEUX machines sources (le banc de restic :
// « vps » et « nas », les deux au droit restic.produce).
//
// Déroulé que les tests jouent (rubrique 3 de la fiche, étape 1, ARB-67) :
//   1. mise à disposition à chaque source (T09-06) ;
//   2. quand TOUTES l'ont réussie : l'objet témoin, un ordre par source ;
//   3. quand tous les témoins ont rapporté : l'essai du voisin, un ordre par
//      source, qui nomme le dépôt de chacune des autres ;
//   4. le jugement (une fonction du domaine) écrit le verdict ; l'écran le lit.

type witnessBench struct {
	*externalBench
	vps, nas *orderTap
}

func newWitnessBench(t *testing.T) *witnessBench {
	t.Helper()
	bench := newExternalBenchWith(t, "observe,restic.produce")
	return &witnessBench{externalBench: bench, vps: bench.source, nas: tapOrders(t, bench.resticBench.target)}
}

// createTwoSourceDestination crée une destination S3 avec UNE paire par
// machine : celles du vps et celles du nas, distinctes.
func (b *witnessBench) createTwoSourceDestination(t *testing.T) externalDestination {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
		"name": "coffre", "endpoint": "https://s3.example.test", "bucket": "kagu-bucket", "region": "eu-west-1",
		"sources": []map[string]string{
			{"machine_id": resticSourceID, "access_key": externalAccessKey, "secret_key": externalSecretKey},
			{"machine_id": resticTargetID, "access_key": "AKIAWITNESS0T0907NASKEY", "secret_key": "secret-key-witness-nas-0t0907-4d2e"},
		},
	})
	if got.Code != http.StatusCreated {
		t.Fatalf("créer la destination : %d %s", got.Code, got.Body.String())
	}
	var created externalDestinationCreatedJSON
	decodeAPI(t, got, &created)
	return externalDestination(created)
}

func (b *witnessBench) reportAs(t *testing.T, token string, result agentwire.ActionResult) {
	t.Helper()
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{result}}
	if got := signalAnnouncingSections(b.testServer, token, agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("rapport d'ordre : %d %s", got.Code, got.Body.String())
	}
}

// testToTheEnd joue « Tester » jusqu'au jugement : les deux mises à
// disposition réussissent, chaque témoin rapporte `witness[machine]`, chaque
// voisin rapporte `neighbour[machine]`. Rend les ordres lus, par machine.
func (b *witnessBench) testToTheEnd(t *testing.T, destination externalDestination, witness, neighbour map[string]string) (witnessOrders, neighbourOrders map[string]agentwire.OrderBody) {
	t.Helper()
	if got := callAPI(b.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{}); got.Code != http.StatusNoContent {
		t.Fatalf("tester la destination : %d %s", got.Code, got.Body.String())
	}
	taps := map[string]struct {
		tap   *orderTap
		token string
	}{resticSourceID: {b.vps, b.resticBench.source.Token}, resticTargetID: {b.nas, b.resticBench.target.Token}}
	for _, who := range taps {
		provision := who.tap.next(t, agentwire.KindResticExternalProvision)
		b.sourceNoted(t, provision, provisionRun)
		b.reportAs(t, who.token, agentwire.ActionResult{RunID: provision.RunID, State: agentwire.ActionSucceeded})
	}
	witnessOrders, neighbourOrders = map[string]agentwire.OrderBody{}, map[string]agentwire.OrderBody{}
	for machine, who := range taps {
		order := who.tap.next(t, agentwire.KindResticExternalWitness)
		witnessOrders[machine] = order
		b.sourceNoted(t, order, witnessRun)
		b.reportAs(t, who.token, reportedResult(t, order.RunID, "witness", witness[machine]))
	}
	for machine, who := range taps {
		order := who.tap.next(t, agentwire.KindResticExternalNeighbour)
		neighbourOrders[machine] = order
		b.sourceNoted(t, order, neighbourRun)
		b.reportAs(t, who.token, reportedResult(t, order.RunID, "neighbour", neighbour[machine]))
	}
	return witnessOrders, neighbourOrders
}

// verdictOf lit le verdict que la page Sauvegardes lit de la destination :
// des booléens, nil pour « non vérifié » ; jamais un secret.
func (b *witnessBench) verdictOf(t *testing.T, destination externalDestination) (locked, scoped, single *bool, reason string) {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, "/api/backups/overview", nil)
	var overview struct {
		Destinations []struct {
			ID      string `json:"id"`
			Verdict struct {
				Locked         *bool  `json:"locked"`
				Scoped         *bool  `json:"scoped"`
				SingleMachine  *bool  `json:"single_machine"`
				UnlockedReason string `json:"unlocked_reason"`
			} `json:"verdict"`
		} `json:"destinations"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	for _, found := range overview.Destinations {
		if found.ID == destination.ID {
			return found.Verdict.Locked, found.Verdict.Scoped, found.Verdict.SingleMachine, found.Verdict.UnlockedReason
		}
	}
	t.Fatalf("la destination %s n'est pas dans l'aperçu", destination.ID)
	return nil, nil, nil, ""
}

func flagText(flag *bool) string {
	if flag == nil {
		return "non vérifié"
	}
	if *flag {
		return "1"
	}
	return "0"
}

func both(outcome string) map[string]string {
	return map[string]string{resticSourceID: outcome, resticTargetID: outcome}
}

// Critère 13 (R-E3-14, R-SAUV-9) vu du serveur : « Tester » ordonne le témoin
// puis l'essai du voisin à CHAQUE source ; l'essai nomme le dépôt de chacune
// des AUTRES machines, jamais le sien ; deux refus font `scoped = 1`.
func TestR_E3_14_TestingAsksEachSourceToListTheOtherOnesPrefix(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	_, neighbours := bench.testToTheEnd(t, destination, both("version_protected"), both("refused"))

	own := map[string]string{}
	for _, source := range bench.overview(t).Destinations[0].Sources {
		own[source.MachineID] = source.RepoPath
	}
	for machine, order := range neighbours {
		var params agentwire.ResticExternalNeighbourParams
		if err := json.Unmarshal(order.Params, &params); err != nil {
			t.Fatal(err)
		}
		if params.DestinationID != destination.ID {
			t.Errorf("%s : l'essai du voisin vise la destination %q", machine, params.DestinationID)
		}
		var others []string
		for other, path := range own {
			if other != machine {
				others = append(others, path)
			}
		}
		if strings.Join(params.NeighbourPaths, ",") != strings.Join(others, ",") {
			t.Errorf("%s : voisins %q, il faut les dépôts des autres machines %q (jamais le sien, %q)", machine, params.NeighbourPaths, others, own[machine])
		}
	}
	locked, scoped, single, _ := bench.verdictOf(t, destination)
	if scoped == nil || !*scoped || single == nil || *single {
		t.Errorf("scoped = %s, single_machine = %s ; deux refus font scoped = 1 et single_machine = 0", flagText(scoped), flagText(single))
	}
	if locked == nil || !*locked {
		t.Errorf("locked = %s ; deux versions protégées font locked = 1", flagText(locked))
	}
}

// Critère 13, seconde moitié : un voisin qui répond fait `single_machine = 1`,
// `scoped = 0`. Avec deux sources, la destination est FERMÉE (ARB-67) :
// « Tester » la dit refusée par sa clé, aucune sauvegarde n'en part, un
// nouveau test est refusé, et rien n'est effacé (ses deux sources restent).
func TestR_SAUV_9_ASingleMachineDestinationWithTwoSourcesIsClosed(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	bench.testToTheEnd(t, destination, both("version_protected"), map[string]string{resticSourceID: "listed", resticTargetID: "refused"})
	_, scoped, single, _ := bench.verdictOf(t, destination)
	if single == nil || !*single || scoped == nil || *scoped {
		t.Errorf("scoped = %s, single_machine = %s ; une liste qui répond fait single_machine = 1", flagText(scoped), flagText(single))
	}
	view := bench.overview(t).Destinations[0]
	if view.Test.State != "refused" || view.Test.Reason != "restic.destination_single_machine" || !view.Closed {
		t.Errorf("test %q (%q), fermée %v ; il faut refused, restic.destination_single_machine, fermée", view.Test.State, view.Test.Reason, view.Closed)
	}
	if len(view.Sources) != 2 {
		t.Errorf("%d source(s) : la fermeture n'efface rien", len(view.Sources))
	}
	if got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{}); got.Code != http.StatusConflict ||
		!strings.Contains(got.Body.String(), "restic.destination_single_machine") {
		t.Errorf("tester une destination fermée : %d %s, il faut 409", got.Code, got.Body.String())
	}
	backups, err := bench.db.ListResticBackups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var sent int
	for _, backup := range backups {
		if backup.DestinationID != destination.ID {
			continue
		}
		sent++
		got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+backup.SourceMachineID+"/restic-backups/"+backup.ID+"/actions/run", map[string]any{})
		if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "restic.destination_single_machine") {
			t.Errorf("sauvegarder vers une destination fermée : %d %s, il faut 409", got.Code, got.Body.String())
		}
	}
	if sent == 0 {
		t.Fatal("aucune sauvegarde d'office vers la destination : le banc n'éprouve pas la porte")
	}
}

// R-SAUV-9, R-E3-14 : sur une destination `single_machine`, ajouter une
// source est refusé par sa clé (409), et rien ne s'écrit ; sur une destination
// bornée, l'ajout passe et demande SES identifiants.
func TestR_SAUV_9_AddingASourceToASingleMachineDestinationIsRefusedAndAScopedOneAcceptsIt(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	bench.testToTheEnd(t, destination, both("version_protected"), map[string]string{resticSourceID: "listed", resticTargetID: "listed"})

	got := addSourceCall(bench, destination, resticTargetID, "AKIAWITNESS0T0907THIRD", "secret-key-witness-third-0t0907")
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "restic.destination_single_machine") {
		t.Errorf("ajouter une source à une destination single_machine : %d %s, il faut 409 restic.destination_single_machine", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), "secret-key-witness-third-0t0907") {
		t.Error("le refus recopie la clé secrète saisie")
	}

	// Contre-épreuve : une destination à une source, testée, accepte la
	// seconde machine avec SES identifiants ; le verdict repasse à « non
	// vérifié » (la nouvelle source n'a rien éprouvé) et le test à « jamais ».
	other := newWitnessBench(t)
	single := other.createDestination(t)
	other.testDestination(t, single)
	if locked, _, _, _ := other.verdictOf(t, single); locked == nil || !*locked {
		t.Fatalf("locked = %s après le test d'une source", flagText(locked))
	}
	bearer := other.issueAPIToken(t, "mcp-maison")
	if got := callBearerBody(other.Server, http.MethodPost, "/api/backups/external-destinations/"+single.ID+"/sources", bearer,
		`{"machine_id":"`+resticTargetID+`","access_key":"AKIAWITNESS0T0907NASKEY","secret_key":"secret-key-witness-nas-0t0907-4d2e"}`); got.Code != http.StatusForbidden {
		t.Errorf("ajouter une machine avec un jeton : %d, il faut 403 (niveau 3)", got.Code)
	}
	if got := addSourceCall(other, single, resticTargetID, externalAccessKey, "secret-key-witness-nas-0t0907-4d2e"); got.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(got.Body.String(), "restic.destination_same_credential") {
		t.Errorf("la clé d'accès d'une autre source : %d %s, il faut 422 restic.destination_same_credential", got.Code, got.Body.String())
	}
	if got := addSourceCall(other, single, resticTargetID, "AKIAWITNESS0T0907NASKEY", "secret-key-witness-nas-0t0907-4d2e"); got.Code != http.StatusNoContent {
		t.Fatalf("ajouter une machine à une destination ouverte : %d %s", got.Code, got.Body.String())
	}
	view := other.overview(t).Destinations[0]
	if len(view.Sources) != 2 || view.Verdict.Locked != nil || view.Test.State != "" {
		t.Errorf("après l'ajout : %d source(s), locked = %s, test %q ; il faut 2, non vérifié, jamais", len(view.Sources), flagText(view.Verdict.Locked), view.Test.State)
	}
}

// R-E3-14, R-SAUV-9 (ARB-67) : une paire par machine, jamais une paire
// commune. Créer une destination avec DEUX sources qui donnent la même clé
// d'accès est refusé à la saisie, avant qu'un identifiant ne parte.
func TestR_SAUV_9_TwoSourcesCannotShareTheSameKeyPair(t *testing.T) {
	bench := newWitnessBench(t)
	got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
		"name": "coffre", "endpoint": "https://s3.example.test", "bucket": "kagu-bucket", "region": "eu-west-1",
		"sources": []map[string]string{
			{"machine_id": resticSourceID, "access_key": externalAccessKey, "secret_key": externalSecretKey},
			{"machine_id": resticTargetID, "access_key": externalAccessKey, "secret_key": "secret-key-witness-nas-0t0907-4d2e"},
		},
	})
	if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "restic.destination_same_credential") {
		t.Errorf("deux machines, la même clé d'accès : %d %s, il faut 422 restic.destination_same_credential", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), externalSecretKey) {
		t.Error("le refus recopie la clé secrète saisie")
	}
}

// R-E3-15, piège : l'essai ne reçoit AUCUNE clé du serveur. Les ordres du
// témoin et du voisin n'ont pas de secret, leurs paramètres ne portent aucune
// clé : l'agent n'a que celles de sa mise à disposition (les siennes). Des
// identifiants d'administration, saisis nulle part, ne peuvent pas y passer.
func TestR_E3_15_TheWitnessOrdersCarryNoKeyAndTheirTextHoldsNone(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	witnesses, neighbours := bench.testToTheEnd(t, destination, both("version_protected"), both("refused"))
	for _, orders := range []map[string]agentwire.OrderBody{witnesses, neighbours} {
		for machine, order := range orders {
			if len(order.Secret) != 0 {
				t.Errorf("%s : l'ordre %s porte un secret scellé", machine, order.Kind)
			}
			for _, banned := range []string{externalAccessKey, externalSecretKey, "AKIAWITNESS0T0907NASKEY", "secret-key-witness-nas-0t0907-4d2e", "access_key", "secret_key"} {
				if strings.Contains(string(order.Params), banned) {
					t.Errorf("%s : les paramètres de %s portent %q", machine, order.Kind, banned)
				}
			}
		}
	}
	// Un jeton ne joue pas l'essai : « Tester » est un geste de l'opérateur
	// (niveau 3), rien ne le déclenche par un jeton.
	bearer := bench.issueAPIToken(t, "mcp-maison")
	if got := callBearerBody(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", bearer, `{}`); got.Code != http.StatusForbidden {
		t.Errorf("« Tester » avec un jeton : %d, il faut 403", got.Code)
	}
}

// R-E3-15 : le verdict ne se lit que des RAPPORTS de l'agent : un résultat qui
// vient d'une autre machine que celle de l'ordre, ou qui rejoue un ordre
// ancien, ne change pas le verdict (« une règle, un côté » : un serveur qui
// croit n'importe quel rapport dirait « verrouillé » sur la parole d'une
// machine prise).
func TestR_E3_15_AReportFromAnotherMachineNeverChangesTheVerdict(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	witnesses, _ := bench.testToTheEnd(t, destination, both("versions_off"), both("refused"))
	locked, _, _, reason := bench.verdictOf(t, destination)
	if locked == nil || *locked {
		t.Fatalf("locked = %s avant le rejeu, il faut 0", flagText(locked))
	}
	// Le nas rapporte, sous le numéro d'ordre du vps, « version_protected ».
	bench.reportAs(t, bench.resticBench.target.Token, reportedResult(t, witnesses[resticSourceID].RunID, "witness", "version_protected"))
	again, _, _, againReason := bench.verdictOf(t, destination)
	if again == nil || *again || againReason != reason {
		t.Errorf("le verdict a changé par le rapport d'une autre machine : locked = %s (%q)", flagText(again), againReason)
	}
}

// R-E3-14, R-E3-15 : le verdict se lit sans secret ; l'API le rend en mots
// fermés. La raison du `locked = 0` est une clé fermée du catalogue, jamais le
// texte d'une réponse du fournisseur.
func TestR_E3_15_TheVerdictIsReadAsClosedWordsAndNoSecret(t *testing.T) {
	bench := newWitnessBench(t)
	destination := bench.createTwoSourceDestination(t)
	bench.testToTheEnd(t, destination, map[string]string{resticSourceID: "version_deletable", resticTargetID: "version_protected"}, both("refused"))
	locked, _, _, reason := bench.verdictOf(t, destination)
	if locked == nil || *locked || reason != "version_deletable" {
		t.Errorf("locked = %s, raison %q ; il faut 0 et version_deletable", flagText(locked), reason)
	}
	body := callAPI(bench.Server, http.MethodGet, "/api/backups/overview", nil).Body.String()
	for _, banned := range []string{externalAccessKey, externalSecretKey, "AccessDenied", "WORM", destination.RecoveryKey} {
		if strings.Contains(body, banned) {
			t.Errorf("l'aperçu porte %q", banned)
		}
	}
}

// reportedResult construit le résultat que l'agent rapporte : un rapport de
// `field` (« witness » ou « neighbour ») à l'issue fermée `outcome`, lu comme
// le serveur le lit.
func reportedResult(t *testing.T, runID, field, outcome string) agentwire.ActionResult {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"run_id": runID, "state": "succeeded", field: map[string]string{"outcome": outcome}})
	if err != nil {
		t.Fatal(err)
	}
	var result agentwire.ActionResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func addSourceCall(bench *witnessBench, destination externalDestination, machineID, accessKey, secretKey string) *httptest.ResponseRecorder {
	return callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/sources",
		map[string]string{"machine_id": machineID, "access_key": accessKey, "secret_key": secretKey})
}
