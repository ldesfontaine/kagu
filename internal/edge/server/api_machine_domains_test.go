package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// T07-06 : le domaine de base et le nom public d'une machine, par l'API
// (D5 R-D5-22, R-D5-23).
const (
	baseDomainPath = "/base-domain"
	publicNamePath = "/public-name"
	secondRemoteID = "22222222-3333-4444-8555-666666666666"
)

func machinePath(id, suffix string) string { return "/api/machines/" + id + suffix }

func domainOf(t *testing.T, server *testServer, id, field string) string {
	t.Helper()
	var sheet map[string]any
	decodeAPI(t, callAPI(server.Server, http.MethodGet, machinePath(id, ""), nil), &sheet)
	value, ok := sheet[field].(string)
	if !ok {
		t.Fatalf("la fiche de la machine n'a pas de champ texte %q : %v", field, sheet)
	}
	return value
}

func twoMachines(t *testing.T) *testServer {
	t.Helper()
	server := newTestServer(t)
	server.enroll(t, "vps-1", remoteID)
	server.enroll(t, "vps-2", secondRemoteID)
	return server
}

// Le critère de R-D5-23 : le même domaine de base sur une seconde machine est
// refusé `machine.base_domain_taken`, et rien n'est écrit sur la seconde.
func TestR_D5_23(t *testing.T) {
	server := twoMachines(t)
	body := map[string]any{"base_domain": "apps.exemple.fr"}
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), body); got.Code != http.StatusOK {
		t.Fatalf("première machine : %d %s", got.Code, got.Body.String())
	}
	if got := domainOf(t, server, remoteID, "base_domain"); got != "apps.exemple.fr" {
		t.Errorf("la fiche dit %q", got)
	}
	refused := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, baseDomainPath), body)
	if refused.Code != http.StatusConflict || errorCode(t, refused) != "machine.base_domain_taken" {
		t.Fatalf("seconde machine : %d %s", refused.Code, refused.Body.String())
	}
	if got := domainOf(t, server, secondRemoteID, "base_domain"); got != "" {
		t.Errorf("le refus a écrit %q", got)
	}
}

// Le refus ne se contourne pas par la forme : casse, point final. Tant que
// shape.CanonicalHost (T07-05) manque, une autre écriture est refusée par sa
// forme ; ensuite, par le domaine pris. Jamais elle n'écrit.
func TestR_D5_23_TheSameDomainWrittenDifferentlyIsNeverWritten(t *testing.T) {
	server := twoMachines(t)
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.exemple.fr"})
	for _, spelling := range []string{"APPS.exemple.FR", "apps.exemple.fr.", "Apps.Exemple.Fr."} {
		got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, baseDomainPath), map[string]any{"base_domain": spelling})
		if got.Code < 400 || got.Code >= 500 {
			t.Errorf("%q : %d %s", spelling, got.Code, got.Body.String())
		}
	}
	if got := domainOf(t, server, secondRemoteID, "base_domain"); got != "" {
		t.Errorf("une autre écriture a été posée : %q", got)
	}
}

// Avec la forme canonique de T07-05, la même écriture autrement est le même
// domaine : 409, pas 422.
func TestR_D5_23_TheSameDomainWrittenDifferentlyIsTheSameDomain(t *testing.T) {
	t.Skip("T07-06 : shape.CanonicalHost (T07-05) absente de dev, ARB-49 point 6 : une écriture non canonique est refusée par sa forme en attendant")
	server := twoMachines(t)
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.exemple.fr"})
	for _, spelling := range []string{"APPS.exemple.FR", "apps.exemple.fr.", "Apps.Exemple.Fr."} {
		got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, baseDomainPath), map[string]any{"base_domain": spelling})
		if got.Code != http.StatusConflict || errorCode(t, got) != "machine.base_domain_taken" {
			t.Errorf("%q : %d %s", spelling, got.Code, got.Body.String())
		}
	}
}

