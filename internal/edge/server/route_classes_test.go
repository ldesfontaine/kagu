package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// routeClass range des routes /api/ sous la raison pour laquelle elles ne sont
// ni un verbe du registre ni une lecture ouverte aux jetons (apiTokenRoutes).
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
	// +2 : le formulaire d'installation d'un modèle et son icône, lectures de
	// l'opérateur (T08-04) : les textes de modèle y sont sans la marque `model_text`.
	// +1 : plan de retrait d'un environnement (T12-06), lecture de session comme
	// les sept autres `delete-plan`, fermée aux jetons jusqu'à T11-01 ; décision
	// à confirmer par Lucas (écrite dans le message du commit).
	// +1 : plan de copie d'un environnement (T12-07), lecture de session comme
	// les plans de retrait ; un jeton copie sans le lire (R-C2-11, niveau 1) ;
	// décision à confirmer par Lucas (écrite dans le message du commit).
	readsClosedToTokensCeiling = 58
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
		"GET /api/environments/{id}/delete-plan",
		"GET /api/environments/{id}/copy-plan",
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
		// T08-04 : le formulaire d'installation de l'opérateur et l'icône d'un modèle, servie seule.
		"GET /api/catalog/{name}/assistant",
		"GET /api/catalog/{name}/icon",
		"GET /api/backups/external-destinations/{id}/delete-plan",
		"GET /api/machines/{id}/restic-backups/{backup}/restorations/{subject}",
	},
}

var routeClasses = []routeClass{notAGesture, writesNotYetRegistered, readsClosedToTokens}

// R-A4-1 : toute route d'opérateur sous /api/ est un verbe du registre, une
// lecture de apiTokenRoutes, ou dans une liste nommée qui dit sa raison. Une
// route ajoutée sans classement fait échouer ce test.
func TestR_A4_1_EveryAPIRouteIsClassed(t *testing.T) {
	served := map[string]bool{}
	for _, route := range newTestServer(t).routes() {
		if !strings.HasPrefix(route.pattern, "/api/") {
			continue
		}
		key := route.method + " " + route.pattern
		served[key] = true
		homes := classesOf(key)
		switch {
		case len(homes) == 0:
			t.Errorf("%s : ni verbe du registre, ni apiTokenRoutes, ni liste nommée (route_classes_test.go)", key)
		case len(homes) > 1:
			t.Errorf("%s : classée à plusieurs endroits : %s", key, strings.Join(homes, ", "))
		}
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

// Un jeton ne lit que des lectures : une écriture dans apiTokenRoutes ouvrirait
// un geste sans niveau.
func TestR_A4_1_APITokenRoutesAreReadsOfServedRoutes(t *testing.T) {
	served := map[string]bool{}
	for _, route := range newTestServer(t).routes() {
		served[route.method+" "+route.pattern] = true
	}
	for _, key := range apiTokenRoutes {
		if !strings.HasPrefix(key, "GET ") {
			t.Errorf("apiTokenRoutes : %s n'est pas une lecture", key)
		}
		if !served[key] {
			t.Errorf("apiTokenRoutes : %s n'est pas une route", key)
		}
	}
}

// classesOf rend où la route est classée : le registre, la liste blanche des
// jetons, ou une liste nommée.
func classesOf(key string) []string {
	var homes []string
	if _, found := verb.Default.ByRoute(key); found {
		homes = append(homes, "registre")
	}
	if slices.Contains(apiTokenRoutes, key) {
		homes = append(homes, "apiTokenRoutes")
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
// chacun des trois foyers est vu.
func TestR_A4_1_GuardCatchesItsFault(t *testing.T) {
	if homes := classesOf("POST /api/jamais"); len(homes) != 0 {
		t.Errorf("route inconnue classée : %v", homes)
	}
	for key, home := range map[string]string{
		"GET /api/session":     "apiTokenRoutes",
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
