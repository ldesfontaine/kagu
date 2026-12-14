package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// pastedSecretWitness est la valeur témoin collée pour STRIPE_SECRET_KEY ;
// aucune autre donnée du test ne la porte.
const pastedSecretWitness = "TEMOIN-t0630-sk-collee-dans-le-navigateur" // gitleaks:allow

// pasteDeclaration est le corps de service.declare que le navigateur envoie
// à « Appliquer » après le .env.example de D3 §3 : les réglages et leurs
// aides dans l'unité choisie (app), les noms de secrets avec leur naissance
// et leur aide. Aucune valeur de secret : elle n'a pas de champ.
func pasteDeclaration(t *testing.T, server *testServer, serviceID string) map[string]any {
	t.Helper()
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil), &service)
	request := nextcloudRequest(remoteID)
	request.Units[0].DataMounts = []dataMountRequest{{Name: "data", Path: "/var/www/html"}}
	request.EnvironmentID = service.EnvironmentID
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	units := body["units"].([]any)
	app := units[0].(map[string]any)
	app["env"] = map[string]string{"APP_URL": "https://monsite.exemple.fr", "MAIL_FROM": "site@exemple.fr"}
	app["env_help"] = map[string]string{"APP_URL": "Adresse publique du site"}
	body["secret_variables"] = []map[string]any{
		{"name": "DB_PASSWORD", "required": false, "birth": "typed", "help": "Mot de passe de la base, partagé avec le conteneur db"},
		{"name": "STRIPE_SECRET_KEY", "required": false, "birth": "typed"},
	}
	return body
}