// La machine qui le porte peut le redire (même valeur : rien à refuser), et le
// retirer rend le domaine à qui le veut ; un vide ne prend rien à personne.
func TestR_D5_23_ARemovedBaseDomainIsFreeAgainAndAnEmptyOneIsNeverTaken(t *testing.T) {
	server := twoMachines(t)
	set := map[string]any{"base_domain": "apps.exemple.fr"}
	for range 2 {
		if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), set); got.Code != http.StatusOK {
			t.Fatalf("redire la même valeur : %d %s", got.Code, got.Body.String())
		}
	}
	empty := map[string]any{"base_domain": ""}
	for _, id := range []string{remoteID, secondRemoteID} {
		if got := callAPI(server.Server, http.MethodPut, machinePath(id, baseDomainPath), empty); got.Code != http.StatusOK {
			t.Fatalf("retirer sur %s : %d %s", id, got.Code, got.Body.String())
		}
	}
	if got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, baseDomainPath), set); got.Code != http.StatusOK {
		t.Errorf("le domaine retiré n'est pas rendu : %d %s", got.Code, got.Body.String())
	}
}

// Chaque refus de forme garde sa clé, et n'écrit rien. Le piège de la fiche :
// sslip.io et nip.io sont D9 (niveau 3), refusés par ce verbe.
func TestR_D5_6_ARefusedBaseDomainWritesNothing(t *testing.T) {
	server := twoMachines(t)
	for domain, key := range map[string]string{
		"*.apps.exemple.fr":       "machine.base_domain_invalid",
		"https://apps.exemple.fr": "machine.base_domain_invalid",
		"203.0.113.7":             "machine.base_domain_invalid",
		"203-0-113-7.sslip.io":    "base_domain.generic_needs_interface",
		"apps.nip.io":             "base_domain.generic_needs_interface",
		"wiki.exemplé.fr":         "machine.base_domain_invalid",
	} {
		got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": domain})
		if got.Code < 400 || got.Code >= 500 || errorCode(t, got) != key {
			t.Errorf("%q : %d %s, attendu la clé %s", domain, got.Code, got.Body.String(), key)
		}
	}
	if got := domainOf(t, server, remoteID, "base_domain"); got != "" {
		t.Errorf("un refus a écrit %q", got)
	}
}

func TestR_D5_23_AnUnknownMachineIsNotFound(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-1", remoteID)
	// Le témoin : la route existe pour une machine connue (sans lui, un 404 de
	// route absente passerait pour un 404 de machine).
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.exemple.fr"}); got.Code != http.StatusOK {
		t.Fatalf("machine connue : %d %s", got.Code, got.Body.String())
	}
	for suffix, body := range map[string]map[string]any{
		baseDomainPath: {"base_domain": "autre.exemple.fr"},
		publicNamePath: {"public_name": "vps-1.exemple.fr"},
	} {
		if got := callAPI(server.Server, http.MethodPut, machinePath("nope", suffix), body); got.Code != http.StatusNotFound {
			t.Errorf("%s : %d %s", suffix, got.Code, got.Body.String())
		}
	}
}

// R-D5-22 : le nom public se pose, se lit sur la fiche, se refuse sous une
// forme fausse ; il n'est pas unique (ARB-49, point 7).
func TestR_D5_22_APublicNameIsSetReadAndRefusedWhenMalformed(t *testing.T) {
	server := twoMachines(t)
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, publicNamePath), map[string]any{"public_name": "vps-1.exemple.fr"}); got.Code != http.StatusOK {
		t.Fatalf("poser : %d %s", got.Code, got.Body.String())
	}
	if got := domainOf(t, server, remoteID, "public_name"); got != "vps-1.exemple.fr" {
		t.Errorf("la fiche dit %q", got)
	}
	if got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, publicNamePath), map[string]any{"public_name": "vps-1.exemple.fr"}); got.Code != http.StatusOK {
		t.Errorf("le même nom public sur une seconde machine : %d %s", got.Code, got.Body.String())
	}
	for _, bad := range []string{"203.0.113.7", "*.exemple.fr", "https://vps-1.exemple.fr", "vps-1", "VPS-1.exemple.fr."} {
		got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, publicNamePath), map[string]any{"public_name": bad})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "machine.public_name_invalid" {
			t.Errorf("%q : %d %s", bad, got.Code, got.Body.String())
		}
	}
	if got := domainOf(t, server, remoteID, "public_name"); got != "vps-1.exemple.fr" {
		t.Errorf("un refus a changé le nom public : %q", got)
	}
	generic := callAPI(server.Server, http.MethodPut, machinePath(remoteID, publicNamePath), map[string]any{"public_name": "203-0-113-7.sslip.io"})
	if generic.Code != http.StatusUnprocessableEntity || errorCode(t, generic) != "base_domain.generic_needs_interface" {
		t.Errorf("nom public sous sslip.io : %d %s", generic.Code, generic.Body.String())
	}
}

