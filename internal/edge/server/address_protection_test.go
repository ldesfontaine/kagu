package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// L'adresse protégée par le geste entier (T07-09) : la requête de la
// personne, le run, l'audit, la base, l'ordre signé et sa route. Valeurs
// témoins ; chaque recherche porte sur ce qu'un « sqlite3 .dump », le
// journal d'audit et le corps de l'ordre montreraient.

const (
	protectedHost = "wiki.example.org"
	ssoSecret     = "temoin-secret-sso-0b7e5a"         // gitleaks:allow
	addressSecret = "temoin-mot-de-passe-adresse-3f81" // gitleaks:allow
)

// deployedRoutedService déclare un service à adresse routed et le déploie
// par un ordre que la machine dit réussi.
func deployedRoutedService(t *testing.T, server *testServer, session *machine.Session, name, host string) (string, agentwire.OrderBody) {
	t.Helper()
	id := routedService(t, server, session, remoteID, name, host)
	return id, deployWithVariables(t, server, session, id, nil)
}

// deployWithVariables déploie un service déclaré, en posant variables dans
// son .env, et fait dire la réussite par la machine ; rend l'ordre ouvert.
func deployWithVariables(t *testing.T, server *testServer, session *machine.Session, id string, variables map[string]string) agentwire.OrderBody {
	t.Helper()
	body := map[string]any{}
	if len(variables) > 0 {
		body["variables"] = variables
	}
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy", body)
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy %s: %d %s", id, sent.Code, sent.Body.String())
	}
	order := nextOrder(t, session)
	succeed(t, server, session, order.RunID)
	return order
}

func succeed(t *testing.T, server *testServer, session *machine.Session, runID string) {
	t.Helper()
	done := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: runID, State: agentwire.ActionSucceeded}}}
	if got := signalAnnouncingSections(server, session.Token, agentwire.SignalRequest{Actions: &done}); got.Code != http.StatusNoContent {
		t.Fatalf("report %s: %d %s", runID, got.Code, got.Body.String())
	}
}

