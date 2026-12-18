package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

type agentActivityTestResponse struct {
	Lines []struct {
		ID         int64             `json:"id"`
		ActorName  string            `json:"actor_name"`
		ActorLabel *string           `json:"actor_label"`
		Action     string            `json:"action"`
		ObjectID   string            `json:"object_id"`
		Details    map[string]string `json:"details"`
		Diagnosis  string            `json:"diagnosis"`
		Screen     string            `json:"screen"`
	} `json:"lines"`
	NextBefore *int64 `json:"next_before"`
}

func (ts *testServer) agentActivity(t *testing.T, query string) agentActivityTestResponse {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/agents/activity"+query, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("activity%s: %d %s", query, got.Code, got.Body.String())
	}
	var response agentActivityTestResponse
	decodeAPI(t, got, &response)
	return response
}

// R-G2-4 : « Tout révoquer » et l'activité sont des gestes de la personne
// connectée : un jeton, même plein, les reçoit en 403, et rien n'est révoqué.
func TestR_G2_4_ATokenCannotRevokeAllNorReadTheActivity(t *testing.T) {
	server := newTestServer(t)
	bearer, token := server.issueWriteToken(t, "plein", allVerbIDs()...)

	revoke := callBearerBody(server.Server, http.MethodPost, "/api/settings/api-tokens/revoke-all", bearer, "")
	if revoke.Code != http.StatusForbidden || errorCode(t, revoke) != codeAPITokenRouteForbidden {
		t.Errorf("revoke-all: %d %s", revoke.Code, revoke.Body.String())
	}
	activity := callBearer(server.Server, "/api/agents/activity", bearer)
	if activity.Code != http.StatusForbidden {
		t.Errorf("activity: %d %s", activity.Code, activity.Body.String())
	}
	if strings.Contains(activity.Body.String(), "lines") {
		t.Errorf("the refusal carries activity: %s", activity.Body.String())
	}
	if _, err := server.apiTokens.Verify(t.Context(), bearer); err != nil {
		t.Errorf("the token %s did not survive its refused revoke-all: %v", token.ID, err)
	}
}

// R-G2-7 (critère 6 de la rubrique 8) : « Tout révoquer » laisse zéro jeton
// actif et zéro demande en attente, avec une ligne d'audit par jeton ; une
// ligne d'activité porte l'adresse du dossier de l'objet touché.
func TestR_G2_7_RevokeAllLeavesNothingAndActivityLeadsToTheDossier(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	bearerA, tokenA := server.issueWriteToken(t, "agent-a", "machine.delete")
	bearerB, tokenB := server.issueWriteToken(t, "agent-b", "machine.delete")
	server.askDeletion(t, bearerA, remoteID)
	if len(server.pendingRequests(t)) != 1 {
		t.Fatal("the request was not filed")
	}

	// L'activité : la demande du jeton A, liée au dossier de la machine.
	all := server.agentActivity(t, "")
	if len(all.Lines) != 1 || all.Lines[0].Action != string(audit.VerbRequest) || all.Lines[0].ActorName != tokenA.ID ||
		all.Lines[0].Diagnosis != "/api/machines/"+remoteID+"/diagnosis" || all.Lines[0].Screen != "/machines/"+remoteID {
		t.Fatalf("activity %+v", all.Lines)
	}
	if mine := server.agentActivity(t, "?token="+tokenA.ID); len(mine.Lines) != 1 {
		t.Errorf("the filter lost the token's own line: %+v", mine.Lines)
	}
	if other := server.agentActivity(t, "?token="+tokenB.ID); len(other.Lines) != 0 {
		t.Errorf("the filter shows another token's line: %+v", other.Lines)
	}
	body := callAPI(server.Server, http.MethodGet, "/api/agents/activity", nil).Body.String()
	if strings.Contains(body, bearerA) || strings.Contains(body, bearerB) {
		t.Error("the activity carries a token secret")
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/agents/activity?before=abc", nil); got.Code != http.StatusBadRequest {
		t.Errorf("a bad cursor: %d", got.Code)
	}

	// « Tout révoquer ».
	before := server.latestAuditID(t)
	revoked := callAPI(server.Server, http.MethodPost, "/api/settings/api-tokens/revoke-all", nil)
	if revoked.Code != http.StatusOK {
		t.Fatalf("revoke-all: %d %s", revoked.Code, revoked.Body.String())
	}
	var count revokedAPITokensResponse
	decodeAPI(t, revoked, &count)
	if count.Revoked != 2 {
		t.Errorf("revoked %d, want 2", count.Revoked)
	}
	var left apiTokensResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/settings/api-tokens", nil), &left)
	if len(left.Tokens) != 0 || len(server.pendingRequests(t)) != 0 {
		t.Errorf("left: %d tokens, %d requests", len(left.Tokens), len(server.pendingRequests(t)))
	}
	for _, bearer := range []string{bearerA, bearerB} {
		if got := callBearer(server.Server, "/api/counts", bearer); got.Code != http.StatusUnauthorized {
			t.Errorf("a revoked token still reads: %d", got.Code)
		}
	}
	revokedLines := map[string]int{}
	for _, event := range server.auditSince(t, before) {
		if event.Action == audit.APITokenRevoke && event.ObjectID != "" {
			revokedLines[event.ObjectID]++
		}
	}
	if len(revokedLines) != 2 || revokedLines[tokenA.ID] != 1 || revokedLines[tokenB.ID] != 1 {
		t.Errorf("audit lines per token: %v", revokedLines)
	}

	// Ce que le jeton a fait reste lisible après sa révocation.
	if after := server.agentActivity(t, "?token="+tokenA.ID); len(after.Lines) != 1 {
		t.Errorf("the history of a revoked token: %+v", after.Lines)
	}
}
