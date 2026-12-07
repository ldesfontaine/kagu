package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// T07-10 : un proxy déjà en place (D5, rubrique 9, PR 8). Les ports 80 et 443
// sont pris par un proxy que Kagu n'a pas posé : rien n'est déployé, l'adresse
// est `checked`, la fiche du service donne la route à coller dans sa langue
// (R-ADR-6, R-D5-13). La forme JSON de `route`, les clés de catalogue et le
// nom des formes sont proposés (PREP-T07-10.md §2.3).

// pastedRoute : ce que la fiche d'un service rend d'une adresse vérifiée
// seulement. reason : « » (rendue), « port_unknown » (l'adresse n'a pas de
// port), « unsafe » (un nom que le texte ne porterait pas sans risque).
type pastedRoute struct {
	Proxy  string `json:"proxy"` // traefik, nginx, caddy, unknown
	Host   string `json:"host"`
	Path   string `json:"path"`
	Target string `json:"target"`
	Reason string `json:"reason"`
	Forms  []struct {
		Form string `json:"form"` // file, labels, server, site
		Text string `json:"text"`
	} `json:"forms"`
	Notes []struct {
		Key  string            `json:"key"`
		Args map[string]string `json:"args"`
	} `json:"notes"`
}

type sheetWithRoutes struct {
	Addresses []struct {
		ID    string       `json:"id"`
		Host  string       `json:"host"`
		Kind  string       `json:"kind"`
		Route *pastedRoute `json:"route"`
	} `json:"addresses"`
}

func (r pastedRoute) text(form string) (string, bool) {
	for _, one := range r.Forms {
		if one.Form == form {
			return one.Text, true
		}
	}
	return "", false
}

// proxyBench : une machine distante qui porte un proxy en place et le service
// « wiki » (conteneur wiki-app, port 8080) avec une adresse vérifiée.
type proxyBench struct {
	*installBench
	serviceID string
}

// holdPorts : l'agent dit que ces ports TCP écoutent sur toutes les adresses ;
// sans port, la clé est écrite et vide (les ports sont libres).
func (b *proxyBench) holdPorts(t *testing.T, ports ...int) {
	t.Helper()
	lines := make([]map[string]any, 0, len(ports))
	for _, number := range ports {
		lines = append(lines, port(number, "any"))
	}
	b.listening(t, lines...)
}

