package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

// R-A4-2 : les journaux d'un conteneur livrent ce que des tiers ont écrit :
// leur case, « lire les journaux » (logs.read), se coche exprès. Un jeton qui
// ne l'a pas reçoit 403 read_forbidden, qu'il lise seulement ou qu'il porte
// tous les verbes ; qui l'a, 200.
func TestR_A4_2_LogsNeedTheirOwnBox(t *testing.T) {
	server := newTestServer(t)
	enrolled, private := server.enroll(t, "vps-paris-1", remoteID)
	containerID := server.seedContainers(t)
	logsPath := "/api/containers/" + containerID + "/logs"

	readOnly := server.issueAPIToken(t, "lecture")
	everyVerb := server.issueEveryVerbToken(t, "tous-les-verbes")
	for name, bearer := range map[string]string{"lecture": readOnly, "tous les verbes": everyVerb} {
		got := callBearer(server.Server, logsPath, bearer)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenReadForbidden {
			t.Errorf("jeton %s sans la case : %d %s, 403 %s attendu", name, got.Code, got.Body.String(), codeAPITokenReadForbidden)
		}
	}

	for name, scope := range map[string]apitoken.Scope{"lecture": apitoken.ScopeRead, "écriture": apitoken.ScopeWrite} {
		cleartext, token, err := server.apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "journaux-" + name, Scope: scope, Verbs: []string{verb.LogsRead}})
		if err != nil {
			t.Fatalf("jeton %s avec la case : %v", name, err)
		}
		if !token.CanRead(verb.LogsRead) {
			t.Errorf("jeton %s : la case cochée n'est pas portée", name)
		}
		if got := server.readLogsByToken(t, enrolled.ID, private, containerID, cleartext); got.Code != http.StatusOK {
			t.Errorf("jeton %s avec la case : %d %s, 200 attendu", name, got.Code, got.Body.String())
		}
	}
}

// La case ne rouvre que sa lecture : le suivi en direct des journaux et toute
// autre route restent fermés, et « la lecture » ne la donne pas.
func TestR_A4_2_TheBoxOpensNothingElse(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	containerID := server.seedContainers(t)
	bearer := server.issueReadToken(t, "journaux", verb.LogsRead)
	for _, path := range []string{"/api/containers/" + containerID + "/logs/stream", "/api/settings/api-tokens"} {
		got := callBearer(server.Server, path, bearer)
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenRouteForbidden {
			t.Errorf("%s : %d %s, 403 %s attendu", path, got.Code, got.Body.String(), codeAPITokenRouteForbidden)
		}
	}
	// Une lecture sans case reste ouverte à qui ne l'a pas cochée.
	plain := server.issueAPIToken(t, "lecture")
	if got := callBearer(server.Server, "/api/counts", plain); got.Code != http.StatusOK {
		t.Errorf("/api/counts : %d %s", got.Code, got.Body.String())
	}
}

// La case se juge à la création : une case inconnue est refusée, un verbe
// n'est toujours pas pour une portée lecture, et une lecture sans case ne se
// coche pas.
func TestR_A4_2_BoxesAreJudgedAtCreation(t *testing.T) {
	server := newTestServer(t)
	for name, request := range map[string]apitoken.Request{
		"case inconnue":          {Client: "test", Name: "a", Verbs: []string{"logs.nope"}},
		"lecture sans case":      {Client: "test", Name: "b", Verbs: []string{"counts.read"}},
		"verbe sur une lecture":  {Client: "test", Name: "c", Verbs: []string{"probe.pause"}},
		"verbe et case, lecture": {Client: "test", Name: "d", Verbs: []string{verb.LogsRead, "probe.pause"}},
		"case d'un verbe fermé":  {Client: "test", Name: "e", Scope: apitoken.ScopeWrite, Verbs: []string{"status.components.reset"}},
	} {
		if _, _, err := server.apiTokens.Create(context.Background(), request); err == nil {
			t.Errorf("%s : jeton créé", name)
		}
	}
}
