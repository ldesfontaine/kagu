package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Une destination SFTP vue du serveur (T09-13) : un compte par machine, la clé
// SSH tirée sur la source (seule la publique remonte), l'empreinte de l'hôte
// épinglée au premier test, jamais verrouillée.

const (
	sftpHostFingerprint  = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	sftpOtherFingerprint = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

// createSFTPDestination crée une destination SFTP par la route, une paire
// compte/machine ; sans secret : la clé SSH, la machine la tire elle-même.
func createSFTPDestination(t *testing.T, bench *resticBench, accounts map[string]string) externalDestination {
	t.Helper()
	var sources []map[string]string
	for machineID, account := range accounts {
		sources = append(sources, map[string]string{"machine_id": machineID, "access_key": account})
	}
	got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", map[string]any{
		"kind": "sftp", "name": "chez-moi", "endpoint": "sftp.example.org:2222", "sources": sources,
	})
	if got.Code != http.StatusCreated {
		t.Fatalf("créer la destination SFTP : %d %s", got.Code, got.Body.String())
	}
	var created externalDestinationCreatedJSON
	decodeAPI(t, got, &created)
	return externalDestination(created)
}

// sftpReport est ce que l'agent rapporte : la clé publique tirée et l'empreinte vue.
func sftpReport(t *testing.T, runID string, state agentwire.ActionState, fingerprint string) (agentwire.ActionResult, string) {
	t.Helper()
	_, public, err := sftpaccess.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return agentwire.ActionResult{RunID: runID, State: state, SFTP: &agentwire.ExternalSFTPReport{PublicKey: public, HostKeyFP: fingerprint}}, public
}

func testCall(bench *witnessBench, destination externalDestination) int {
	return callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{}).Code
}

