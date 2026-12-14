package server

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-27 (PREP-T06-27.md) : le corps de POST …/actions/deploy|redeploy n'a
// plus que variables (et label, T06-21) ; venant d'un jeton, direct ou rejoué
// après confirmation, variables → 403 deploy.variables_from_token, aucun run.
// C'est apiTokenFrom qui dit qu'un jeton est derrière, jamais l'acteur de
// l'audit : au rejeu, l'acteur est la personne qui confirme.

// tokenVariableWitness est une valeur témoin qu'aucune autre donnée du test ne
// porte : un refus ne la répète pas.
const tokenVariableWitness = "TEMOIN-t0627-un-jeton-ne-pose-aucune-valeur" // gitleaks:allow

// serviceDeployStandIn tient la place de service.deploy, inscrit fermé aux
// jetons (P4) : le bouton « Déployer » ouvert aux jetons au niveau 1, sans champ de
// valeur (R-SEC-4). Le redéploiement n'a pas de forme à lui : ses segments
// sont ceux du déploiement (verb.ErrFormsAmbiguous).
func serviceDeployStandIn() verb.Verb {
	return verb.Verb{
		ID: "service.deploy", Route: "POST /api/directory/services/{id}/actions/deploy", Params: []string{"id"}, Body: []string{},
		Target: verb.TargetService, Label: "api_token.verb_service_declare", Summary: "api_token.verb_service_declare_text",
		Reverse: "service.deploy", Level: 1, Token: true, Order: agentwire.KindDockerDeploy, Audit: audit.ActionOrder,
	}
}

// requireVariablesFromToken : 403 deploy.variables_from_token, et la réponse
// ne répète pas la valeur.
func requireVariablesFromToken(t *testing.T, label string, got *httptest.ResponseRecorder) {
	t.Helper()
	// La clé en clair : la constante du handler n'existe pas encore.
	if got.Code != http.StatusForbidden || errorCode(t, got) != "deploy.variables_from_token" {
		t.Errorf("%s: %d %s, want 403 deploy.variables_from_token", label, got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), tokenVariableWitness) {
		t.Errorf("%s: the refusal echoes the value: %s", label, got.Body.String())
	}
}

// requireNoDeployment : aucun ordre de déploiement n'est parti, et ni la liste
// des ordres ni l'audit ne portent la valeur témoin.
func requireNoDeployment(t *testing.T, server *testServer) {
	t.Helper()
	runs := callAPI(server.Server, http.MethodGet, "/api/actions", nil)
	if strings.Contains(runs.Body.String(), "docker.") {
		t.Errorf("an order left: %s", runs.Body.String())
	}
	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(fmt.Sprintf("%+v", event), tokenVariableWitness) {
			t.Errorf("the audit holds the value: %+v", event)
		}
	}
}

// byTokenRequest bâtit la requête qu'admitAPIToken rend au handler : le jeton
// dans le contexte, l'acteur api:<id>.
func byTokenRequest(path, serviceID, body string, token apitoken.Token) *http.Request {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.SetPathValue("id", serviceID)
	ctx := context.WithValue(request.Context(), apiTokenKey{}, token)
	return request.WithContext(audit.WithActor(ctx, audit.API(token.ID, token.Name, "")))
}

func tokenVariablesBody(field string) string {
	return `{"` + field + `":{"SMTP_PASSWORD":"` + tokenVariableWitness + `"}}`
}

