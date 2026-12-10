package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// T06-25 (PREP-T06-25.md) : le corps de POST …/actions/deploy|redeploy porte
// variables: {"NOM": "valeur"}, lu d'une session ; la valeur part dans le
// secret de l'ordre et nulle part ailleurs. Un jeton (403
// deploy.variables_from_token) est T06-27.

// deployVariableWitness est une valeur témoin, qu'aucune autre donnée du test
// ne porte.
const deployVariableWitness = "TEMOIN-t0625-api-la-valeur-part-et-s-oublie" // gitleaks:allow

// R-D3-2 par la route : 201, le run et la liste des ordres disent le nom
// (env_change), jamais la valeur ; l'audit non plus.
func TestDeployAPI_VariablesFromASessionLeaveOnlyInTheOrder(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id

	sent := callAPI(server.Server, http.MethodPost, base+"/actions/deploy", map[string]any{
		"variables": map[string]string{"SMTP_PASSWORD": deployVariableWitness},
	})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil)
	if !strings.Contains(runs.Body.String(), `"env_change"`) || !strings.Contains(runs.Body.String(), "SMTP_PASSWORD") {
		t.Fatalf("the run does not name what is set: %s", runs.Body.String())
	}
	plan := callAPI(server.Server, http.MethodGet, base+"/deploy-plan", nil)
	for _, body := range []string{sent.Body.String(), runs.Body.String(), plan.Body.String()} {
		if strings.Contains(body, deployVariableWitness) {
			t.Fatalf("the value leaks: %s", body)
		}
	}
	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(fmt.Sprintf("%+v", event), deployVariableWitness) {
			t.Fatalf("the audit holds the value: %+v", event)
		}
	}
}

// Une valeur refusée à la saisie : 422 deploy.variable_invalid, aucun ordre,
// et la réponse ne répète pas la valeur.
func TestDeployAPI_ARefusedValueIsNotEchoed(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	for name, value := range map[string]string{
		"guillemet simple":  "l'apostrophe-" + deployVariableWitness,
		"retour à la ligne": "a\nB=" + deployVariableWitness,
		"4 Kio et un octet": strings.Repeat("v", 4<<10+1) + deployVariableWitness,
	} {
		got := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", map[string]any{
			"variables": map[string]string{"SMTP_PASSWORD": value},
		})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.variable_invalid" {
			t.Errorf("%s: %d %s, want 422 deploy.variable_invalid", name, got.Code, got.Body.String())
		}
		if strings.Contains(got.Body.String(), deployVariableWitness) {
			t.Errorf("%s: the refusal echoes the value: %s", name, got.Body.String())
		}
	}
	if runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.") {
		t.Fatalf("an order left: %s", runs.Body.String())
	}
}