// auditText rend chaque évènement du journal d'audit, en texte.
func auditText(t *testing.T, server *testServer) string {
	t.Helper()
	events, err := server.db.ListAuditEvents(context.Background(), audit.Query{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, event := range events {
		fmt.Fprintf(&text, "%+v\n", event)
	}
	return text.String()
}

// R-D3-12, moitié « Appliquer » : la déclaration du .env.example collé porte
// les réglages, leurs aides et les noms de secrets ; la valeur témoin de
// STRIPE_SECRET_KEY n'est ni dans la réponse, ni dans l'audit, ni en base.
// La moitié « Appliquer et déployer » ferme le ticket et attend T06-25 et
// T06-28 : elle n'est pas écrite ici.
func TestR_D3_12_ApplyCarriesNoPastedSecretValue(t *testing.T) {
	server := newTestServer(t)
	serviceID := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + serviceID

	declaration := pasteDeclaration(t, server, serviceID)
	sentDeclaration, err := json.Marshal(declaration)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sentDeclaration), pastedSecretWitness) {
		t.Fatalf("the declaration carries the value: %s", sentDeclaration)
	}
	applied := callAPI(server.Server, http.MethodPut, base, declaration)
	if applied.Code != http.StatusOK {
		t.Fatalf("Appliquer: %d %s", applied.Code, applied.Body.String())
	}
	var read map[string]any
	if err := json.Unmarshal(callAPI(server.Server, http.MethodGet, base, nil).Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	app := read["units"].([]any)[0].(map[string]any)
	if help, _ := app["env_help"].(map[string]any); help["APP_URL"] != "Adresse publique du site" {
		t.Fatalf("the help of APP_URL is not kept: %v", app["env_help"])
	}

	// La moitié « Appliquer » : rien de la valeur collée n'a pu arriver ici.
	for place, text := range map[string]string{
		"réponse de la déclaration": applied.Body.String(),
		"route des variables":       callAPI(server.Server, http.MethodGet, base+"/variables", nil).Body.String(),
		"audit":                     auditText(t, server),
		"base":                      testkit.DumpDatabase(t, server.state.Name()),
	} {
		if strings.Contains(text, pastedSecretWitness) {
			t.Errorf("%s holds the pasted value", place)
		}
	}
}

// Négatif (R-SEC-1, R-D3-12) : une déclaration qui porterait la valeur
// d'un secret, à côté de son nom, est refusée sans rien écrire et sans la
// répéter ; une valeur glissée en aide d'un secret (nom absent de env) aussi.
func TestR_D3_12_ADeclarationNeverCarriesASecretValue(t *testing.T) {
	server := newTestServer(t)
	serviceID := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + serviceID

	withValue := pasteDeclaration(t, server, serviceID)
	withValue["secret_variables"] = []map[string]any{{"name": "STRIPE_SECRET_KEY", "birth": "typed", "value": pastedSecretWitness}}
	got := callAPI(server.Server, http.MethodPut, base, withValue)
	if got.Code != http.StatusBadRequest {
		t.Errorf("a value beside a secret name: %d %s, want 400", got.Code, got.Body.String())
	}

	helpForASecret := pasteDeclaration(t, server, serviceID)
	app := helpForASecret["units"].([]any)[0].(map[string]any)
	app["env_help"] = map[string]string{"STRIPE_SECRET_KEY": pastedSecretWitness}
	got2 := callAPI(server.Server, http.MethodPut, base, helpForASecret)
	if got2.Code != http.StatusUnprocessableEntity || errorCode(t, got2) != "directory.env_help_invalid" {
		t.Errorf("a help for a name outside env: %d %s, want 422 directory.env_help_invalid", got2.Code, got2.Body.String())
	}

	for place, text := range map[string]string{
		"réponse (valeur)": got.Body.String(),
		"réponse (aide)":   got2.Body.String(),
		"fiche":            callAPI(server.Server, http.MethodGet, base, nil).Body.String(),
		"audit":            auditText(t, server),
	} {
		if strings.Contains(text, pastedSecretWitness) {
			t.Errorf("%s holds the value", place)
		}
	}
}

// R-D3-12 (ferme T06-37), moitié « Appliquer et déployer » : le navigateur
// déclare le .env.example collé (aucune valeur de secret dans le corps), puis
// déploie avec la valeur de STRIPE_SECRET_KEY dans `variables` du déploiement.
// La valeur témoin est dans le .env de la machine (le témoin positif) et nulle
// part ailleurs : ni dans une table (action_runs.params compris), ni dans
// l'audit, ni dans le corps de la déclaration, ni dans les réponses.
func TestR_D3_12_APastedSecretValueReachesOnlyTheMachineEnv(t *testing.T) {
	bench := newValueWitnessBench(t)

	declaration := pasteDeclaration(t, bench.testServer, bench.serviceID)
	sentDeclaration, err := json.Marshal(declaration)
	if err != nil {
		t.Fatal(err)
	}
	applied := callAPI(bench.Server, http.MethodPut, bench.path(""), declaration)
	if applied.Code != http.StatusOK {
		t.Fatalf("Appliquer: %d %s", applied.Code, applied.Body.String())
	}
	deployed := bench.putAndDeploy(t, "STRIPE_SECRET_KEY", pastedSecretWitness)
	if deployed.Code != http.StatusCreated {
		t.Fatalf("Appliquer et déployer: %d %s", deployed.Code, deployed.Body.String())
	}
	bench.agent.wait(t)

	if got := bench.agent.machineEnv()["STRIPE_SECRET_KEY"]; got != pastedSecretWitness {
		t.Fatalf("the .env of the machine holds %q, want the pasted value: the order did not carry it", got)
	}
	places := bench.places(t, applied.Body.String(), deployed.Body.String())
	places["declaration body"] = string(sentDeclaration)
	places["variables route"] = callAPI(bench.Server, http.MethodGet, bench.path("/variables"), nil).Body.String()
	dump := places["database dump"]
	for _, row := range []string{"action_runs: ", "audit_events: ", "docker.deploy", "STRIPE_SECRET_KEY"} {
		if !strings.Contains(dump, row) {
			t.Fatalf("the dump of the database does not hold %q: nothing it could be searched in", row)
		}
	}
	for _, found := range testkit.FindWitness(places, pastedSecretWitness) {
		t.Errorf("the pasted value is outside the .env of the machine: %s", found)
	}
}

// R-D3-12 (FIX-REVUE-T06-37), l'onglet Variables d'un service déjà déployé :
// « Appliquer et déployer » déclare, puis redéploie par /actions/redeploy avec
// la valeur dans `variables`. Même exigence que pour le premier déploiement :
// la valeur n'est que dans le .env de la machine.
func TestR_D3_12_APastedSecretValueReachesOnlyTheMachineEnvOnRedeploy(t *testing.T) {
	bench := newValueWitnessBench(t)
	first := callAPI(bench.Server, http.MethodPost, bench.path("/actions/deploy"), map[string]any{})
	if first.Code != http.StatusCreated {
		t.Fatalf("premier déploiement: %d %s", first.Code, first.Body.String())
	}
	bench.agent.wait(t)

	declaration := pasteDeclaration(t, bench.testServer, bench.serviceID)
	sentDeclaration, err := json.Marshal(declaration)
	if err != nil {
		t.Fatal(err)
	}
	applied := callAPI(bench.Server, http.MethodPut, bench.path(""), declaration)
	if applied.Code != http.StatusOK {
		t.Fatalf("Appliquer: %d %s", applied.Code, applied.Body.String())
	}
	redeployed := callAPI(bench.Server, http.MethodPost, bench.path("/actions/redeploy"), map[string]any{"variables": map[string]string{"STRIPE_SECRET_KEY": pastedSecretWitness}})
	if redeployed.Code != http.StatusCreated {
		t.Fatalf("Appliquer et redéployer: %d %s", redeployed.Code, redeployed.Body.String())
	}
	bench.agent.wait(t)

	if got := bench.agent.machineEnv()["STRIPE_SECRET_KEY"]; got != pastedSecretWitness {
		t.Fatalf("the .env of the machine holds %q, want the pasted value: the redeploy did not carry it", got)
	}
	places := bench.places(t, applied.Body.String(), redeployed.Body.String())
	places["declaration body"] = string(sentDeclaration)
	for _, found := range testkit.FindWitness(places, pastedSecretWitness) {
		t.Errorf("the pasted value is outside the .env of the machine: %s", found)
	}
}

// Négatif (R-D3-12, R-SEC-2) : une valeur collée que le serveur refuse (un
// « ' » ne s'écrit pas dans un .env de Compose) n'envoie aucun ordre, n'arrive
// pas à la machine et n'est répétée nulle part.
func TestR_D3_12_ARefusedPastedValueLeavesNoTrace(t *testing.T) {
	bench := newValueWitnessBench(t)
	const refused = "TEMOIN-t0637-refus'collee" // gitleaks:allow
	if got := callAPI(bench.Server, http.MethodPut, bench.path(""), pasteDeclaration(t, bench.testServer, bench.serviceID)); got.Code != http.StatusOK {
		t.Fatalf("Appliquer: %d %s", got.Code, got.Body.String())
	}
	got := bench.putAndDeploy(t, "STRIPE_SECRET_KEY", refused)
	if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.variable_invalid" {
		t.Fatalf("a pasted value with a quote: %d %s, want 422 deploy.variable_invalid", got.Code, got.Body.String())
	}
	if len(bench.agent.machineEnv()) != 0 {
		t.Fatalf("the machine received a value from a refused gesture: %v", bench.agent.machineEnv())
	}
	for _, found := range testkit.FindWitness(bench.places(t, got.Body.String()), refused) {
		t.Errorf("a refused pasted value left a trace: %s", found)
	}
}