// R-D3-4, par la route entière : un jeton qui porte service.deploy et envoie
// variables reçoit 403 deploy.variables_from_token, rien ne part. Le même
// corps, déposé en demande puis confirmé par une personne, aussi.
//
// P1 : la porte des jetons (readVerbBody) répond déjà 400 bad_json à tout
// champ que le verbe ne déclare pas ; tant que variables n'est dans aucun
// Body (R-SEC-4), le handler n'est jamais atteint. Ces deux sous-tests
// tiennent la lettre du ticket ; si Lucas garde le 400 de la porte, ils
// deviennent « 400 bad_json, aucun run » et le 403 n'est tenu que par
// TestR_D3_4_TheHandlerJudgesTheTokenNotTheActor.
func TestR_D3_4_ATokenThatSendsVariablesIsRefused(t *testing.T) {
	t.Run("a token with service.deploy", func(t *testing.T) {
		useRegistry(t, registryReplacing(t, verb.Default, serviceDeployStandIn()))
		server := newTestServer(t)
		id := deploySetup(t, server, "observe,docker.deploy,docker.update")
		bearer, _ := server.issueWriteToken(t, "agent-ia", "service.deploy")

		got := callBearerBody(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", bearer, tokenVariablesBody("variables"))
		requireVariablesFromToken(t, "direct", got)
		requireNoDeployment(t, server)
	})
	t.Run("the same body replayed from a confirmed request", func(t *testing.T) {
		useRegistry(t, registryReplacing(t, verb.Default, serviceDeployStandIn()))
		server := newTestServer(t)
		id := deploySetup(t, server, "observe,docker.deploy,docker.update")
		_, token := server.issueWriteToken(t, "agent-ia", "service.deploy")
		// Le corps tel qu'une demande le garderait : déposé directement, la
		// porte d'aujourd'hui ne le laisserait pas passer.
		filed, err := server.verbRequests.Submit(context.Background(), verbrequest.Submission{
			Verb: "service.deploy", ObjectName: "nextcloud", Params: map[string]string{"id": id},
			Body: tokenVariablesBody("variables"), TokenID: token.ID, TokenName: token.Name,
		})
		if err != nil {
			t.Fatal(err)
		}

		requireVariablesFromToken(t, "replayed", server.confirmRequest(filed.ID))
		requireNoDeployment(t, server)
	})
	t.Run("a token without variables still deploys", func(t *testing.T) {
		useRegistry(t, registryReplacing(t, verb.Default, serviceDeployStandIn()))
		server := newTestServer(t)
		id := deploySetup(t, server, "observe,docker.deploy,docker.update")
		bearer, _ := server.issueWriteToken(t, "agent-ia", "service.deploy")

		got := callBearerBody(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", bearer, `{}`)
		// Un verbe de niveau 1 répond par l'enveloppe des jetons : 200 et le run.
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"run_id":"`) {
			t.Fatalf("deploy without variables: %d %s, want 200 and a run (the refusal is the field, not the token)", got.Code, got.Body.String())
		}
	})
}

// R-D3-4, au handler : deployService et redeployService jugent le jeton par
// apiTokenFrom. Direct (acteur api:<id>) comme rejoué (acteur : la personne
// qui confirme, jeton dans le contexte), variables → 403, aucun run. Une
// autre casse (encoding/json la lit dans le même champ) est le même champ.
func TestR_D3_4_TheHandlerJudgesTheTokenNotTheActor(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	token := apitoken.Token{ID: "tok-ia", Name: "agent-ia", Scope: apitoken.ScopeWrite, Verbs: []string{"service.deploy"}}
	handlers := map[string]http.HandlerFunc{"deploy": server.deployService, "redeploy": server.redeployService}

	for gesture, handler := range handlers {
		path := "/api/directory/services/" + id + "/actions/" + gesture
		for _, field := range []string{"variables", "VARIABLES", "Variables"} {
			got := httptest.NewRecorder()
			handler(got, byTokenRequest(path, id, tokenVariablesBody(field), token))
			requireVariablesFromToken(t, gesture+" direct "+field, got)
		}

		person := httptest.NewRequest(http.MethodPost, "/api/verb-requests/req-1/actions/confirm", nil)
		person = person.WithContext(audit.WithActor(person.Context(), audit.Operator("lucas")))
		replay, err := verbReplayOf(person.Context(), verbrequest.Request{
			ID: "req-1", Verb: "service.deploy", Params: map[string]string{"id": id}, Body: tokenVariablesBody("variables"), OnBehalfOf: "alice-sub",
		}, token, http.MethodPost, "/api/directory/services/{id}/actions/"+gesture)
		if err != nil {
			t.Fatal(err)
		}
		if actor := audit.ActorFrom(replay.Context()); actor.Kind != audit.ActorOperator {
			t.Fatalf("the replay must carry the person as actor: %+v", actor)
		}
		got := httptest.NewRecorder()
		handler(got, replay)
		requireVariablesFromToken(t, gesture+" replayed", got)
	}
	requireNoDeployment(t, server)
}

// P3 : un champ variables présent mais vide ({} ou null) venant d'un jeton.
// Proposé : refusé lui aussi, la présence du champ suffit (le jeton n'a rien
// à y mettre). Si Lucas ne juge que le contenu, ce test part.
func TestR_D3_4_AnEmptyVariablesFieldFromATokenIsRefusedToo(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	token := apitoken.Token{ID: "tok-ia", Name: "agent-ia", Scope: apitoken.ScopeWrite, Verbs: []string{"service.deploy"}}
	path := "/api/directory/services/" + id + "/actions/deploy"
	for _, body := range []string{`{"variables":{}}`, `{"variables":null}`} {
		got := httptest.NewRecorder()
		server.deployService(got, byTokenRequest(path, id, body, token))
		requireVariablesFromToken(t, body, got)
	}
	requireNoDeployment(t, server)
}

// Piège du ticket : env n'est pas gardé « pour compatibilité ». Le .env entier
// est un champ inconnu, pour une session comme pour un jeton : 400 bad_json,
// aucun ordre, aucune autre casse ne le fait passer.
func TestR_D3_4_TheWholeEnvIsNoLongerAField(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	for _, gesture := range []string{"deploy", "redeploy"} {
		for _, body := range []map[string]any{
			{"env": "SMTP_PASSWORD=" + tokenVariableWitness + "\n"},
			{"ENV": "SMTP_PASSWORD=" + tokenVariableWitness + "\n"},
			{"env": nil},
			{"env": "SMTP_PASSWORD=x\n", "variables": map[string]string{"SMTP_PASSWORD": "y"}},
		} {
			got := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/"+gesture, body)
			if got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadJSON {
				t.Errorf("%s %v: %d %s, want 400 %s", gesture, body, got.Code, got.Body.String(), codeBadJSON)
			}
		}
	}
	requireNoDeployment(t, server)
}

// Une session n'est pas un jeton : son corps variables n'est jamais refusé
// deploy.variables_from_token (le 201 est tenu par T06-25,
// TestDeployAPI_VariablesFromASessionLeaveOnlyInTheOrder).
func TestR_D3_4_ASessionIsNotRefusedAsAToken(t *testing.T) {
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	got := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", map[string]any{
		"variables": map[string]string{"SMTP_PASSWORD": "valeur-de-session"},
	})
	if got.Code == http.StatusForbidden {
		t.Fatalf("a session was refused: %d %s", got.Code, got.Body.String())
	}
}