// ssoService déclare et déploie Authelia sur la machine (provides: sso),
// avec son secret dans l'.env de l'ordre, comme le guide d'installation.
func ssoService(t *testing.T, server *testServer, session *machine.Session) {
	t.Helper()
	project, err := server.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "auth"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := server.directory.CreateService(context.Background(), directory.ServiceDefinition{
		MachineID: remoteID, Name: "auth", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "auth",
		Provides:      []directory.Capability{directory.CapabilitySSO},
		Units:         []directory.UnitDefinition{{Name: "app", Image: "authelia/authelia", Version: "4.38.17"}},
		EnvironmentID: project.Environments[0].ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	order := deployWithVariables(t, server, session, created.ID, map[string]string{"AUTHELIA_SESSION_SECRET": ssoSecret})
	if !strings.Contains(string(order.Secret), ssoSecret) {
		t.Fatalf("the SSO secret did not leave in its own order: %s", order.Secret)
	}
}

// protect pose la protection de la seule adresse du service par la route
// de la personne.
func protect(t *testing.T, server *testServer, serviceID string, request map[string]any) addressProtectedJSON {
	t.Helper()
	addresses, err := server.db.ListAddresses(context.Background(), serviceID)
	if err != nil || len(addresses) != 1 {
		t.Fatalf("addresses %+v, %v", addresses, err)
	}
	path := "/api/directory/services/" + serviceID + "/addresses/" + addresses[0].ID + "/protection"
	got := callAPI(server.Server, http.MethodPut, path, request)
	if got.Code != http.StatusOK {
		t.Fatalf("protect: %d %s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), addressSecret) {
		t.Fatalf("the answer carries the password: %s", got.Body.String())
	}
	var written addressProtectedJSON
	decodeAPI(t, got, &written)
	return written
}

// paramsOf lit les paramètres d'un ordre de déploiement.
func paramsOf(t *testing.T, order agentwire.OrderBody) agentwire.DockerParams {
	t.Helper()
	var params agentwire.DockerParams
	if err := json.Unmarshal(order.Params, &params); err != nil {
		t.Fatal(err)
	}
	return params
}

// auditTextSince écrit les événements d'audit écrits après before.
func auditTextSince(t *testing.T, server *testServer, before int64) (string, []audit.Event) {
	t.Helper()
	events := server.auditSince(t, before)
	return fmt.Sprintf("%+v", events), events
}

// R-D5-9 : le forwardAuth vers le SSO de la machine est rendu sans son
// secret : la valeur témoin de l'.env d'Authelia, partie dans le secret de
// son propre ordre, n'est ni dans la route du service protégé, ni dans ses
// paramètres, ni dans la base.
func TestR_D5_9_TheSSOSecretReachesNeitherTheRouteNorTheDatabase(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	ssoService(t, server, session)
	wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)

	if sent := protect(t, server, wiki, map[string]any{"sso": true}); sent.Run != nil {
		t.Fatalf("SSO sends no order: %+v", sent.Run)
	}
	redeployed := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+wiki+"/actions/redeploy", map[string]any{})
	if redeployed.Code != http.StatusCreated {
		t.Fatalf("redeploy: %d %s", redeployed.Code, redeployed.Body.String())
	}
	order := nextOrder(t, session)
	params := paramsOf(t, order)
	if !strings.Contains(params.Route, "forwardAuth:") || !strings.Contains(params.Route, "/api/authz/forward-auth") {
		t.Fatalf("the route does not go through the SSO:\n%s", params.Route)
	}
	places := map[string]string{"route": params.Route, "params": string(order.Params), "secret": string(order.Secret), "base": testkit.DumpDatabase(t, server.state.Name())}
	for place, text := range places {
		if strings.Contains(text, ssoSecret) {
			t.Errorf("the SSO secret is in the %s", place)
		}
	}
}

// R-D5-21 : le mot de passe saisi au niveau 3 ne part que dans le secret
// de l'ordre ; ni la réponse, ni le run, ni l'audit, ni la base, ni la route,
// ni les paramètres de l'ordre ne le portent ; la base garde l'utilisateur.
func TestR_D5_21_ThePasswordReachesOnlyTheOrderSecret(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)
	before := server.latestAuditID(t)

	sent := protect(t, server, wiki, map[string]any{"basic_user": "client", "password": addressSecret})
	if sent.Run == nil {
		t.Fatal("a password sends no order")
	}
	order := nextOrder(t, session)
	var secret agentwire.DockerSecret
	if err := json.Unmarshal(order.Secret, &secret); err != nil {
		t.Fatal(err)
	}
	if len(secret.Passwords) != 1 || secret.Passwords[0] != (agentwire.AddressPassword{User: "client", Password: addressSecret}) || secret.Set != nil {
		t.Fatalf("order secret %+v: the password of client alone", secret)
	}
	params := paramsOf(t, order)
	if !params.PasswordsSent || params.EnvChange != nil || !strings.Contains(params.Route, "basicAuth:") {
		t.Fatalf("params: passwords %v, env %v, route:\n%s", params.PasswordsSent, params.EnvChange, params.Route)
	}
	succeed(t, server, session, order.RunID)

	journal, events := auditTextSince(t, server, before)
	protected := false
	for _, event := range events {
		protected = protected || event.Action == audit.ServiceAddressProtect
	}
	if !protected {
		t.Errorf("no %s in the audit: %s", audit.ServiceAddressProtect, journal)
	}
	dump := testkit.DumpDatabase(t, server.state.Name())
	if !strings.Contains(dump, "service_addresses: client") {
		t.Error("the user is not in the database")
	}
	places := map[string]string{"route": params.Route, "params": string(order.Params), "audit": journal, "base": dump}
	for place, text := range places {
		if strings.Contains(text, addressSecret) || strings.Contains(text, "$2y$") {
			t.Errorf("the password or a hash is in the %s", place)
		}
	}
}

