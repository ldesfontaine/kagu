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

// Les listes d'attente : une dette de R-A4-1 que la garde met au jour, pas une
// exception. Le plafond est figé ; le ticket T11-01 les vide.
const (
	writesNotYetRegisteredCeiling = 68
	// +1 : service.address.check, lecture par POST que le registre ne prend pas
	// avant T11-01 (ARB-28). +1 : la vérification du domaine de base, même
	// classe (ARB-49, point 2). +1 : l'adresse proposée d'un service en
	// déclaration, lecture à paramètres (ARB-49, point 3).
	// +1 : plan de suppression d'une destination externe, lecture de session comme
	// les six autres `delete-plan`, fermée aux jetons jusqu'à T11-01 (ARB-48).
	// +1 : le port proposé (T06-13), lecture à paramètres de l'écran de
	// déclaration, fermée aux jetons : elle rend les ports de toute une machine,
	// hors de toute portée (R-A4-17) ; même classe que l'adresse proposée
	// d'ARB-49 point 3 ; décision écrite ARB-72 ; T11-01 l'inscrit au niveau 0.
	// +1 : les étapes d'une restauration en place, lecture de session : la
	// restauration en place est de niveau 3, aucun jeton n'en suit la marche
	// (R-SAUV-4, T09-10 ; décision écrite ARB-90).
	// +2 : le catalogue (liste et fiche), fermé aux jetons : R-A4-15, R-D6-13,
	// textes de modèle sans la marque `model_text` jusqu'à T11-02 (ARB-103).
	readsClosedToTokensCeiling = 54
)

var writesNotYetRegistered = routeClass{
	name:   "writesNotYetRegistered",
	reason: "écriture d'opérateur pas encore au registre : dette de R-A4-1, vidée par T11-01",
	routes: []string{
		"POST /api/machines/tokens",
		"DELETE /api/machines/tokens/{id}",
		"POST /api/machines/{id}/actions/reenroll",
		"PUT /api/machines/{id}/update-last",
		"PUT /api/machines/{id}/role",
		"PUT /api/machines/{id}/placement",
		"PUT /api/machines/{id}/thresholds/{resource}",
		"DELETE /api/machines/{id}/thresholds/{resource}",
		"POST /api/machines/{id}/actions/check-updates",
		"PUT /api/machines/{id}/proxmox",
		"POST /api/machines/{id}/actions/remove-proxmox",
		"POST /api/machines/{id}/actions/refresh-proxmox",
		"POST /api/certificate/inspect",
		"POST /api/firewalls",
		"PUT /api/firewalls/{id}",
		"DELETE /api/firewalls/{id}",
		"POST /api/directory/services/{id}/actions/deploy",
		"POST /api/directory/services/{id}/actions/redeploy",
		"PUT /api/directory/units/{id}/update-policy",
		"POST /api/directory/units/{id}/actions/upgrade",
		"POST /api/directory/links/{id}/actions/confirm",
		"POST /api/directory/links/{id}/actions/dismiss",
		"POST /api/directory/links/{id}/actions/restore",
		"POST /api/directory/ignored",
		"DELETE /api/directory/ignored",
		"POST /api/probes",
		"PUT /api/probes/{id}",
		"DELETE /api/probes/{id}",
		"POST /api/jobs",
		"PUT /api/jobs/{id}",
		"DELETE /api/jobs/{id}",
		"POST /api/jobs/{id}/actions/regenerate-token",
		"POST /api/alerts/channels",
		"PUT /api/alerts/channels/{id}",
		"DELETE /api/alerts/channels/{id}",
		"POST /api/alerts/channels/{id}/actions/test",
		"POST /api/alerts/mutes",
		"DELETE /api/alerts/mutes/{id}",
		"POST /api/alerts/actions/acknowledge",
		"POST /api/alerts/{id}/actions/acknowledge",
		"POST /api/verb-requests/{id}/actions/confirm",
		"POST /api/verb-requests/{id}/actions/reject",
		"POST /api/settings/api-tokens",
		"PUT /api/settings/api-tokens/{id}/reach",
		"DELETE /api/settings/api-tokens/{id}",
		"PUT /api/settings/thresholds/{resource}",
		"PUT /api/settings/reminder",
		"PUT /api/settings/lifecycle",
		"PUT /api/settings/mail",
		"POST /api/settings/mail/actions/test",
		"POST /api/backups/keyring",
		"POST /api/backups/destinations",
		"DELETE /api/backups/destinations/{id}",
		"PUT /api/backups/plans/{subject}",
		"DELETE /api/backups/plans/{subject}",
		"POST /api/backups/plans/{subject}/actions/run",
		"POST /api/machines/{id}/actions/restic-target-setup",
		"POST /api/machines/{id}/actions/restic-target-remove",
		"POST /api/machines/{id}/restic-backups",
		"PUT /api/machines/{id}/restic-backups/{backup}",
		"DELETE /api/machines/{id}/restic-backups/{backup}",
		"POST /api/status/components",
		"PUT /api/status/components/{id}",
		"DELETE /api/status/components/{id}",
		"POST /api/status/incidents",
		"PUT /api/status/incidents/{id}",
		"DELETE /api/status/incidents/{id}",
		"POST /api/status/incidents/{id}/updates",
	},
}