// R-E3-1 : le dépôt d'une machine chez un serveur SFTP porte son nom et le
// début de son id ; l'ordre de mise à disposition porte son compte et aucune
// clé (ni la privée, que le serveur n'a jamais, ni de clé S3) ; la clé publique
// que la machine rapporte se lit sur la page. Jamais « verrouillée » : la
// bande orange le dit, et aucun objet témoin n'est ordonné.
func TestR_E3_1_AnSFTPRepositoryIsNamedAfterItsMachineAndItsIdAndIsNeverLocked(t *testing.T) {
	bench := newWitnessBench(t)
	accounts := map[string]string{resticSourceID: "compte-vps", resticTargetID: "compte-nas"}
	destination := createSFTPDestination(t, bench.resticBench, accounts)
	// Avant tout test, et pendant le test : la page ne montre jamais « non vérifié » ni « verrouillé ».
	if locked, _, _, reason := bench.verdictOf(t, destination); locked == nil || *locked || reason != restic.UnlockedSFTP {
		t.Errorf("avant le test : locked = %s (%q), une destination SFTP n'est jamais verrouillée", flagText(locked), reason)
	}
	if got := testCall(bench, destination); got != http.StatusNoContent {
		t.Fatalf("tester la destination : %d", got)
	}
	if locked, _, _, reason := bench.verdictOf(t, destination); locked == nil || *locked || reason != restic.UnlockedSFTP {
		t.Errorf("pendant le test : locked = %s (%q)", flagText(locked), reason)
	}

	taps := map[string]struct {
		tap   *orderTap
		token string
	}{resticSourceID: {bench.vps, bench.resticBench.source.Token}, resticTargetID: {bench.nas, bench.resticBench.target.Token}}
	published := map[string]string{}
	for machineID, who := range taps {
		order := who.tap.next(t, agentwire.KindResticExternalProvision)
		bench.sourceNoted(t, order, provisionRun)
		var params agentwire.ResticExternalProvisionParams
		decodeOrderParams(t, order, &params)
		if err := params.Validate(); err != nil {
			t.Errorf("%s : paramètres refusés par l'agent : %v", machineID, err)
		}
		if params.Kind != agentwire.ExternalKindSFTP || params.SFTPUser != accounts[machineID] || params.Endpoint != "sftp.example.org:2222" ||
			params.Bucket != "" || params.Region != "" || params.HostKeyFP != "" {
			t.Errorf("%s : paramètres %+v", machineID, params)
		}
		secret := decodeProvisionSecret(t, order)
		if err := secret.ValidateFor(agentwire.ExternalKindSFTP); err != nil || secret.AccessKey != "" || secret.SecretKey != "" {
			t.Errorf("%s : le secret d'un ordre SFTP ne porte que le mot de passe du dépôt : %v", machineID, err)
		}
		result, public := sftpReport(t, order.RunID, agentwire.ActionSucceeded, sftpHostFingerprint)
		published[machineID] = public
		bench.reportAs(t, who.token, result)
	}
	for machineID, who := range taps {
		order := who.tap.next(t, agentwire.KindResticExternalNeighbour)
		bench.sourceNoted(t, order, neighbourRun)
		bench.reportAs(t, who.token, reportedResult(t, order.RunID, "neighbour", agentwire.NeighbourRefused))
		_ = machineID
	}

	view := bench.overview(t).Destinations[0]
	if view.Kind != restic.DestinationKindSFTP || view.SFTPHostKeyFP != sftpHostFingerprint {
		t.Errorf("genre %q, empreinte épinglée %q", view.Kind, view.SFTPHostKeyFP)
	}
	for _, source := range view.Sources {
		prefix := "kagu/" + source.MachineName + "-" + source.MachineID[:8]
		if source.RepoPath != prefix {
			t.Errorf("dépôt %q, il faut <préfixe>/<nom de la machine>-<8 caractères de l'id> : %q", source.RepoPath, prefix)
		}
		if source.SFTPPublicKey != published[source.MachineID] || strings.Contains(source.SFTPPublicKey, "PRIVATE") {
			t.Errorf("%s : clé publique lue %q, rapportée %q", source.MachineName, source.SFTPPublicKey, published[source.MachineID])
		}
	}
	locked, scoped, _, reason := bench.verdictOf(t, destination)
	if locked == nil || *locked || reason != restic.UnlockedSFTP {
		t.Errorf("locked = %s (%q) : une destination SFTP n'est jamais verrouillée", flagText(locked), reason)
	}
	if scoped == nil || !*scoped {
		t.Errorf("scoped = %s : deux refus du voisin bornent les comptes", flagText(scoped))
	}
}