// H1 (T07-09) : un mot de passe refusé à l'envoi (ici le service est occupé
// par un redéploiement) n'écrit pas l'utilisateur en base : sinon la route du
// déploiement suivant demanderait un mot de passe que la machine n'a jamais
// reçu, et fermerait l'adresse à tout le monde.
func TestR_D5_21_ARefusedPasswordLeavesNoUserInTheDatabase(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)

	redeployed := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+wiki+"/actions/redeploy", map[string]any{})
	if redeployed.Code != http.StatusCreated {
		t.Fatalf("redeploy: %d %s", redeployed.Code, redeployed.Body.String())
	}
	addresses, err := server.db.ListAddresses(context.Background(), wiki)
	if err != nil || len(addresses) != 1 {
		t.Fatalf("addresses %+v, %v", addresses, err)
	}
	path := "/api/directory/services/" + wiki + "/addresses/" + addresses[0].ID + "/protection"
	refused := callAPI(server.Server, http.MethodPut, path, map[string]any{"basic_user": "client", "password": addressSecret})
	if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "deploy.service_busy") {
		t.Fatalf("protect while busy: %d %s", refused.Code, refused.Body.String())
	}
	if strings.Contains(refused.Body.String(), addressSecret) {
		t.Fatalf("the refusal carries the password: %s", refused.Body.String())
	}
	stored, err := server.db.ListAddresses(context.Background(), wiki)
	if err != nil || len(stored) != 1 || stored[0].BasicUser != "" {
		t.Fatalf("the refused user was written: %+v, %v", stored, err)
	}
}

// H1, côté positif : l'utilisateur est écrit en base une fois l'ordre parti, et
// l'ordre porte déjà la route avec lui.
func TestR_D5_21_TheUserIsWrittenOnceTheOrderHasLeft(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)

	sent := protect(t, server, wiki, map[string]any{"basic_user": "client", "password": addressSecret})
	if sent.Run == nil {
		t.Fatal("the password left no order")
	}
	params := paramsOf(t, nextOrder(t, session))
	if len(params.Addresses) != 1 || params.Addresses[0].BasicUser != "client" || !params.PasswordsSent {
		t.Fatalf("the order does not carry the user: %+v", params)
	}
	stored, err := server.db.ListAddresses(context.Background(), wiki)
	if err != nil || len(stored) != 1 || stored[0].BasicUser != "client" {
		t.Fatalf("the user was not written: %+v, %v", stored, err)
	}
}

// protectionPendingOf lit, sur la fiche du service, si la protection de sa
// seule adresse attend un déploiement.
func protectionPendingOf(t *testing.T, server *testServer, serviceID string) bool {
	t.Helper()
	got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("get %s: %d %s", serviceID, got.Code, got.Body.String())
	}
	var detail declaredServiceDetailJSON
	decodeAPI(t, got, &detail)
	if len(detail.Addresses) != 1 {
		t.Fatalf("addresses %+v", detail.Addresses)
	}
	return detail.Addresses[0].ProtectionPending
}

// redeployAndSucceed redéploie le service et fait dire la réussite par la
// machine : la route en place est alors celle de la déclaration.
func redeployAndSucceed(t *testing.T, server *testServer, session *machine.Session, serviceID string) {
	t.Helper()
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/actions/redeploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("redeploy %s: %d %s", serviceID, sent.Code, sent.Body.String())
	}
	succeed(t, server, session, nextOrder(t, session).RunID)
}

// R-D5-21 : une protection que la route en place ne porte pas ne s'affiche
// jamais comme posée. Cocher le SSO ne change que la déclaration : la fiche
// dit « à déployer » jusqu'au déploiement, puis plus. Sans version, rien n'a
// été posé sur la machine : rien n'attend.
func TestR_D5_21_AProtectionTheRouteDoesNotCarryIsPending(t *testing.T) {
	server := newTestServer(t)
	session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
	ssoService(t, server, session)
	never := routedService(t, server, session, remoteID, "draft", "draft.example.org")
	if protectionPendingOf(t, server, never) {
		t.Fatal("a service that never ran has nothing pending")
	}
	wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)
	if protectionPendingOf(t, server, wiki) {
		t.Fatal("the route in place carries what the address asks: nothing is pending")
	}

	protect(t, server, wiki, map[string]any{"sso": true})
	if !protectionPendingOf(t, server, wiki) {
		t.Fatal("the SSO is ticked but the route in place does not carry it: pending")
	}
	redeployAndSucceed(t, server, session, wiki)
	if protectionPendingOf(t, server, wiki) {
		t.Fatal("the route carries the SSO since the deployment: nothing is pending")
	}

	protect(t, server, wiki, map[string]any{"sso": false})
	if !protectionPendingOf(t, server, wiki) {
		t.Fatal("removing the SSO is pending too: the route in place still carries it")
	}
	redeployAndSucceed(t, server, session, wiki)
	if protectionPendingOf(t, server, wiki) {
		t.Fatal("the route no longer carries the SSO: nothing is pending")
	}
}

