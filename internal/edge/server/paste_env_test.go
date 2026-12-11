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