// R-E3-14 : l'empreinte de l'hôte est épinglée au premier test ; les tests
// suivants la portent, et une machine qui voit un autre hôte échoue sa mise à
// disposition sans rien changer à l'empreinte épinglée.
func TestR_E3_14_TheSFTPHostKeyIsPinnedAtTheFirstTestAndCheckedAfter(t *testing.T) {
	bench := newExternalBenchWith(t, "observe")
	destination := createSFTPDestination(t, bench.resticBench, map[string]string{resticSourceID: "compte-vps"})
	call := func() agentwire.OrderBody {
		got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+destination.ID+"/actions/test", struct{}{})
		if got.Code != http.StatusNoContent {
			t.Fatalf("tester la destination : %d %s", got.Code, got.Body.String())
		}
		order := bench.source.next(t, agentwire.KindResticExternalProvision)
		bench.sourceNoted(t, order, provisionRun)
		return order
	}

	first := call()
	var params agentwire.ResticExternalProvisionParams
	decodeOrderParams(t, first, &params)
	if params.HostKeyFP != "" {
		t.Fatalf("premier test : empreinte %q envoyée, rien n'est encore épinglé", params.HostKeyFP)
	}
	// Le fournisseur n'a pas encore la clé : l'agent échoue, mais rapporte la clé publique à poser.
	refused, public := sftpReport(t, first.RunID, agentwire.ActionFailed, sftpHostFingerprint)
	refused.Reason = agentwire.ReasonSFTPKeyRefused
	bench.reportRun(t, refused)
	view := bench.overview(t).Destinations[0]
	if view.SFTPHostKeyFP != sftpHostFingerprint || view.Sources[0].SFTPPublicKey != public ||
		view.Sources[0].ProvisionState != "failed" || view.Sources[0].ProvisionReason != agentwire.ReasonSFTPKeyRefused {
		t.Errorf("après un refus de clé : empreinte %q, clé %q, état %q (%q)", view.SFTPHostKeyFP, view.Sources[0].SFTPPublicKey,
			view.Sources[0].ProvisionState, view.Sources[0].ProvisionReason)
	}

	second := call()
	decodeOrderParams(t, second, &params)
	if params.HostKeyFP != sftpHostFingerprint {
		t.Fatalf("second test : empreinte %q envoyée, il faut celle épinglée %q", params.HostKeyFP, sftpHostFingerprint)
	}
	// Un autre hôte répond : la mise à disposition échoue, et rien n'est repris.
	changed, otherKey := sftpReport(t, second.RunID, agentwire.ActionSucceeded, sftpOtherFingerprint)
	bench.reportRun(t, changed)
	view = bench.overview(t).Destinations[0]
	if view.Sources[0].ProvisionState != "failed" || view.Sources[0].ProvisionReason != agentwire.ReasonSFTPHostKeyChanged {
		t.Errorf("un hôte qui change de clé : état %q (%q)", view.Sources[0].ProvisionState, view.Sources[0].ProvisionReason)
	}
	if view.SFTPHostKeyFP != sftpHostFingerprint || view.Sources[0].SFTPPublicKey == otherKey {
		t.Errorf("le rapport d'un autre hôte a été gardé : empreinte %q, clé %q", view.SFTPHostKeyFP, view.Sources[0].SFTPPublicKey)
	}

	// Sans clé publique valable, une mise à disposition « réussie » ne vaut rien.
	third := call()
	bench.reportRun(t, agentwire.ActionResult{RunID: third.RunID, State: agentwire.ActionSucceeded, SFTP: &agentwire.ExternalSFTPReport{PublicKey: "ssh-rsa AAAA", HostKeyFP: sftpHostFingerprint}})
	if view = bench.overview(t).Destinations[0]; view.Sources[0].ProvisionState != "failed" {
		t.Errorf("une clé publique hors forme : état %q", view.Sources[0].ProvisionState)
	}
	fourth := call()
	bench.reportRun(t, agentwire.ActionResult{RunID: fourth.RunID, State: agentwire.ActionSucceeded})
	if view = bench.overview(t).Destinations[0]; view.Sources[0].ProvisionState != "failed" {
		t.Errorf("une réussite sans rapport SFTP : état %q", view.Sources[0].ProvisionState)
	}
}

