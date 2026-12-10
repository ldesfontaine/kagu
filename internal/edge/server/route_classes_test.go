package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// routeClass range des routes /api/ sous la raison pour laquelle elles ne sont
// ni un verbe du registre ni une lecture de niveau 0 du registre.
type routeClass struct {
	name   string
	reason string
	routes []string
}

// La liste fermée de R-A4-1 : ce qui n'est pas un geste. Trois sortes, pas
// une de plus, plus le fourre-tout qui ne fait que répondre 404.
var notAGesture = routeClass{
	name:   "notAGesture",
	reason: "pas un geste (R-A4-1) : session, catalogue de langue, flux d'événements, fourre-tout 404",
	routes: []string{
		"PUT /api/session/language",
		"POST /api/auth/setup",
		"POST /api/auth/login",
		"POST /api/auth/logout",
		"POST /api/auth/reauth",
		"GET /api/i18n/{code}",
		"GET /api/events",
		"* /api/",
	},
}

// La liste d'attente : deux gestes que le registre ne sait pas encore
// inscrire. Tout verbe nomme l'action d'audit sous laquelle il s'écrit
// (TestRegistry_ThreeListsAgree), et ces deux-là n'en écrivent aucune : la
// confirmation d'une demande s'écrit sous l'action du geste rejoué (verb.lapse
// si le jeton ne tient plus), la vérification des images envoie une commande
// sans ligne d'audit. La fiche A4 en fait des gestes (images.updates.check au
// niveau 1, confirmer une demande au niveau 3) : leur ligne d'audit est à
// décider par Lucas, pas ici. Le plafond est figé.
const writesWithoutAnAuditLineCeiling = 2

var writesWithoutAnAuditLine = routeClass{
	name:   "writesWithoutAnAuditLine",
	reason: "geste sans ligne d'audit à lui : le registre exige une action d'audit ; écart soumis à Lucas (T11-01)",
	routes: []string{
		"POST /api/machines/{id}/actions/check-updates",
		"POST /api/verb-requests/{id}/actions/confirm",
	},
}

var routeClasses = []routeClass{notAGesture, writesWithoutAnAuditLine}

// unclassedRoutes rend les routes /api/ qui n'ont aucun foyer, ou plusieurs.
func unclassedRoutes(routes []route) []string {
	var faults []string
	for _, route := range routes {
		if !strings.HasPrefix(route.pattern, "/api/") {
			continue
		}
		key := route.method + " " + route.pattern
		homes := classesOf(key)
		switch {
		case len(homes) == 0:
			faults = append(faults, key+" : ni verbe ni lecture du registre, ni liste nommée (route_classes_test.go)")
		case len(homes) > 1:
			faults = append(faults, key+" : classée à plusieurs endroits : "+strings.Join(homes, ", "))
		}
	}
	return faults
}

// R-A4-1 : toute route d'opérateur sous /api/ est un verbe ou une lecture du
// registre, ou dans une liste nommée qui dit sa raison. Une route ajoutée sans
// classement fait échouer ce test.
func TestR_A4_1_EveryAPIRouteIsClassed(t *testing.T) {
	routes := newTestServer(t).routes()
	for _, fault := range unclassedRoutes(routes) {
		t.Error(fault)
	}
	served := map[string]bool{}
	for _, route := range routes {
		served[route.method+" "+route.pattern] = true
	}
	// Une entrée de liste dont la route a disparu est une classe périmée.
	for _, class := range routeClasses {
		if class.reason == "" {
			t.Errorf("%s : sans raison", class.name)
		}
		for _, key := range class.routes {
			if !served[key] {
				t.Errorf("%s : %s n'est plus une route", class.name, key)
			}
		}
	}
}