// R-ADR-2 : « Vérifier » lit l'enregistrement générique du domaine posé ;
// sans domaine, la vérification est refusée ; rien n'est écrit.
func TestR_ADR_2_CheckingTheBaseDomainReadsTheWildcard(t *testing.T) {
	server := twoMachines(t)
	check := machinePath(remoteID, "/actions/check-base-domain")
	if got := callAPI(server.Server, http.MethodPost, check, nil); got.Code != http.StatusConflict || errorCode(t, got) != "machine.base_domain_missing" {
		t.Fatalf("sans domaine : %d %s", got.Code, got.Body.String())
	}
	server.judge = &stubJudge{verdicts: map[string]directory.Verdict{}}
	server.directory.SetAddressJudge(server.judge)
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.exemple.fr"})
	var verdict struct {
		Name  string `json:"name"`
		Valid bool   `json:"valid"`
		Tone  string `json:"tone"`
	}
	decodeAPI(t, callAPI(server.Server, http.MethodPost, check, nil), &verdict)
	if !verdict.Valid || verdict.Tone != "ok" || !strings.HasSuffix(verdict.Name, ".apps.exemple.fr") {
		t.Errorf("relevé %+v", verdict)
	}
	if got := callAPI(server.Server, http.MethodPost, machinePath("nope", "/actions/check-base-domain"), nil); got.Code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", got.Code)
	}
}

// R-D5-6 : la fiche d'un service et le service en déclaration reçoivent
// l'adresse que le serveur calcule ; sans domaine de base, rien.
func TestR_D5_6_TheProposedAddressComesFromTheServer(t *testing.T) {
	server := twoMachines(t)
	proposal := func(query string) string {
		t.Helper()
		var got struct {
			Host string `json:"host"`
		}
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/address-proposal?"+query, nil), &got)
		return got.Host
	}
	if got := proposal("machine_id=" + remoteID + "&name=wiki"); got != "" {
		t.Errorf("sans domaine de base : %q", got)
	}
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.exemple.fr"})
	if got := proposal("machine_id=" + remoteID + "&name=wiki"); got != "wiki.apps.exemple.fr" {
		t.Errorf("service non rangé : %q", got)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/directory/address-proposal?machine_id=nope&name=wiki", nil); got.Code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", got.Code)
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/directory/address-proposal?machine_id="+remoteID+"&project_id=prj_x&environment_id=env_x&name=wiki", nil); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("rangement inconnu : %d %s", got.Code, got.Body.String())
	}
}

// Les deux gestes se défont par eux-mêmes avec l'ancienne valeur (A4 R-A4-4) :
// l'audit garde l'ancienne valeur à côté de la nouvelle, et il porte le
// verbe sous son identifiant. Redire la même valeur n'écrit rien.
func TestR_D5_23_TheAuditKeepsTheOldValueSoTheVerbReversesItself(t *testing.T) {
	server := twoMachines(t)
	for _, domain := range []string{"apps.exemple.fr", "apps.exemple.fr", "autre.exemple.fr"} {
		callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": domain})
	}
	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 20, ObjectKind: audit.ObjectMachine})
	if err != nil {
		t.Fatal(err)
	}
	var written, keptOld int
	for _, event := range events {
		if event.Action != audit.MachineBaseDomain {
			continue
		}
		written++
		// Même clé que audit.MachineRole : « previous » est l'ancienne valeur.
		if event.Details["previous"] == "apps.exemple.fr" && event.Details["base_domain"] == "autre.exemple.fr" {
			keptOld++
		}
	}
	if written != 2 {
		t.Errorf("%d événements « machine.base_domain », attendu 2 (la valeur redite n'écrit rien)", written)
	}
	if keptOld == 0 {
		t.Errorf("aucun événement ne garde l'ancienne valeur : %+v", events)
	}
}