// R-E3-14 : un compte par machine, nommé par son login ; ni seau, ni région,
// ni clé secrète chez SFTP (la machine tire sa clé) ; deux machines ne
// partagent pas un compte.
func TestR_E3_14_AnSFTPDestinationRefusesWhatIsNotOneAccountPerMachine(t *testing.T) {
	bench := newWitnessBench(t)
	request := func(mutate func(map[string]any)) (int, string) {
		body := map[string]any{
			"kind": "sftp", "name": "chez-moi", "endpoint": "sftp.example.org",
			"sources": []map[string]string{{"machine_id": resticSourceID, "access_key": "compte-vps"}, {"machine_id": resticTargetID, "access_key": "compte-nas"}},
		}
		mutate(body)
		got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations", body)
		return got.Code, got.Body.String()
	}
	for name, tested := range map[string]struct {
		mutate func(map[string]any)
		key    string
	}{
		"un seau":           {func(b map[string]any) { b["bucket"] = "kagu-bucket" }, "restic.destination_sftp_fields"},
		"une région":        {func(b map[string]any) { b["region"] = "eu-west-1" }, "restic.destination_sftp_fields"},
		"une adresse https": {func(b map[string]any) { b["endpoint"] = "https://sftp.example.org" }, "restic.destination_sftp_address_invalid"},
		"un genre inconnu":  {func(b map[string]any) { b["kind"] = "ftp" }, "restic.destination_kind_invalid"},
		"une clé secrète": {func(b map[string]any) {
			b["sources"] = []map[string]string{{"machine_id": resticSourceID, "access_key": "compte-vps", "secret_key": "secret-key-12345678"}}
		}, "restic.destination_sftp_account_invalid"},
		"un compte invalide": {func(b map[string]any) {
			b["sources"] = []map[string]string{{"machine_id": resticSourceID, "access_key": "Compte Majuscule"}}
		}, "restic.destination_sftp_account_invalid"},
		"un compte partagé": {func(b map[string]any) {
			b["sources"] = []map[string]string{{"machine_id": resticSourceID, "access_key": "meme-compte"}, {"machine_id": resticTargetID, "access_key": "meme-compte"}}
		}, "restic.destination_same_credential"},
	} {
		if code, body := request(tested.mutate); code != http.StatusUnprocessableEntity && code != http.StatusConflict || !strings.Contains(body, tested.key) {
			t.Errorf("%s : %d %s, il faut un refus %s", name, code, body, tested.key)
		}
	}
	if got := bench.overview(t); len(got.Destinations) != 0 {
		t.Errorf("%d destination(s) créée(s) par des demandes refusées", len(got.Destinations))
	}
}

func decodeOrderParams(t *testing.T, order agentwire.OrderBody, into any) {
	t.Helper()
	*(into.(*agentwire.ResticExternalProvisionParams)) = agentwire.ResticExternalProvisionParams{}
	if err := json.Unmarshal(order.Params, into); err != nil {
		t.Fatalf("paramètres de l'ordre : %v", err)
	}
}

func decodeProvisionSecret(t *testing.T, order agentwire.OrderBody) agentwire.ResticExternalProvisionSecret {
	t.Helper()
	var secret agentwire.ResticExternalProvisionSecret
	if err := json.Unmarshal(order.Secret, &secret); err != nil {
		t.Fatalf("secret de l'ordre : %v", err)
	}
	return secret
}

// R-B2-8 : un agent qui annonce restic.external.provision@1 ne reçoit l'ordre
// d'aucune destination, SFTP ni S3 (action.agent_outdated avant l'envoi).
func TestR_B2_8_AnAgentOfRevisionOneIsRefusedAnSFTPProvisionBeforeSending(t *testing.T) {
	bench := newExternalBenchWith(t, "observe")
	kinds := agentwire.AnnouncedKinds()
	kinds[string(agentwire.KindResticExternalProvision)] = 1
	if err := bench.machines.NoteOrderKinds(context.Background(), bench.resticBench.source.AgentID, kinds.Format()); err != nil {
		t.Fatal(err)
	}

	sftp := createSFTPDestination(t, bench.resticBench, map[string]string{resticSourceID: "compte-vps"})
	got := callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+sftp.ID+"/actions/test", struct{}{})
	if got.Code != http.StatusConflict || errorCode(t, got) != "action.agent_outdated" {
		t.Fatalf("tester une destination SFTP : %d %s, il faut 409 action.agent_outdated", got.Code, got.Body.String())
	}

	s3 := bench.createDestination(t)
	got = callAPI(bench.Server, http.MethodPost, "/api/backups/external-destinations/"+s3.ID+"/actions/test", struct{}{})
	if got.Code != http.StatusConflict || errorCode(t, got) != "action.agent_outdated" {
		t.Fatalf("tester une destination S3 : %d %s, il faut 409 action.agent_outdated", got.Code, got.Body.String())
	}
}
