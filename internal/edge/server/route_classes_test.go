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

// Les écritures qui ne sont pas des gestes (R-A4-1) : elles règlent la
// session de la personne, pas l'installation.
var sessionRoutes = routeClass{
	name:   "sessionRoutes",
	reason: "pas un geste : ouvre, ferme ou règle la session de la personne",
	routes: []string{
		"PUT /api/session/language",
		"POST /api/auth/setup",
		"POST /api/auth/login",
		"POST /api/auth/logout",
		"POST /api/auth/reauth",
	},
}

// Les écritures de la page de statut : un jeton n'a rien à faire sur une page
// publique (R-A4-6, ARB-20 Q2). Elles entrent au registre avec leur geste.
var statusWrites = routeClass{
	name:   "statusWrites",
	reason: "personne seule, niveau 3 : la page publique n'est jamais ouverte à un jeton",
	routes: []string{
		"POST /api/status/components",
		"PUT /api/status/components/{id}",
		"DELETE /api/status/components/{id}",
		"POST /api/status/incidents",
		"PUT /api/status/incidents/{id}",
		"DELETE /api/status/incidents/{id}",
		"POST /api/status/incidents/{id}/updates",
	},
}

// Les écritures d'opérateur pas encore inscrites au registre : un écart connu
// de R-A4-1, pas une décision. Une écriture qui y entre un jour sort d'ici.
var writesNotYetRegistered = routeClass{
	name:   "writesNotYetRegistered",
	reason: "écart connu : écriture de personne seule, pas encore un verbe du registre ni un niveau",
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
		"DELETE /api/directory/services/{id}",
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
	},
}

// Les lectures fermées aux jetons : la liste blanche apiTokenRoutes ne les
// ouvre pas, une lecture ajoutée l'est fermée par défaut.
var readsClosedToTokens = routeClass{
	name:   "readsClosedToTokens",
	reason: "lecture de personne seule : hors de la liste blanche des jetons",
	routes: []string{
		"GET /api/i18n/{code}",
		"GET /api/events",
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
		"GET /api/directory/projects/{id}/delete-plan",
		"GET /api/directory/placement-choices",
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
	},
}

// Le fourre-tout de /api/ : il répond 404 à ce qu'aucune route ne sert.
var unknownAPI = routeClass{
	name:   "unknownAPI",
	reason: "pas un geste : ne fait que répondre 404",
	routes: []string{"* /api/"},
}

var routeClasses = []routeClass{unknownAPI, sessionRoutes, statusWrites, writesNotYetRegistered, readsClosedToTokens}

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