// R-D5-16 : un jeton qui porte le verbe du domaine de base dépose une demande
// (202), rien n'est écrit ; la confirmation rejoue la route PUT avec son corps
// et l'audit garde l'ancienne valeur.
func TestR_D5_16_ATokenAsksToSetTheBaseDomainAndAPersonConfirms(t *testing.T) {
	server := twoMachines(t)
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"})
	bearer, _ := server.issueWriteToken(t, "agent", "machine.base_domain.set")
	before := server.latestAuditID(t)

	got := callBearerBody(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), bearer, `{"base_domain":"autre.example.org"}`, onBehalfOfHeader, "alice-sub")
	if got.Code != http.StatusAccepted {
		t.Fatalf("demande : %d %s", got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if domainOf(t, server, remoteID, "base_domain") != "apps.example.org" {
		t.Fatal("la demande a écrit avant la confirmation")
	}
	pending := server.pendingRequests(t)
	if len(pending) != 1 || pending[0].Verb != "machine.base_domain.set" || !strings.Contains(string(pending[0].Body), "autre.example.org") {
		t.Fatalf("demandes : %+v", pending)
	}

	confirm := callAPI(server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)
	if confirm.Code != http.StatusOK && confirm.Code != http.StatusNoContent {
		t.Fatalf("confirmation : %d %s", confirm.Code, confirm.Body.String())
	}
	if got := domainOf(t, server, remoteID, "base_domain"); got != "autre.example.org" {
		t.Errorf("la fiche dit %q après la confirmation", got)
	}
	var written *audit.Event
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.MachineBaseDomain {
			written = &event
		}
	}
	if written == nil || written.Details["previous"] != "apps.example.org" || written.Details["base_domain"] != "autre.example.org" ||
		written.Details["request_id"] != reply.RequestID {
		t.Fatalf("audit : %+v", written)
	}
}

// Un jeton ne pose rien sans porter le verbe : ni l'un ni l'autre ne s'ouvre
// avec l'autre ; le niveau 1 est celui du registre (verb_test.go).
func TestR_D5_23_ATokenWithoutTheVerbCannotSetADomain(t *testing.T) {
	server := twoMachines(t)
	other, _ := server.issueWriteToken(t, "autre", "probe.pause")
	both, _ := server.issueWriteToken(t, "les-deux", "machine.base_domain.set", "machine.public_name.set")
	for _, suffix := range []string{baseDomainPath, publicNamePath} {
		got := callBearerWith(server.Server, http.MethodPut, machinePath(remoteID, suffix), other, "")
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenVerbForbidden {
			t.Errorf("%s sans le verbe : %d %s", suffix, got.Code, got.Body.String())
		}
		// Le témoin : avec le verbe, la route n'est plus fermée (le corps vide
		// est refusé plus loin, pas par la portée).
		if got := callBearerWith(server.Server, http.MethodPut, machinePath(remoteID, suffix), both, ""); got.Code == http.StatusForbidden {
			t.Errorf("%s avec le verbe : %d %s", suffix, got.Code, got.Body.String())
		}
	}
}

// Critère de la rubrique 8 de D5 : deux adresses d'un même domaine, l'une sur
// vps-1, l'autre sur vps-2, ont chacune leur route sur le seul proxy de leur
// machine. Il éprouve R-D5-3/R-D5-12 et va à T07-07 (ARB-49) : la route n'est
// écrite qu'après la santé, absente de dev.
func TestR_D5_23_TwoAddressesOfOneDomainHaveTheirRouteOnTheirOwnMachineProxy(t *testing.T) {
	t.Skip("T07-07 : la route d'une adresse s'écrit sur le proxy de sa machine après la santé (D5 PR 5), absente de dev ; critère déplacé par ARB-49")
}
