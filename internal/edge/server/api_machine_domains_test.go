package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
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
	body := map[string]any{"base_domain": "apps.example.org"}
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), body); got.Code != http.StatusOK {
		t.Fatalf("première machine : %d %s", got.Code, got.Body.String())
	}
	if got := domainOf(t, server, remoteID, "base_domain"); got != "apps.example.org" {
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
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"})
	for _, spelling := range []string{"APPS.example.ORG", "apps.example.org.", "Apps.Example.Org."} {
		got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, baseDomainPath), map[string]any{"base_domain": spelling})
		if got.Code < 400 || got.Code >= 500 {
			t.Errorf("%q : %d %s", spelling, got.Code, got.Body.String())
		}
	}
	if got := domainOf(t, server, secondRemoteID, "base_domain"); got != "" {
		t.Errorf("une autre écriture a été posée : %q", got)
	}
}

// Avec la forme canonique d'un hôte, la même écriture autrement est le même
// domaine : 409, pas 422.
func TestR_D5_23_TheSameDomainWrittenDifferentlyIsTheSameDomain(t *testing.T) {
	server := twoMachines(t)
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"})
	for _, spelling := range []string{"APPS.example.ORG", "apps.example.org.", "Apps.Example.Org."} {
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
	set := map[string]any{"base_domain": "apps.example.org"}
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
		"*.apps.example.org":       "machine.base_domain_invalid",
		"https://apps.example.org": "machine.base_domain_invalid",
		"203.0.113.7":              "machine.base_domain_invalid",
		"203-0-113-7.sslip.io":     "base_domain.generic_needs_interface",
		"apps.nip.io":              "base_domain.generic_needs_interface",
		"wiki.exemplé.fr":          "machine.base_domain_invalid",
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
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"}); got.Code != http.StatusOK {
		t.Fatalf("machine connue : %d %s", got.Code, got.Body.String())
	}
	for suffix, body := range map[string]map[string]any{
		baseDomainPath: {"base_domain": "autre.example.org"},
		publicNamePath: {"public_name": "vps-1.example.org"},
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
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, publicNamePath), map[string]any{"public_name": "vps-1.example.org"}); got.Code != http.StatusOK {
		t.Fatalf("poser : %d %s", got.Code, got.Body.String())
	}
	if got := domainOf(t, server, remoteID, "public_name"); got != "vps-1.example.org" {
		t.Errorf("la fiche dit %q", got)
	}
	if got := callAPI(server.Server, http.MethodPut, machinePath(secondRemoteID, publicNamePath), map[string]any{"public_name": "vps-1.example.org"}); got.Code != http.StatusOK {
		t.Errorf("le même nom public sur une seconde machine : %d %s", got.Code, got.Body.String())
	}
	for _, bad := range []string{"203.0.113.7", "*.example.org", "https://vps-1.example.org", "vps-1", "VPS-1.example.org:443"} {
		got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, publicNamePath), map[string]any{"public_name": bad})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "machine.public_name_invalid" {
			t.Errorf("%q : %d %s", bad, got.Code, got.Body.String())
		}
	}
	if got := domainOf(t, server, remoteID, "public_name"); got != "vps-1.example.org" {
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
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"})
	var verdict struct {
		Name  string `json:"name"`
		Valid bool   `json:"valid"`
		Tone  string `json:"tone"`
	}
	decodeAPI(t, callAPI(server.Server, http.MethodPost, check, nil), &verdict)
	if !verdict.Valid || verdict.Tone != "ok" || !strings.HasSuffix(verdict.Name, ".apps.example.org") {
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
	callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "apps.example.org"})
	if got := proposal("machine_id=" + remoteID + "&name=wiki"); got != "wiki.apps.example.org" {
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
	for _, domain := range []string{"apps.example.org", "apps.example.org", "autre.example.org"} {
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
		if event.Details["previous"] == "apps.example.org" && event.Details["base_domain"] == "autre.example.org" {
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
// machine. Il éprouve R-D5-3/R-D5-12 (ARB-49, ARB-117) : l'ordre de chaque
// service porte la route de ses seules adresses, vers sa seule machine. Les
// adresses naissent routed du geste, sur une machine qui porte le proxy.
func TestR_D5_12_TwoAddressesOfOneDomainHaveTheirRouteOnTheirOwnMachineProxy(t *testing.T) {
	server := newTestServer(t)
	first := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	second := connectDeployMachine(t, server, "vps-2", secondRemoteID, "192.0.2.22")
	third := connectDeployMachine(t, server, "vps-3", thirdRemoteID, "192.0.2.23")
	wiki := routedService(t, server, first, remoteID, "wiki", "wiki.example.org")
	docs := routedService(t, server, second, secondRemoteID, "docs", "docs.example.org")

	for _, serviceID := range []string{wiki, docs} {
		sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/actions/deploy", map[string]any{})
		if sent.Code != http.StatusCreated {
			t.Fatalf("deploy %s : %d %s", serviceID, sent.Code, sent.Body.String())
		}
	}
	checkRouteOf(t, nextOrder(t, first), wiki, "wiki.example.org", docs, "docs.example.org")
	checkRouteOf(t, nextOrder(t, second), docs, "docs.example.org", wiki, "wiki.example.org")
	noOrderTo(t, third)
}

// R-D5-12 : une adresse ajoutée sur une machine qui porte le proxy de Kagu
// déployé naît routed, vers l'unité qui écoute un port et ce port ; le
// déploiement suivant porte l'adresse typée et la route (D5 §3).
func TestR_D5_12_AnAddressOnAMachineWithTheProxyIsRouted(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	proxyDeployedOn(t, server, session, remoteID)
	wiki := plainService(t, server, remoteID, "wiki")

	address := addAddressTo(t, server, wiki, "wiki.example.org")
	if address.Kind != directory.AddressRouted || address.UnitName != "app" || address.Port != 80 {
		t.Fatalf("adresse %s vers %q:%d, routed vers app:80 attendu", address.Kind, address.UnitName, address.Port)
	}
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+wiki+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy : %d %s", sent.Code, sent.Body.String())
	}
	params := paramsOf(t, nextOrder(t, session))
	if len(params.Addresses) != 1 || params.Addresses[0].Host != "wiki.example.org" || params.Addresses[0].Unit != "app" || params.Addresses[0].Port != 80 {
		t.Fatalf("adresses de l'ordre %+v, wiki.example.org vers app:80 attendu", params.Addresses)
	}
	if !strings.Contains(params.Route, "Host(`wiki.example.org`)") {
		t.Fatalf("la route ne porte pas l'hôte :\n%s", params.Route)
	}
}

// R-D5-13 : sans proxy déployé sur la machine, l'adresse naît checked, sans
// unité ni port, et le déploiement ne porte ni adresse ni route : proxy absent,
// proxy déclaré mais pas déployé, ou proxy sur une autre machine.
func TestR_D5_13_AnAddressOnAMachineWithoutTheProxyIsChecked(t *testing.T) {
	t.Run("no proxy", func(t *testing.T) {
		server := newTestServer(t)
		session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
		wiki := plainService(t, server, remoteID, "wiki")
		requireCheckedAndUnrouted(t, server, session, wiki, addAddressTo(t, server, wiki, "wiki.example.org"))
	})
	t.Run("proxy not deployed", func(t *testing.T) {
		server := newTestServer(t)
		session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
		proxyDeclaredOn(t, server, remoteID)
		wiki := plainService(t, server, remoteID, "wiki")
		requireCheckedAndUnrouted(t, server, session, wiki, addAddressTo(t, server, wiki, "wiki.example.org"))
	})
	t.Run("proxy on another machine", func(t *testing.T) {
		server := newTestServer(t)
		session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
		second := connectDeployMachine(t, server, "vps-2", secondRemoteID, "192.0.2.22")
		proxyDeployedOn(t, server, second, secondRemoteID)
		wiki := plainService(t, server, remoteID, "wiki")
		requireCheckedAndUnrouted(t, server, session, wiki, addAddressTo(t, server, wiki, "wiki.example.org"))
	})
}

func requireCheckedAndUnrouted(t *testing.T, server *testServer, session *machine.Session, serviceID string, address directory.Address) {
	t.Helper()
	if address.Kind != directory.AddressChecked || address.UnitName != "" || address.Port != 0 {
		t.Fatalf("adresse %s vers %q:%d, checked sans unité ni port attendu", address.Kind, address.UnitName, address.Port)
	}
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy : %d %s", sent.Code, sent.Body.String())
	}
	if params := paramsOf(t, nextOrder(t, session)); len(params.Addresses) != 0 || params.Route != "" {
		t.Fatalf("l'ordre porte %+v et la route %q pour une adresse vérifiée seulement", params.Addresses, params.Route)
	}
}

const thirdRemoteID = "33333333-4444-4555-8666-777777777777"

// connectDeployMachine enrôle et met en ligne une machine qui sait déployer
// et revenir seule (une route exige le filet, R-D5-4).
func connectDeployMachine(t *testing.T, server *testServer, name, id, address string) *machine.Session {
	t.Helper()
	ctx := context.Background()
	enrolled, _ := server.enroll(t, name, id)
	session, err := server.machines.Connect(ctx, enrolled, address, "v0.0.1", "observe,docker.deploy,docker.update", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	storetest.AnnounceKinds(t, server.machines, enrolled.Agent.ID)
	if err := server.machines.NoteRootDir(ctx, session.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
	if err := server.machines.NoteServiceRollbackVersion(ctx, session.AgentID, "1"); err != nil {
		t.Fatal(err)
	}
	return session
}

// proxyDeclaredOn déclare le proxy de Kagu dans « socle » sur la machine, sans
// le déployer.
func proxyDeclaredOn(t *testing.T, server *testServer, machineID string) string {
	t.Helper()
	ctx := context.Background()
	projects, err := server.db.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	baseEnvironment := directory.BaseEnvironmentID(projects)
	if baseEnvironment == "" {
		base, err := server.directory.CreateProject(ctx, directory.ProjectDefinition{Name: directory.BaseProjectName})
		if err != nil {
			t.Fatal(err)
		}
		baseEnvironment = base.Environments[0].ID
	}
	proxy, err := server.directory.CreateService(ctx, directory.ServiceDefinition{
		MachineID: machineID, Name: "proxy", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "proxy",
		Provides: []directory.Capability{directory.CapabilityProxy}, EnvironmentID: baseEnvironment,
		Units: []directory.UnitDefinition{{Name: "proxy", Image: "traefik", Version: "v3.5.3", Ports: []string{"80:80", "443:443"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return proxy.ID
}

// proxyDeployedOn déclare le proxy sur la machine de la session et le déploie
// par un ordre que la machine dit réussi, une fois : sans lui, une adresse n'y
// naît pas routed (R-D5-13).
func proxyDeployedOn(t *testing.T, server *testServer, session *machine.Session, machineID string) {
	t.Helper()
	services, err := server.db.ListDeclaredServices(context.Background(), directory.Filter{MachineID: machineID})
	if err != nil {
		t.Fatal(err)
	}
	if directory.ProxyIsDeployed(services) {
		return
	}
	deployWithVariables(t, server, session, proxyDeclaredOn(t, server, machineID), nil)
}

// plainService déclare un service Compose rangé sur la machine, sans adresse :
// l'unité app écoute le port 80.
func plainService(t *testing.T, server *testServer, machineID, name string) string {
	t.Helper()
	project, err := server.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	request := nextcloudRequest(machineID)
	request.Name, request.ComposeProject, request.EnvironmentID = name, name, project.Environments[0].ID
	created := callAPI(server.Server, http.MethodPost, "/api/directory/services", request)
	if created.Code != http.StatusCreated {
		t.Fatalf("service %s : %d %s", name, created.Code, created.Body.String())
	}
	var service declaredServiceJSON
	decodeAPI(t, created, &service)
	return service.ID
}

// addAddressTo ajoute une adresse par le geste de la personne et rend
// l'adresse écrite, relue en base.
func addAddressTo(t *testing.T, server *testServer, serviceID, host string) directory.Address {
	t.Helper()
	added := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/addresses", map[string]any{"host": host})
	if added.Code != http.StatusCreated {
		t.Fatalf("address %s : %d %s", host, added.Code, added.Body.String())
	}
	addresses, err := server.db.ListAddresses(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if address.Host == host {
			return address
		}
	}
	t.Fatalf("%s absent de %+v", host, addresses)
	return directory.Address{}
}

// routedService déclare un service Compose rangé sur une machine qui porte le
// proxy déployé, et lui ajoute une adresse par le geste : elle naît routed vers
// son unité app (R-D5-12), sans ligne semée.
func routedService(t *testing.T, server *testServer, session *machine.Session, machineID, name, host string) string {
	t.Helper()
	proxyDeployedOn(t, server, session, machineID)
	id := plainService(t, server, machineID, name)
	if address := addAddressTo(t, server, id, host); address.Kind != directory.AddressRouted {
		t.Fatalf("l'adresse de %s est %s, routed attendu", name, address.Kind)
	}
	return id
}

// checkRouteOf : l'ordre déploie le service, sa route porte son hôte et aucun
// octet de l'autre service (ni son hôte, ni son identifiant).
func checkRouteOf(t *testing.T, order agentwire.OrderBody, serviceID, host, otherID, otherHost string) {
	t.Helper()
	var params agentwire.DockerParams
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatal(err)
	}
	if order.Kind != agentwire.KindDockerDeploy || params.ServiceID != serviceID {
		t.Fatalf("ordre %s pour %s, docker.deploy de %s attendu", order.Kind, params.ServiceID, serviceID)
	}
	if len(params.Addresses) != 1 || params.Addresses[0].Host != host {
		t.Errorf("adresses %+v, %s seule attendue", params.Addresses, host)
	}
	if !strings.Contains(params.Route, "Host(`"+host+"`)") {
		t.Errorf("la route ne porte pas %s :\n%s", host, params.Route)
	}
	if strings.Contains(params.Route, otherHost) || strings.Contains(params.Route, otherID) {
		t.Errorf("la route de %s porte l'autre service :\n%s", serviceID, params.Route)
	}
}

// noOrderTo : la machine qui ne porte aucun des deux services ne reçoit rien.
func noOrderTo(t *testing.T, session *machine.Session) {
	t.Helper()
	quiet := time.NewTimer(500 * time.Millisecond)
	defer quiet.Stop()
	for {
		select {
		case event := <-session.Events():
			if event.Name == agentwire.EventOrder {
				t.Fatalf("un ordre est parti vers une troisième machine : %s", event.Data)
			}
		case <-quiet.C:
			return
		}
	}
}