var readsClosedToTokens = routeClass{
	name:   "readsClosedToTokens",
	reason: "lecture fermée aux jetons (liste blanche) pas encore au registre : dette de R-A4-1, vidée par T11-01",
	routes: []string{
		"GET /api/machines/{id}/delete-plan",
		"GET /api/machines/{id}/agent-update",
		"GET /api/agent-migration",
		"GET /api/machines/{id}/thresholds",
		"GET /api/machines/{id}/storage",
		"GET /api/machines/{id}/resources/history",
		"GET /api/resources",
		"GET /api/machines/{id}/containers",
		"GET /api/machines/{id}/probes",
		"GET /api/machines/{id}/ssh-keys",
		"GET /api/machines/{id}/systemd-units",
		"GET /api/ssh-keys",
		"GET /api/network",
		"GET /api/containers/{id}/transitions",
		"GET /api/containers/{id}/logs/stream",
		"GET /api/directory/services/{id}",
		"GET /api/directory/services/{id}/delete-plan",
		"GET /api/directory/services/{id}/links",
		"GET /api/directory/services/{id}/deploy-plan",
		"POST /api/directory/services/{id}/addresses/actions/check",
		"POST /api/machines/{id}/actions/check-base-domain",
		"GET /api/directory/address-proposal",
		"GET /api/directory/projects/{id}/delete-plan",
		"GET /api/directory/placement-choices",
		"GET /api/directory/proposed-port",
		"GET /api/directory/proposal",
		"GET /api/manifest/applies",
		"GET /api/manifest/applies/{id}",
		"GET /api/probes/{id}/delete-plan",
		"GET /api/jobs/{id}/delete-plan",
		"GET /api/status/components/{id}",
		"GET /api/status/components/{id}/delete-plan",
		"GET /api/status/incidents/{id}",
		"GET /api/attention",
		"GET /api/first-steps",
		"GET /api/alerts/channels/{id}",
		"GET /api/alerts/mutes",
		"GET /api/verb-requests",
		"GET /api/settings/api-tokens",
		"GET /api/settings/mcp",
		"GET /api/settings/thresholds",
		"GET /api/settings/reminder",
		"GET /api/settings/lifecycle",
		"GET /api/settings/mail",
		"GET /api/auth",
		"GET /api/auth/sessions",
		"GET /api/auth/totp/proposal",
		"GET /api/audit/forwarding",
		"GET /api/agents/server-key",
		"GET /api/backups",
		// R-A4-15, R-D6-13 : textes de modèle sans la marque `model_text` jusqu'à T11-02.
		"GET /api/catalog",
		"GET /api/catalog/{name}",
		"GET /api/backups/external-destinations/{id}/delete-plan",
		"GET /api/machines/{id}/restic-backups/{backup}/restorations/{subject}",
	},
}

var routeClasses = []routeClass{notAGesture, writesNotYetRegistered, readsClosedToTokens}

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

// R-GESTE-1 : toute lecture de niveau 0 du registre est une route servie, une
// lecture (GET) que le mux ouvre aux jetons, et jamais aussi un verbe : un
// jeton n'écrit pas par elle. Un jeton ne lit que ces lectures-là.
func TestR_GESTE_1_EveryReadingIsAServedReadOpenToTokens(t *testing.T) {
	served := map[string]bool{}
	for _, route := range newTestServer(t).routes() {
		served[route.method+" "+route.pattern] = true
	}
	if len(verb.Default.Readings()) == 0 {
		t.Fatal("le registre ne nomme aucune lecture")
	}
	for _, reading := range verb.Default.Readings() {
		method, pattern, _ := strings.Cut(reading.Route, " ")
		if method != http.MethodGet || !served[reading.Route] {
			t.Errorf("%s (%s) : pas une lecture servie", reading.ID, reading.Route)
		}
		if access := tokenAccessOf(method, pattern); !access.isRead() || access.isVerb() {
			t.Errorf("%s : le jeton ne la lit pas, ou elle est aussi un verbe", reading.ID)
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
func TestR_A4_1_WaitingListsNeverGrow(t *testing.T) {
	for _, waiting := range []struct {
		class   routeClass
		ceiling int
	}{
		{writesNotYetRegistered, writesNotYetRegisteredCeiling},
		{readsClosedToTokens, readsClosedToTokensCeiling},
	} {
		if len(waiting.class.routes) != waiting.ceiling {
			t.Errorf("%s : %d routes, plafond %d : une route nouvelle d'écriture entre au registre (S-5) ; une lecture nouvelle entre ici par décision écrite ; une route inscrite sort de la liste et abaisse le plafond",
				waiting.class.name, len(waiting.class.routes), waiting.ceiling)
		}
	}
}

// La garde se prouve sur ses fautes : une route inconnue n'a aucun foyer, et
// chacun des foyers est vu.
func TestR_A4_1_GuardCatchesItsFault(t *testing.T) {
	if homes := classesOf("POST /api/jamais"); len(homes) != 0 {
		t.Errorf("route inconnue classée : %v", homes)
	}
	for key, home := range map[string]string{
		"GET /api/session":     "lecture",
		"POST /api/auth/login": "notAGesture",
		"POST /api/probes":     "writesNotYetRegistered",
	} {
		if homes := classesOf(key); !slices.Equal(homes, []string{home}) {
			t.Errorf("%s : foyers %v, attendu %s", key, homes, home)
		}
	}
	if homes := classesOf("PUT /api/auth/password"); !slices.Equal(homes, []string{"registre"}) {
		t.Errorf("verbe : foyers %v, attendu registre", homes)
	}
}
