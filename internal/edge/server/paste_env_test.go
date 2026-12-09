package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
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
	body["variables"] = []map[string]any{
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

// R-D3-12 (critère D3 §8) : après « Appliquer et déployer » avec une valeur
// témoin collée pour STRIPE_SECRET_KEY, la valeur n'est dans aucune table,
// ni dans l'audit, ni dans le corps de service.declare ; elle est dans le
// .env de la machine. Le texte collé, lui, ne part jamais : seuls les noms,
// les réglages, les aides, puis la valeur dans le corps du déploiement.
func TestR_D3_12_APastedEnvIsReadInTheBrowserAndNoSecretValueReachesTheBase(t *testing.T) {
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
		"base":                      dumpDatabase(t, server),
	} {
		if strings.Contains(text, pastedSecretWitness) {
			t.Errorf("%s holds the pasted value", place)
		}
	}

	// La moitié « Appliquer et déployer » : les valeurs de secret collées
	// partent dans `variables` du déploiement (T06-25) et la valeur arrive au
	// .env de la machine par le banc de T06-28. Ni l'un ni l'autre n'est sur
	// dev : le test ne code pas à leur place, il saute ici.
	t.Skip("en attente de T06-25 (variables du déploiement) et de T06-28 (banc de la valeur témoin) : « Appliquer et déployer » n'a pas encore où poser les valeurs")
}

// Négatif (R-SEC-1, R-D3-12) : une déclaration qui porterait la valeur
// d'un secret, à côté de son nom, est refusée sans rien écrire et sans la
// répéter ; une valeur glissée en aide d'un secret (nom absent de env) aussi.
func TestR_D3_12_ADeclarationNeverCarriesASecretValue(t *testing.T) {
	server := newTestServer(t)
	serviceID := deploySetup(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + serviceID

	withValue := pasteDeclaration(t, server, serviceID)
	withValue["variables"] = []map[string]any{{"name": "STRIPE_SECRET_KEY", "birth": "typed", "value": pastedSecretWitness}}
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