// Le témoin de R-A4-1 et de R-GESTE-1 : une route ajoutée sans classement, une
// écriture comme une lecture, fait échouer la garde ; une route classée par
// deux foyers aussi.
func TestR_GESTE_1_AnUnclassedRouteFailsTheParity(t *testing.T) {
	added := []route{
		{http.MethodPost, "/api/jamais/ajoutee", nil},
		{http.MethodGet, "/api/jamais/lue", nil},
		{http.MethodGet, "/api/session", nil},
		{http.MethodPost, "/api/auth/login", nil},
	}
	faults := unclassedRoutes(added)
	if len(faults) != 2 || !strings.HasPrefix(faults[0], "POST /api/jamais/ajoutee") || !strings.HasPrefix(faults[1], "GET /api/jamais/lue") {
		t.Fatalf("la garde ne voit pas les routes sans classement : %v", faults)
	}
	both := routeClass{name: "double", reason: "témoin", routes: []string{"GET /api/session"}}
	routeClasses = append(routeClasses, both)
	defer func() { routeClasses = routeClasses[:len(routeClasses)-1] }()
	if faults := unclassedRoutes(added[2:3]); len(faults) != 1 || !strings.Contains(faults[0], "plusieurs endroits") {
		t.Fatalf("la garde ne voit pas une route classée deux fois : %v", faults)
	}
}

// R-GESTE-1 : toute lecture de niveau 0 du registre est une route servie. Une
// lecture ouverte aux jetons est un GET que le mux leur ouvre, jamais aussi un
// verbe : un jeton n'écrit pas par elle. Une lecture fermée ne leur ouvre
// rien. Un jeton ne lit que les lectures ouvertes.
func TestR_GESTE_1_EveryReadingIsAServedRoute(t *testing.T) {
	served := map[string]bool{}
	for _, route := range newTestServer(t).routes() {
		served[route.method+" "+route.pattern] = true
	}
	if len(verb.Default.Readings()) == 0 {
		t.Fatal("le registre ne nomme aucune lecture")
	}
	for _, reading := range verb.Default.Readings() {
		method, pattern, _ := strings.Cut(reading.Route, " ")
		if !served[reading.Route] {
			t.Errorf("%s (%s) : pas une route servie", reading.ID, reading.Route)
		}
		access := tokenAccessOf(method, pattern)
		switch {
		case reading.Token && (method != http.MethodGet || !access.isRead() || access.isVerb()):
			t.Errorf("%s : ouverte, mais le jeton ne la lit pas par un GET, ou elle est aussi un verbe", reading.ID)
		case !reading.Token && (access.isRead() || access.isVerb()):
			t.Errorf("%s : fermée, mais le jeton l'atteint", reading.ID)
		}
	}
}

// classesOf rend où la route est classée : un verbe ou une lecture du
// registre, ou une liste nommée.
func classesOf(key string) []string {
	var homes []string
	if _, found := verb.Default.ByRoute(key); found {
		homes = append(homes, "registre")
	}
	if _, found := verb.Default.ReadByRoute(key); found {
		homes = append(homes, "lecture")
	}
	for _, class := range routeClasses {
		if slices.Contains(class.routes, key) {
			homes = append(homes, class.name)
		}
	}
	return homes
}

// Une dette ne grandit pas : une route nouvelle entre au registre, une route
// inscrite sort de la liste et abaisse le plafond.
func TestR_A4_1_WaitingListNeverGrows(t *testing.T) {
	if len(writesWithoutAnAuditLine.routes) != writesWithoutAnAuditLineCeiling {
		t.Errorf("%s : %d routes, plafond %d : une route nouvelle entre au registre ; une route inscrite sort de la liste et abaisse le plafond",
			writesWithoutAnAuditLine.name, len(writesWithoutAnAuditLine.routes), writesWithoutAnAuditLineCeiling)
	}
}

// La garde se prouve sur ses fautes : une route inconnue n'a aucun foyer, et
// chacun des foyers est vu.
func TestR_A4_1_GuardCatchesItsFault(t *testing.T) {
	if homes := classesOf("POST /api/jamais"); len(homes) != 0 {
		t.Errorf("route inconnue classée : %v", homes)
	}
	for key, home := range map[string]string{
		"GET /api/session":                             "lecture",
		"GET /api/attention":                           "lecture",
		"POST /api/auth/login":                         "notAGesture",
		"POST /api/verb-requests/{id}/actions/confirm": "writesWithoutAnAuditLine",
	} {
		if homes := classesOf(key); !slices.Equal(homes, []string{home}) {
			t.Errorf("%s : foyers %v, attendu %s", key, homes, home)
		}
	}
	if homes := classesOf("POST /api/probes"); !slices.Equal(homes, []string{"registre"}) {
		t.Errorf("verbe : foyers %v, attendu registre", homes)
	}
}