// newProxyBench déclare, sur la machine distante, le proxy en place (le produit
// se lit de ce que l'annuaire en sait : image ou unité systemd) et le service.
func newProxyBench(t *testing.T, product string) *proxyBench {
	t.Helper()
	server := newInstallBench(t)
	ctx := context.Background()
	if product != noProxy {
		declareProxy(t, server, product)
	}
	wiki, err := server.directory.CreateService(ctx, directory.ServiceDefinition{
		MachineID: remoteID, Name: "wiki", Nature: directory.NatureApplication, Origin: directory.OriginContainer,
		Units: []directory.UnitDefinition{{Name: "wiki", Image: "wiki", Version: "1.0", ContainerName: "wiki-app", Ports: []string{"8080"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &proxyBench{installBench: server, serviceID: wiki.ID}
}

// noProxy : une machine dont le proxy n'est déclaré nulle part, que ses ports
// seuls disent en place.
const noProxy = "none"

func declareProxy(t *testing.T, server *installBench, product string) {
	t.Helper()
	proxy := directory.ServiceDefinition{
		MachineID: remoteID, Name: "proxy-" + product, Nature: directory.NatureInfra,
		Provides: []directory.Capability{directory.CapabilityProxy},
	}
	switch product {
	case "traefik":
		proxy.Origin = directory.OriginContainer
		proxy.Units = []directory.UnitDefinition{{Name: "traefik", Image: "traefik", Version: "v3.5.3", ContainerName: "traefik", Ports: []string{"80:80", "443:443"}}}
	default: // nginx, caddy, haproxy : en binaire, par leur unité systemd
		proxy.Origin = directory.OriginBinary
		proxy.Units = []directory.UnitDefinition{{Name: product, Version: "1", SystemdUnit: product + ".service", Ports: []string{"80", "443"}}}
	}
	if _, err := server.directory.CreateService(context.Background(), proxy); err != nil {
		t.Fatal(err)
	}
}

// addAddress écrit une adresse vérifiée seulement, comme le fera le verbe de
// T07-05, mais directement en base : le banc ne dépend pas de lui.
func (b *proxyBench) addAddress(t *testing.T, host, path string, port int) string {
	t.Helper()
	id := directory.AddressPrefix + strings.ReplaceAll(strings.ToLower(host), ".", "") + path
	err := b.db.InsertAddress(context.Background(), directory.Address{
		ID: id, ServiceID: b.serviceID, Host: host, Path: path, UnitName: "wiki", Port: port,
		Kind: directory.AddressChecked, CreatedAt: time.Unix(1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (b *proxyBench) sheet(t *testing.T) sheetWithRoutes {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.serviceID, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("fiche du service : %d %s", got.Code, got.Body.String())
	}
	var sheet sheetWithRoutes
	decodeAPI(t, got, &sheet)
	return sheet
}

func (b *proxyBench) onlyRoute(t *testing.T) pastedRoute {
	t.Helper()
	sheet := b.sheet(t)
	if len(sheet.Addresses) != 1 || sheet.Addresses[0].Route == nil {
		t.Fatalf("une adresse avec sa route attendue : %+v", sheet.Addresses)
	}
	if kind := sheet.Addresses[0].Kind; kind != "checked" {
		t.Errorf("sur une machine au proxy en place, l'adresse est %q, « checked » attendu", kind)
	}
	return *sheet.Addresses[0].Route
}

// R-ADR-6, critère de la rubrique 8 : Traefik tient 80 et 443. Aucun proxy n'est
// déployé (le geste « Installer le proxy » refuse, rien n'est déclaré), l'adresse
// est `checked`, la fiche donne la route en fichier ET en labels.
func TestR_ADR_6_TraefikOn80And443GetsNoProxyAndTheRouteInFileAndLabels(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	servicesBefore := bench.countServices(t)
	bench.addAddress(t, "wiki.example.org", "/", 8080)

	route := bench.onlyRoute(t)

	if route.Proxy != "traefik" || route.Host != "wiki.example.org" || route.Reason != "" {
		t.Errorf("route %+v", route)
	}
	file, hasFile := route.text("file")
	labels, hasLabels := route.text("labels")
	if !hasFile || !hasLabels || len(route.Forms) != 2 {
		t.Fatalf("Traefik : les formes « file » et « labels », rien d'autre : %+v", route.Forms)
	}
	for _, want := range []string{"Host(`wiki.example.org`)", "http://wiki-app:8080", "passHostHeader: true"} {
		if !strings.Contains(file, want) {
			t.Errorf("le fichier ne porte pas %q :\n%s", want, file)
		}
	}
	for _, want := range []string{"traefik.http.routers.wiki.rule=Host(`wiki.example.org`)", "traefik.http.services.wiki.loadbalancer.server.port=8080"} {
		if !strings.Contains(labels, want) {
			t.Errorf("les labels ne portent pas %q :\n%s", want, labels)
		}
	}
	if after := bench.countServices(t); after != servicesBefore {
		t.Errorf("aucun service ne naît : %d avant, %d après", servicesBefore, after)
	}
	install := callAPI(bench.Server, http.MethodPost, "/api/catalog/install", map[string]any{"model": "proxy", "machine_id": remoteID, "environment_id": bench.socleEnv})
	if install.Code == http.StatusCreated {
		t.Errorf("« Installer le proxy » a réussi sur des ports pris : %s", install.Body.String())
	}
	if after := bench.countServices(t); after != servicesBefore {
		t.Errorf("l'installation refusée a déclaré %d service(s)", after-servicesBefore)
	}
}

func (b *proxyBench) countServices(t *testing.T) int {
	t.Helper()
	found, err := b.reader.ListDeclaredServices(context.Background(), directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

// P32 : nginx reçoit un bloc server, Caddy un site, vers un port que le service
// publie sur la boucle locale ; la fiche le dit en note (le service n'a pas
// son réseau à part avec le proxy, R-D5-15).
func TestR_ADR_6_NginxAndCaddyGetTheirOwnFormOnTheLoopback(t *testing.T) {
	cases := map[string]struct{ form, want string }{
		"nginx": {"server", "proxy_pass http://127.0.0.1:8080;"},
		"caddy": {"site", "reverse_proxy 127.0.0.1:8080"},
	}
	for product, want := range cases {
		t.Run(product, func(t *testing.T) {
			bench := newProxyBench(t, product)
			bench.holdPorts(t, 80, 443)
			bench.addAddress(t, "wiki.example.org", "/", 8080)

			route := bench.onlyRoute(t)

			text, found := route.text(want.form)
			if route.Proxy != product || !found || len(route.Forms) != 1 || !strings.Contains(text, want.want) {
				t.Errorf("%s : %+v", product, route)
			}
			if route.Target != "127.0.0.1:8080" {
				t.Errorf("cible %q, 127.0.0.1:8080 attendu", route.Target)
			}
			notes := ""
			for _, note := range route.Notes {
				notes += note.Key + " "
			}
			if !strings.Contains(notes, "address.route_note_loopback") {
				t.Errorf("la note du port sur la boucle locale manque : %q", notes)
			}
		})
	}
}

// Un proxy que Kagu ne reconnaît pas : la cible et le nom, aucun texte.
func TestR_ADR_6_AnUnknownProxyGetsTheTargetAndTheNameOnly(t *testing.T) {
	bench := newProxyBench(t, "haproxy")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "wiki.example.org", "/", 8080)

	route := bench.onlyRoute(t)

	if route.Proxy != "unknown" || route.Host != "wiki.example.org" || route.Target != "127.0.0.1:8080" || len(route.Forms) != 0 {
		t.Errorf("route %+v : la cible et le nom, sans forme", route)
	}
}

// Un port qui n'est pas connu (une adresse migrée depuis public_url n'a ni
// unité ni port, T07-04 E10) : aucun texte inventé, la raison est dite.
func TestR_ADR_6_AnAddressWithoutAPortGivesNoText(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "wiki.example.org", "/", 0)

	route := bench.onlyRoute(t)

	if route.Reason != "port_unknown" || len(route.Forms) != 0 {
		t.Errorf("route %+v : « port_unknown » et aucune forme attendus", route)
	}
}

// Négatif de sécurité : un hôte écrit en base par un autre chemin que le verbe
// (le verbe valide, T07-05) ne sort jamais dans un texte à coller : la fiche
// refuse de rendre, sans le recopier.
func TestR_ADR_6_AnUnsafeHostIsNeverWrittenIntoARoute(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "a`) || Host(`b.example.org", "/", 8080)

	route := bench.onlyRoute(t)

	if route.Reason != "unsafe" || len(route.Forms) != 0 {
		t.Errorf("route %+v : « unsafe » et aucune forme attendus", route)
	}
	// L'adresse garde son nom (affiché en texte brut) ; la route, elle, ne le recopie nulle part.
	if route.Host != "" || route.Path != "" || route.Target != "" || len(route.Notes) != 0 {
		t.Errorf("la route recopie l'hôte hostile : %+v", route)
	}
}

// Une adresse que Kagu route (kind routed) n'a pas de route à coller : elle
// est écrite par l'agent (T07-07).
func TestR_ADR_6_ARoutedAddressHasNoRouteToPaste(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	err := bench.db.InsertAddress(context.Background(), directory.Address{
		ID: "adr_routed", ServiceID: bench.serviceID, Host: "wiki.example.org", Path: "/", UnitName: "wiki", Port: 8080,
		Kind: directory.AddressRouted, CreatedAt: time.Unix(1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	sheet := bench.sheet(t)
	if len(sheet.Addresses) != 1 || sheet.Addresses[0].Route != nil {
		t.Errorf("adresse routée : %+v, aucune route à coller attendue", sheet.Addresses)
	}
}

// La route est une lecture de la fiche, fermée aux jetons avec elle (E3 de
// T07-04) : un jeton ne lit pas le texte, et la liste des services ne le porte
// pas (une règle, un côté ; la liste n'est pas la fiche).
func TestR_ADR_6_TheRouteIsReadOnTheSheetByAPersonNeverByAToken(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "wiki.example.org", "/", 8080)
	bearer := bench.issueAPIToken(t, "lecteur")

	got := callBearerWith(bench.Server, http.MethodGet, "/api/directory/services/"+bench.serviceID, bearer, "")
	if got.Code != http.StatusForbidden || strings.Contains(got.Body.String(), "traefik.http") {
		t.Errorf("un jeton lit la fiche : %d %s", got.Code, got.Body.String())
	}
	list := callAPI(bench.Server, http.MethodGet, "/api/directory/services", nil)
	if strings.Contains(list.Body.String(), `"route"`) || strings.Contains(list.Body.String(), "traefik.http") {
		t.Errorf("la liste des services porte une route : %s", list.Body.String())
	}
}

// R-D5-13, piège du ticket : « Installer le proxy sur cette machine » n'est
// pas offert tant que les ports sont pris ; la fiche de la machine le dit par
// le motif de T07-01 (aucun second champ : une logique, une définition). Il
// l'est de nouveau quand les ports se libèrent.
func TestR_D5_13_TheInstallIsAbsentWhileThePortsAreTakenAndBackWhenTheyAreFree(t *testing.T) {
	bench := newProxyBench(t, noProxy)

	bench.holdPorts(t, 80, 443)
	if offered, reason := proxyInstallOf(t, bench.installBench); offered || reason != "ports_taken" {
		t.Errorf("ports pris : offered %v, reason %q, non offert et ports_taken attendus", offered, reason)
	}
	bench.holdPorts(t, 443)
	if offered, _ := proxyInstallOf(t, bench.installBench); offered {
		t.Error("le port 443 seul est pris : le proxy n'est pas offert")
	}
	bench.holdPorts(t)
	if offered, reason := proxyInstallOf(t, bench.installBench); !offered || reason != "" {
		t.Errorf("ports libres : offered %v, reason %q, offert attendu", offered, reason)
	}
}

// Le doute ferme : un agent qui n'a pas dit ses ports ne fait pas d'une adresse
// une route écrite ; sa fiche rend la route à coller (adresse vérifiée seulement).
func TestR_ADR_6_APortsReportThatIsMissingKeepsTheAddressChecked(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	// aucun rapport des ports : l'agent n'a rien dit
	bench.addAddress(t, "wiki.example.org", "/", 8080)

	route := bench.onlyRoute(t)

	if len(route.Forms) == 0 {
		t.Errorf("une adresse vérifiée seulement porte sa route : %+v", route)
	}
}