// La borne du corps se ramène à ce que porte variables : au moins ce qu'un
// secret d'ordre porte (agentwire.MaxSecretBytes), plus la marge de label
// (T06-21), loin des 256 Kio d'un .env entier écrit en JSON (P5).
func TestDeployAPI_TheBodyBoundIsWhatVariablesCarry(t *testing.T) {
	if maxDeployBody < agentwire.MaxSecretBytes {
		t.Errorf("maxDeployBody = %d: a session could not send what a secret carries (%d)", maxDeployBody, agentwire.MaxSecretBytes)
	}
	if maxDeployBody >= 2*agentwire.MaxSecretBytes {
		t.Errorf("maxDeployBody = %d: still the bound of the whole .env, want under %d", maxDeployBody, 2*agentwire.MaxSecretBytes)
	}
}

// Les refus du .env entier disparaissent du code : aucun fichier Go hors test
// ne cite deploy.env_invalid ni deploy.env_too_large (les catalogues sont
// tenus par web/src/components/DeployCard.variables.test.ts).
func TestR_D3_4_TheWholeEnvRefusalsAreGone(t *testing.T) {
	gone := []string{`"deploy.env_invalid"`, `"deploy.env_too_large"`}
	forEachGoFile(t, filepath.Join(moduleRoot(), "internal"), false, func(path string, _ *token.FileSet, _ *ast.File) {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range gone {
			if strings.Contains(string(source), key) {
				t.Errorf("%s still names %s", path, key)
			}
		}
	})
}

// R-D3-4 : la porte des jetons refuse par son nom tout champ de valeur du
// premier niveau (verb.IsValueField), pas seulement variables : 403, rien ne
// part, la valeur n'est pas répétée.
func TestR_D3_4_ATokenThatSendsAnyValueFieldIsRefused(t *testing.T) {
	useRegistry(t, registryReplacing(t, verb.Default, serviceDeployStandIn()))
	server := newTestServer(t)
	id := deploySetup(t, server, "observe,docker.deploy,docker.update")
	bearer, _ := server.issueWriteToken(t, "agent-ia", "service.deploy")
	for _, field := range []string{"env", "ENV", "value", "Value"} {
		got := callBearerBody(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", bearer, tokenVariablesBody(field))
		requireVariablesFromToken(t, field, got)
	}
	requireNoDeployment(t, server)
}