// R-D5-21 (FIX-ARB140-ADRESSE) : chaque refus de l'envoi atteignable avant le
// run laisse l'adresse comme elle était : basic_user inchangé en base, aucun
// run écrit, ni le mot de passe dans la réponse.
func TestR_D5_21_ARefusedOrderLeavesTheAddressAsItWas(t *testing.T) {
	ctx := context.Background()
	refusals := []struct {
		name   string
		key    string
		refuse func(t *testing.T, server *testServer, session *machine.Session, serviceID string)
	}{
		{"service busy", "deploy.service_busy", func(t *testing.T, server *testServer, _ *machine.Session, serviceID string) {
			redeployed := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+serviceID+"/actions/redeploy", map[string]any{})
			if redeployed.Code != http.StatusCreated {
				t.Fatalf("redeploy: %d %s", redeployed.Code, redeployed.Body.String())
			}
		}},
		{"agent without docker.update@current", "deploy.agent_too_old", func(t *testing.T, server *testServer, session *machine.Session, _ string) {
			if err := server.machines.NoteOrderKinds(ctx, session.AgentID, "agent.ping@1,docker.deploy@2,docker.update@1,sealed_secret@1"); err != nil {
				t.Fatal(err)
			}
		}},
		{"right missing", "deploy.right_missing", func(t *testing.T, server *testServer, session *machine.Session, _ string) {
			status, err := server.machines.Get(ctx, remoteID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := server.machines.Connect(ctx, status.Machine, "192.0.2.21", "v0.0.1", "observe,docker.deploy", "", "", ""); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			server := newTestServer(t)
			session := connectDeployMachine(t, server, "vps-1", remoteID, "192.0.2.21")
			wiki, _ := deployedRoutedService(t, server, session, "wiki", protectedHost)
			addressesBefore, err := server.db.ListAddresses(ctx, wiki)
			if err != nil || len(addressesBefore) != 1 {
				t.Fatalf("addresses %+v, %v", addressesBefore, err)
			}
			refusal.refuse(t, server, session, wiki)
			runsBefore := callAPI(server.Server, http.MethodGet, "/api/actions", nil).Body.String()

			path := "/api/directory/services/" + wiki + "/addresses/" + addressesBefore[0].ID + "/protection"
			got := callAPI(server.Server, http.MethodPut, path, map[string]any{"basic_user": "client", "password": addressSecret})
			if got.Code != http.StatusConflict || errorCode(t, got) != refusal.key {
				t.Fatalf("protect: %d %s, want 409 %s", got.Code, got.Body.String(), refusal.key)
			}
			if strings.Contains(got.Body.String(), addressSecret) {
				t.Fatalf("the refusal carries the password: %s", got.Body.String())
			}
			addressesAfter, err := server.db.ListAddresses(ctx, wiki)
			if err != nil || len(addressesAfter) != 1 || addressesAfter[0].BasicUser != addressesBefore[0].BasicUser || addressesAfter[0].BasicUser != "" {
				t.Fatalf("the address changed: %+v, %v", addressesAfter, err)
			}
			if runsAfter := callAPI(server.Server, http.MethodGet, "/api/actions", nil).Body.String(); runsAfter != runsBefore {
				t.Fatalf("a run was written:\nbefore %s\nafter  %s", runsBefore, runsAfter)
			}
			if strings.Contains(testkit.DumpDatabase(t, server.state.Name()), addressSecret) {
				t.Fatal("the password is in the database")
			}
		})
	}
}
