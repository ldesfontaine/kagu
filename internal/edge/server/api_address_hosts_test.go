package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// Un hôte pour un service, l'hôte de l'interface réservé (R-D5-16, R-ADR-8),
// jugés au serveur pour une personne comme pour un jeton. Les tests ne lisent
// que l'API : ni SQL, ni symbole du composant.

const (
	addAddressVerb    = "service.address.add"
	removeAddressVerb = "service.address.remove"
	// addAddressRoute : le corps est {"host": "...", "path": "/..."} ; 201
	// avec {"id": "..."} pour une personne.
	addAddressRoute = "/api/directory/services/{id}/addresses"
	// removeAddressRoute : {address} est l'identifiant rendu à l'ajout.
	removeAddressRoute = "/api/directory/services/{id}/addresses/{address}"

	reservedInterfaceHost = "kagu.example.org"
	foreignHost           = "x.autre-domaine.example.org"

	keyHostReserved = "address.host_reserved"
	keyHostTaken    = "address.host_taken"
)

// addressBench : deux services sur une machine distante, un serveur dont
// public_url est l'interface, et l'accès par Host de l'interface.
type addressBench struct {
	*testServer
	wiki string
	site string
}

func newAddressBench(t *testing.T, publicURL string) *addressBench {
	t.Helper()
	server := newTestServer(t, func(options *Options) { options.PublicURL = publicURL })
	server.enroll(t, "vps-paris-1", remoteID)
	declare := func(name string) string {
		created, err := server.directory.CreateService(context.Background(), directory.ServiceDefinition{
			MachineID: remoteID, Name: name, Nature: directory.NatureApplication, Origin: directory.OriginContainer,
			Units: []directory.UnitDefinition{{Name: name, Image: "traefik/whoami", Version: "v1.10", ContainerName: name}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	return &addressBench{testServer: server, wiki: declare("wiki"), site: declare("site")}
}

// call joue une requête par le Host de l'interface : sans bearer, c'est la
// session de la personne ; avec, c'est un jeton.
func (b *addressBench) call(method, path, bearer, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Host = hostOfURL(b.publicURL)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	recorder := httptest.NewRecorder()
	b.Server.ServeHTTP(recorder, request)
	return recorder
}

func hostOfURL(rawURL string) string {
	_, rest, _ := strings.Cut(rawURL, "://")
	host, _, _ := strings.Cut(rest, "/")
	return host
}

func (b *addressBench) addPath(serviceID string) string {
	return strings.Replace(addAddressRoute, "{id}", serviceID, 1)
}

// add pose une adresse comme une personne ; bearer vide.
func (b *addressBench) add(serviceID, bearer, host, path string) *httptest.ResponseRecorder {
	return b.call(http.MethodPost, b.addPath(serviceID), bearer, `{"host":"`+host+`","path":"`+path+`"}`)
}

// tokenFor tire un jeton qui porte service.address.add. Le verbe est au
// registre avec ce ticket : sans lui, tout ce qui suit échoue d'abord ici.
func (b *addressBench) tokenFor(t *testing.T) string {
	t.Helper()
	if _, registered := verb.Default.Lookup(addAddressVerb); !registered {
		t.Fatalf("%s n'est pas au registre des verbes", addAddressVerb)
	}
	bearer, _ := b.issueWriteToken(t, "agent", addAddressVerb)
	return bearer
}

// addressesOf lit les adresses d'un service par la fiche (T07-04 : addresses[]).
func (b *addressBench) addressesOf(t *testing.T, serviceID string) []string {
	t.Helper()
	got := b.call(http.MethodGet, "/api/directory/services/"+serviceID, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("fiche du service : %d %s", got.Code, got.Body.String())
	}
	var sheet struct {
		Addresses []struct {
			Host string `json:"host"`
			Path string `json:"path"`
		} `json:"addresses"`
	}
	decodeAPI(t, got, &sheet)
	lines := []string{}
	for _, address := range sheet.Addresses {
		lines = append(lines, address.Host+address.Path)
	}
	return lines
}

func (b *addressBench) requireNoAddress(t *testing.T, label string) {
	t.Helper()
	for _, id := range []string{b.wiki, b.site} {
		if lines := b.addressesOf(t, id); len(lines) != 0 {
			t.Errorf("%s : une adresse a été écrite malgré le refus : %v", label, lines)
		}
	}
}

func (b *addressBench) requireRefused(t *testing.T, label string, got *httptest.ResponseRecorder, key string) {
	t.Helper()
	if got.Code != http.StatusConflict || errorCode(t, got) != key {
		t.Errorf("%s : %d %s, 409 %s attendu", label, got.Code, got.Body.String(), key)
	}
}

func (b *addressBench) requireNoPendingRequest(t *testing.T, label string) {
	t.Helper()
	pending, err := b.requests.ListPending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%s : %d demande(s) déposée(s), aucune attendue (un refus de nom ne se confirme pas)", label, len(pending))
	}
}

// Garde : le banc atteint l'API par le Host de l'interface, avec une session.
// Si elle échoue, ce n'est pas la règle qui est fausse : c'est le banc.
func TestAddressBench_ReachesTheAPIByTheInterfaceHost(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if got := b.call(http.MethodGet, "/api/directory/services/"+b.wiki, "", ""); got.Code != http.StatusOK {
		t.Fatalf("le banc n'atteint pas l'API : %d %s", got.Code, got.Body.String())
	}
}

// --- L'hôte de l'interface est réservé, quel que soit le chemin ---

func TestR_D5_16_TheInterfaceHostIsReservedWhateverThePath(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	for _, path := range []string{"/", "/join", "/api/auth", "/api", "/admin/", "/a/b/c", "/%6Aoin"} {
		b.requireRefused(t, "personne, "+path, b.add(b.wiki, "", reservedInterfaceHost, path), keyHostReserved)
	}
	b.requireNoAddress(t, "personne")
}

// La même règle, sous toutes les écritures ASCII du même nom (casse, point
// final, port, punycode) : une seule forme canonique les compare.
func TestR_D5_16_TheInterfaceHostIsReservedInEveryForm(t *testing.T) {
	cases := []struct{ publicURL, host string }{
		{"https://kagu.example.org", "KAGU.example.org"},
		{"https://kagu.example.org", "kagu.example.org."},
		{"https://kagu.example.org", "Kagu.Example.ORG."},
		{"https://kagu.example.org", "kagu.example.org:443"},
		{"https://KAGU.example.org/", "kagu.example.org"},
		{"https://kagu.example.org:8443/ui", "kagu.example.org"},
		// Un nom accentué s'écrit en xn-- : les deux écritures ASCII se comparent.
		{"https://xn--t-9fab.example.org", "XN--T-9FAB.EXAMPLE.ORG."},
	}
	for _, c := range cases {
		b := newAddressBench(t, c.publicURL)
		b.requireRefused(t, c.publicURL+" / "+c.host, b.add(b.wiki, "", c.host, "/join"), keyHostReserved)
		b.requireNoAddress(t, c.publicURL+" / "+c.host)
	}
}

// Une adresse qui n'est pas un nom (chemin, schéma, port, identifiants) n'est
// jamais écrite : la forme canonique est vide, l'ajout est refusé. Aucune clé
// n'est imposée (point ouvert 3) ; le refus est un 400, 409 ou 422 (jamais un 5xx, jamais le 404 d'une route absente), et n'écrit rien.
func TestR_D5_16_WhatIsNotAHostNameIsNeverWritten(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	for _, host := range []string{
		"", " ", ".", "a..b.example.org", "https://wiki.example.org", "wiki.example.org/admin", "user@wiki.example.org",
		"wiki.example.org\\n", "wi ki.example.org", "*.example.org", "-wiki.example.org",
		// Un nom non ASCII n'a pas de forme : il s'écrit en xn-- (ARB-49, D).
		"été.example.org", "ÉTÉ.EXAMPLE.ORG.", "ｗｉｋｉ.example.org", "wiki。example。org",
	} {
		got := b.add(b.wiki, "", host, "/")
		// 404 : la route manque ; ce n'est pas un refus du nom.
		if got.Code != http.StatusBadRequest && got.Code != http.StatusUnprocessableEntity && got.Code != http.StatusConflict {
			t.Errorf("hôte %q : %d %s, un refus (400, 409 ou 422) attendu", host, got.Code, got.Body.String())
		}
	}
	b.requireNoAddress(t, "hôtes invalides")
}

// Par jeton, le refus du nom vient avant le niveau : 409 et aucune demande à
// confirmer (D5 §8, « sans demande ; l'audit garde le refus »).
func TestR_ADR_8_ATokenCannotTakeTheInterfaceHostEither(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	bearer := b.tokenFor(t)
	for _, host := range []string{reservedInterfaceHost, "KAGU.example.org.", "kagu.example.org:443"} {
		for _, path := range []string{"/", "/join", "/api/auth"} {
			b.requireRefused(t, "jeton, "+host+path, b.add(b.wiki, bearer, host, path), keyHostReserved)
		}
	}
	b.requireNoPendingRequest(t, "jeton, hôte de l'interface")
	b.requireNoAddress(t, "jeton, hôte de l'interface")
}

// --- Un hôte, un service ---

func TestR_D5_16_AHostBelongsToOneService(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if got := b.add(b.wiki, "", "wiki.example.org", "/"); got.Code != http.StatusCreated {
		t.Fatalf("le premier service prend le nom : %d %s", got.Code, got.Body.String())
	}
	// Le même service peut poser d'autres chemins sur son nom.
	if got := b.add(b.wiki, "", "wiki.example.org", "/admin"); got.Code != http.StatusCreated {
		t.Fatalf("le même service, un autre chemin : %d %s", got.Code, got.Body.String())
	}
	// Un autre service n'a aucun chemin de ce nom, ni libre ni pris.
	for _, path := range []string{"/", "/admin", "/autre", "/api"} {
		b.requireRefused(t, "site, wiki.example.org"+path, b.add(b.site, "", "wiki.example.org", path), keyHostTaken)
	}
	if lines := b.addressesOf(t, b.site); len(lines) != 0 {
		t.Errorf("le second service a une adresse sur le nom d'un autre : %v", lines)
	}
	if lines := b.addressesOf(t, b.wiki); len(lines) != 2 {
		t.Errorf("le premier service a perdu une adresse : %v", lines)
	}
}

func TestR_D5_16_ATakenHostIsTakenInEveryForm(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if got := b.add(b.wiki, "", "wiki.example.org", "/"); got.Code != http.StatusCreated {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	for _, host := range []string{"WIKI.example.org", "wiki.example.org.", "Wiki.Example.ORG."} {
		b.requireRefused(t, host, b.add(b.site, "", host, "/admin"), keyHostTaken)
	}
	if lines := b.addressesOf(t, b.site); len(lines) != 0 {
		t.Errorf("le second service a une adresse : %v", lines)
	}
}

// Deux noms voisins ne se prennent pas l'un l'autre.
func TestR_D5_16_ANeighbourNameIsNotTaken(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if got := b.add(b.wiki, "", "wiki.example.org", "/"); got.Code != http.StatusCreated {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	for _, host := range []string{"wiki-2.example.org", "api.wiki.example.org", "wiki-autre.example.org", "xwiki.example.org", "kagu2.example.org"} {
		if got := b.add(b.site, "", host, "/"); got.Code != http.StatusCreated {
			t.Errorf("%s : %d %s, 201 attendu (un autre nom)", host, got.Code, got.Body.String())
		}
	}
}

func TestR_ADR_8_ATokenCannotTakeAnotherServicesHost(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if got := b.add(b.wiki, "", "wiki.example.org", "/"); got.Code != http.StatusCreated {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	bearer := b.tokenFor(t)
	for _, host := range []string{"wiki.example.org", "WIKI.example.org."} {
		b.requireRefused(t, "jeton, "+host+"/admin", b.add(b.site, bearer, host, "/admin"), keyHostTaken)
	}
	b.requireNoPendingRequest(t, "jeton, hôte d'un autre service")
}

// La base juge la course : deux services qui prennent le même nom au même
// instant n'en font pas deux propriétaires (address_hosts.host est la clé
// primaire ; le refus perdant est address.host_taken, jamais un 500).
func TestR_D5_16_TwoServicesRacingForAHostGetOneWinner(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	const rounds = 8
	for round := 0; round < rounds; round++ {
		host := "course-" + string(rune('a'+round)) + ".example.org"
		results := make([]*httptest.ResponseRecorder, 2)
		var wg sync.WaitGroup
		for i, service := range []string{b.wiki, b.site} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = b.add(service, "", host, "/")
			}()
		}
		wg.Wait()
		created, taken := 0, 0
		for _, got := range results {
			switch {
			case got.Code == http.StatusCreated:
				created++
			case got.Code == http.StatusConflict && errorCode(t, got) == keyHostTaken:
				taken++
			default:
				t.Errorf("%s : %d %s, 201 ou 409 %s attendu", host, got.Code, got.Body.String(), keyHostTaken)
			}
		}
		if created != 1 || taken != 1 {
			t.Errorf("%s : %d créée(s), %d refusée(s), une de chaque attendue", host, created, taken)
		}
	}
}

// Retirer la dernière adresse d'un nom le rend libre ; tant qu'il en reste une,
// il reste pris.
func TestR_D5_16_AHostIsFreedWithItsLastAddress(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	idOf := func(got *httptest.ResponseRecorder) string {
		t.Helper()
		var created struct {
			ID string `json:"id"`
		}
		if got.Code != http.StatusCreated {
			t.Fatalf("%d %s", got.Code, got.Body.String())
		}
		decodeAPI(t, got, &created)
		return created.ID
	}
	root, admin := idOf(b.add(b.wiki, "", "wiki.example.org", "/")), idOf(b.add(b.wiki, "", "wiki.example.org", "/admin"))
	remove := func(id string) *httptest.ResponseRecorder {
		path := strings.NewReplacer("{id}", b.wiki, "{address}", id).Replace(removeAddressRoute)
		return b.call(http.MethodDelete, path, "", "")
	}
	if got := remove(root); got.Code != http.StatusNoContent && got.Code != http.StatusOK {
		t.Fatalf("retirer la première : %d %s", got.Code, got.Body.String())
	}
	b.requireRefused(t, "il reste /admin", b.add(b.site, "", "wiki.example.org", "/"), keyHostTaken)
	if got := remove(admin); got.Code != http.StatusNoContent && got.Code != http.StatusOK {
		t.Fatalf("retirer la dernière : %d %s", got.Code, got.Body.String())
	}
	if got := b.add(b.site, "", "wiki.example.org", "/"); got.Code != http.StatusCreated {
		t.Errorf("le nom est libre : %d %s, 201 attendu", got.Code, got.Body.String())
	}
}

// --- Niveau 2 par jeton, hors du domaine de base (T07-06 pose le domaine :
// d'ici là, tout ajout par jeton est de niveau 2) ---

// setBaseDomain pose le domaine de base de la machine des services, comme la
// personne.
func (b *addressBench) setBaseDomain(t *testing.T, baseDomain string) {
	t.Helper()
	got := b.call(http.MethodPut, "/api/machines/"+remoteID+"/base-domain", "", `{"base_domain":"`+baseDomain+`"}`)
	if got.Code != http.StatusOK {
		t.Fatalf("poser le domaine de base : %d %s", got.Code, got.Body.String())
	}
}

// R-D5-16 : sous le domaine de base de la machine du service, un jeton écrit
// l'adresse (niveau 1, 201 et sa réponse reformulée) ; la personne a posé
// l'enregistrement générique, la demande n'apprendrait rien.
func TestR_D5_16_ATokenAddsAnAddressUnderTheBaseDomainAtLevelOne(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	b.setBaseDomain(t, "apps.example.org")
	bearer := b.tokenFor(t)
	got := b.add(b.wiki, bearer, "Wiki.Apps.Example.org.", "/")
	if got.Code < 200 || got.Code > 299 || got.Code == http.StatusAccepted {
		t.Fatalf("sous le domaine de base : %d %s, une écriture attendue", got.Code, got.Body.String())
	}
	var reply verbReplyJSON
	decodeAPI(t, got, &reply)
	if reply.State != "done" || reply.ReverseWith != removeAddressVerb {
		t.Errorf("réponse %+v : done, défait par %s attendu", reply, removeAddressVerb)
	}
	if lines := b.addressesOf(t, b.wiki); len(lines) != 1 || lines[0] != "wiki.apps.example.org/" {
		t.Errorf("adresses : %v", lines)
	}
}

// Ce qui n'est pas strictement sous le domaine reste une demande : le domaine
// lui-même, un suffixe sans point, un domaine de base vide.
func TestR_D5_16_WhatIsNotUnderTheBaseDomainStaysARequest(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	bearer := b.tokenFor(t)
	requireAddressRequest(t, "base vide", b.add(b.wiki, bearer, "wiki.apps.example.org", "/"))
	b.setBaseDomain(t, "apps.example.org")
	for _, host := range []string{"apps.example.org", "evilapps.example.org", "wiki.apps.example.org.evil.example.net"} {
		requireAddressRequest(t, host, b.add(b.wiki, bearer, host, "/"))
	}
	b.requireNoAddress(t, "avant confirmation")
}

func TestR_D5_16_AnAddressOutsideTheBaseDomainDepositsARequest(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	bearer := b.tokenFor(t)
	got := b.add(b.wiki, bearer, foreignHost, "/")
	reply := requireAddressRequest(t, "jeton, "+foreignHost, got)
	if reply.Verb != addAddressVerb {
		t.Errorf("la demande porte le verbe %q, %q attendu", reply.Verb, addAddressVerb)
	}
	b.requireNoAddress(t, "avant confirmation")

	confirm := b.call(http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", "", "")
	if confirm.Code < 200 || confirm.Code > 299 {
		t.Fatalf("confirmer : %d %s", confirm.Code, confirm.Body.String())
	}
	if lines := b.addressesOf(t, b.wiki); len(lines) != 1 || lines[0] != foreignHost+"/" {
		t.Errorf("après confirmation : %v, [%s/] attendu", lines, foreignHost)
	}
	// Le nom confirmé est pris comme les autres.
	b.requireRefused(t, "après confirmation", b.add(b.site, "", foreignHost, "/"), keyHostTaken)
}

// Confirmer rejoue l'ajout : le nom est jugé de nouveau à cet instant. Un nom
// pris entre la demande et la confirmation n'est pas posé.
func TestR_D5_16_AConfirmationIsJudgedAgainOnTheHostAsItIsThen(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	bearer := b.tokenFor(t)
	reply := requireAddressRequest(t, "jeton", b.add(b.wiki, bearer, foreignHost, "/"))

	if got := b.add(b.site, "", "X.Autre-Domaine.example.org.", "/"); got.Code != http.StatusCreated {
		t.Fatalf("la personne prend le nom entre-temps : %d %s", got.Code, got.Body.String())
	}
	confirm := b.call(http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", "", "")
	b.requireRefused(t, "confirmation après la prise du nom", confirm, keyHostTaken)
	if lines := b.addressesOf(t, b.wiki); len(lines) != 0 {
		t.Errorf("la confirmation a posé %v malgré le refus", lines)
	}
}

// --- host.go : l'hôte de public_url et le Host d'une requête, même forme ---

func TestR_D5_16_TheKnownHostIsJudgedByTheSameForm(t *testing.T) {
	server := newTestServer(t)
	server.publicURL = "https://xn--t-9fab.example.org"
	for _, host := range []string{"xn--t-9fab.example.org", "XN--T-9FAB.EXAMPLE.ORG:443", "xn--t-9fab.example.org."} {
		request := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		request.Host = host
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Errorf("Host %q : %d, le nom de public_url attendu (même forme)", host, recorder.Code)
		}
	}
	// Pas d'ouverture de trop : un autre nom, ou un nom non ASCII (sans forme),
	// reste inconnu sur une route de l'API qui juge le Host.
	for _, host := range []string{"xn--t-9fac.example.org", "été.example.org"} {
		other := httptest.NewRequest(http.MethodGet, "/api/nope", nil)
		other.Host = host
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, other)
		if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != codeHost {
			t.Errorf("Host %q : %d %s, 403 %s attendu", host, recorder.Code, recorder.Body.String(), codeHost)
		}
	}
}

// requireAddressRequest : 202 et la demande d'un ajout d'adresse, rien d'écrit.
func requireAddressRequest(t *testing.T, label string, got *httptest.ResponseRecorder) verbRequestReplyJSON {
	t.Helper()
	if got.Code != http.StatusAccepted {
		t.Fatalf("%s: %d %s, want 202", label, got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != addAddressVerb || reply.RequestID == "" || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
	return reply
}

// --- Ce que la 065 a laissé : une adresse sur l'hôte de l'interface ---

// Une adresse née avant que l'hôte soit réservé (la 065 donne une adresse à
// chaque public_url) reste en base, jamais retirée par serve : elle est une
// ligne « à traiter » du genre address_on_interface, que le serveur calcule
// avec l'hôte de public_url qu'il a lu au démarrage. Une adresse sur un autre
// nom n'en est pas une.
func TestR_ADR_8_AnAddressOnTheInterfaceHostIsAnAttentionLineNeverRemoved(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	onInterface := storetest.InsertAddress(t, b.db, b.wiki, "kagu.example.org")
	storetest.InsertAddress(t, b.db, b.site, "site.example.org")

	var lines []attentionLineJSON
	for _, line := range b.attentionLines(t) {
		if line.Kind == "address_on_interface" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || lines[0].Object.Type != "address" || lines[0].Object.ID != onInterface || lines[0].Screen == "" {
		t.Fatalf("lignes address_on_interface %+v, l'adresse sur kagu.example.org attendue", lines)
	}
	if got := b.addressesOf(t, b.wiki); len(got) != 1 {
		t.Errorf("l'adresse a été retirée : %v", got)
	}
	// Sans public_url, aucun hôte n'est réservé : aucune ligne.
	free := newAddressBench(t, "")
	storetest.InsertAddress(t, free.db, free.wiki, "kagu.example.org")
	for _, line := range free.attentionLines(t) {
		if line.Kind == "address_on_interface" {
			t.Errorf("une ligne sans hôte réservé : %+v", line)
		}
	}
}

// --- Les deux refus sont déclarés une fois, avec leur clé ---

// refusal.Conflict déclare address.host_reserved et address.host_taken (un
// refus de l'état présent : le même ajout passerait sur un autre nom). Que
// chaque clé ait son texte dans fr et en, TestRefusals_KeysExistInEveryCatalog
// le tient déjà ; ici, qu'elles existent, une seule fois chacune.
func TestR_D5_16_TheTwoRefusalsAreDeclaredOnce(t *testing.T) {
	seen := map[string]int{}
	for _, declared := range declaredRefusalKeys(t, moduleRoot()) {
		seen[declared.key]++
	}
	for _, key := range []string{keyHostReserved, keyHostTaken} {
		if seen[key] != 1 {
			t.Errorf("%s est déclaré %d fois, une seule attendue (refusal.Conflict, dans internal/domain/directory)", key, seen[key])
		}
	}
}

// Une adresse se retire par son propre service : l'identifiant d'une adresse
// d'un autre service n'est pas trouvé, et rien n'est retiré (jeton comme
// personne).
func TestR_D5_16_AnAddressIsRemovedOnlyThroughItsOwnService(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	created := b.add(b.wiki, "", "wiki.example.org", "/")
	if created.Code != http.StatusCreated {
		t.Fatalf("%d %s", created.Code, created.Body.String())
	}
	var address struct {
		ID string `json:"id"`
	}
	decodeAPI(t, created, &address)
	path := strings.NewReplacer("{id}", b.site, "{address}", address.ID).Replace(removeAddressRoute)
	bearer, _ := b.issueWriteToken(t, "agent", removeAddressVerb)
	for label, token := range map[string]string{"personne": "", "jeton": bearer} {
		if got := b.call(http.MethodDelete, path, token, ""); got.Code != http.StatusNotFound {
			t.Errorf("%s : %d %s, 404 attendu", label, got.Code, got.Body.String())
		}
	}
	if lines := b.addressesOf(t, b.wiki); len(lines) != 1 {
		t.Errorf("l'adresse a été retirée par un autre service : %v", lines)
	}
}

// --- Un hôte protégé ne se touche pas au niveau 1 (R-D5-16, R-D5-21, ARB-ETAPE-T07) ---

const protectedWikiHost = "wiki.apps.example.org"

// protectedWiki pose, comme la personne l'a fait, un « / » sous le SSO sur
// wiki.apps.example.org, sous le domaine de base ; rend l'identifiant de cette
// adresse. Le SSO est semé en base : la protection n'est pas ce qu'on éprouve.
func (b *addressBench) protectedWiki(t *testing.T) string {
	t.Helper()
	b.setBaseDomain(t, "apps.example.org")
	got := b.add(b.wiki, "", protectedWikiHost, "/")
	if got.Code != http.StatusCreated {
		t.Fatalf("adresse de départ : %d %s", got.Code, got.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	decodeAPI(t, got, &created)
	addresses, err := b.db.ListAddresses(context.Background(), b.wiki)
	if err != nil || len(addresses) != 1 {
		t.Fatalf("adresses %+v, %v", addresses, err)
	}
	protected := addresses[0]
	protected.SSO = true
	if err := b.db.UpdateAddressProtection(context.Background(), protected); err != nil {
		t.Fatal(err)
	}
	return protected.ID
}

func (b *addressBench) removeToken(t *testing.T) string {
	t.Helper()
	bearer, _ := b.issueWriteToken(t, "agent-remove", addAddressVerb, removeAddressVerb)
	return bearer
}

func (b *addressBench) remove(serviceID, addressID, bearer string) *httptest.ResponseRecorder {
	path := strings.NewReplacer("{id}", serviceID, "{address}", addressID).Replace(removeAddressRoute)
	return b.call(http.MethodDelete, path, bearer, "")
}

func (b *addressBench) requireRequestFor(t *testing.T, label string, got *httptest.ResponseRecorder, wantVerb string) {
	t.Helper()
	if got.Code != http.StatusAccepted {
		t.Fatalf("%s: %d %s, want 202", label, got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != wantVerb || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
}

func (b *addressBench) requireAddressesOf(t *testing.T, label, serviceID string, want ...string) {
	t.Helper()
	if lines := b.addressesOf(t, serviceID); !slices.Equal(lines, want) {
		t.Errorf("%s : adresses %v, %v attendu", label, lines, want)
	}
}

// R-D5-21 : un chemin nu sur un hôte dont une adresse est au SSO passerait
// devant elle (le plus long gagne) : par jeton, même sous le domaine de base,
// c'est une demande, et rien n'est écrit. La carte dit l'hôte, le chemin et ce
// qui protège.
func TestR_D5_21_ATokenAddingAPathOnAProtectedHostDepositsARequest(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	b.protectedWiki(t)
	bearer := b.tokenFor(t)

	b.requireRequestFor(t, "chemin sur l'hôte protégé", b.add(b.wiki, bearer, "Wiki.Apps.Example.org.", "/admin"), addAddressVerb)
	b.requireAddressesOf(t, "avant confirmation", b.wiki, protectedWikiHost+"/")

	pending := b.pendingRequests(t)
	if len(pending) != 1 {
		t.Fatalf("%d demande(s), une attendue", len(pending))
	}
	want := []verbRequestFieldJSON{
		{Name: "host", Label: "Hôte", Value: "Wiki.Apps.Example.org."}, {Name: "path", Label: "Chemin", Value: "/admin"},
		{Name: "protected_address", Label: "Adresse protégée", Value: protectedWikiHost + "/"},
		{Name: "protected_by", Label: "Protégé par", Value: "le SSO de la machine"},
	}
	if !slices.Equal(pending[0].Fields, want) {
		t.Errorf("carte %+v, %+v attendu", pending[0].Fields, want)
	}
}

// R-D5-21 : toute adresse d'un service mène à la même unité ; un autre hôte
// nu sous le domaine de base est la même porte qu'un chemin nu. Par jeton :
// une demande, et la carte dit quelle adresse protège.
func TestR_D5_21_ATokenAddingAnotherHostOfAProtectedServiceDepositsARequest(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	b.protectedWiki(t)
	bearer := b.tokenFor(t)

	b.requireRequestFor(t, "autre hôte du service protégé", b.add(b.wiki, bearer, "files.apps.example.org", "/"), addAddressVerb)
	b.requireAddressesOf(t, "avant confirmation", b.wiki, protectedWikiHost+"/")

	pending := b.pendingRequests(t)
	if len(pending) != 1 {
		t.Fatalf("%d demande(s), une attendue", len(pending))
	}
	want := []verbRequestFieldJSON{
		{Name: "host", Label: "Hôte", Value: "files.apps.example.org"}, {Name: "path", Label: "Chemin", Value: "/"},
		{Name: "protected_address", Label: "Adresse protégée", Value: protectedWikiHost + "/"},
		{Name: "protected_by", Label: "Protégé par", Value: "le SSO de la machine"},
	}
	if !slices.Equal(pending[0].Fields, want) {
		t.Errorf("carte %+v, %+v attendu", pending[0].Fields, want)
	}
}

// Négatifs : un autre service sous le domaine de base reste au niveau 1, et la
// personne connectée n'est pas touchée.
func TestR_D5_21_AProtectedServiceDoesNotCloseTheOthersNorThePerson(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	b.protectedWiki(t)
	bearer := b.tokenFor(t)

	if got := b.add(b.site, bearer, "site.apps.example.org", "/"); got.Code != http.StatusOK && got.Code != http.StatusCreated {
		t.Errorf("hôte voisin non protégé : %d %s, une écriture attendue", got.Code, got.Body.String())
	}
	if got := b.add(b.wiki, "", protectedWikiHost, "/admin"); got.Code != http.StatusCreated {
		t.Errorf("la personne : %d %s, 201 attendu", got.Code, got.Body.String())
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Errorf("%d demande(s) déposée(s), aucune attendue", len(pending))
	}
}

// R-D5-21 : retirer l'adresse protégée la rendrait nue au déploiement
// suivant ; retirer une autre adresse du service aussi (même hôte ou non),
// pour le même effet de porte. Dans les deux cas : une demande, la ligne reste.
func TestR_D5_21_ATokenRemovingAProtectedAddressDepositsARequest(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	protectedID := b.protectedWiki(t)
	if got := b.add(b.wiki, "", protectedWikiHost, "/admin"); got.Code != http.StatusCreated {
		t.Fatalf("le chemin de la personne : %d %s", got.Code, got.Body.String())
	}
	if got := b.add(b.wiki, "", "files.apps.example.org", "/"); got.Code != http.StatusCreated {
		t.Fatalf("l'autre hôte de la personne : %d %s", got.Code, got.Body.String())
	}
	bearer := b.removeToken(t)

	b.requireRequestFor(t, "adresse protégée", b.remove(b.wiki, protectedID, bearer), removeAddressVerb)
	var neighbour, otherHost string
	addresses, err := b.db.ListAddresses(context.Background(), b.wiki)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if address.Path == "/admin" {
			neighbour = address.ID
		}
		if address.Host == "files.apps.example.org" {
			otherHost = address.ID
		}
	}
	b.requireRequestFor(t, "adresse d'un autre hôte du service", b.remove(b.wiki, otherHost, bearer), removeAddressVerb)
	b.requireRequestFor(t, "autre adresse de l'hôte protégé", b.remove(b.wiki, neighbour, bearer), removeAddressVerb)
	b.requireAddressesOf(t, "avant confirmation", b.wiki, "files.apps.example.org/", protectedWikiHost+"/", protectedWikiHost+"/admin")

	pending := b.pendingRequests(t)
	if len(pending) != 3 {
		t.Fatalf("%d demande(s), trois attendues", len(pending))
	}
	for _, request := range pending {
		names := map[string]string{}
		for _, field := range request.Fields {
			names[field.Name] = field.Value
		}
		if names["host"] == "" || names["path"] == "" || names["protected_address"] != protectedWikiHost+"/" || names["protected_by"] != "le SSO de la machine" {
			t.Errorf("carte %+v : hôte, chemin et protection attendus", request.Fields)
		}
	}
}

// Négatifs : le retrait d'une adresse d'un service non protégé reste au niveau 1,
// celui d'une adresse inconnue est un 404 sans demande, la personne retire
// l'adresse protégée sans demande.
func TestR_D5_21_RemovingWhatIsNotProtectedStaysLevelOne(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	protectedID := b.protectedWiki(t)
	bearer := b.removeToken(t)

	open := b.add(b.site, "", "site.apps.example.org", "/")
	var created struct {
		ID string `json:"id"`
	}
	decodeAPI(t, open, &created)
	if got := b.remove(b.site, created.ID, bearer); got.Code != http.StatusOK && got.Code != http.StatusNoContent {
		t.Errorf("hôte non protégé : %d %s, une écriture attendue", got.Code, got.Body.String())
	}
	if got := b.remove(b.wiki, "adr_none", bearer); got.Code != http.StatusNotFound {
		t.Errorf("adresse inconnue : %d %s, 404 attendu", got.Code, got.Body.String())
	}
	if got := b.remove(b.site, protectedID, bearer); got.Code != http.StatusNotFound {
		t.Errorf("adresse d'un autre service : %d %s, 404 attendu", got.Code, got.Body.String())
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Errorf("%d demande(s) déposée(s), aucune attendue", len(pending))
	}
	if got := b.remove(b.wiki, protectedID, ""); got.Code != http.StatusNoContent && got.Code != http.StatusOK {
		t.Errorf("la personne : %d %s", got.Code, got.Body.String())
	}
}
