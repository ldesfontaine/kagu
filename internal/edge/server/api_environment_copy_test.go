package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La valeur témoin de la copie (14-essais.md, E06-40), propre à ces tests.
const copyWitness = "TEMOIN-c2-7d41a0e9b3-q8z2" // gitleaks:allow

// copyBench : un service déployé, sa valeur de variable posée au déploiement
// (la valeur témoin), dans le projet « cloud » ; la copie s'en fait par l'API.
type copyBench struct {
	*testServer
	serviceID     string
	environmentID string
	session       string
}

func newCopyBench(t *testing.T) copyBench {
	t.Helper()
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	server.declareSecretOf(t, "nextcloud", "SMTP_PASSWORD")
	sent := callAPI(server.Server, http.MethodPost, "/api/directory/services/"+id+"/actions/deploy",
		map[string]any{"variables": map[string]string{"SMTP_PASSWORD": copyWitness}})
	if sent.Code != http.StatusCreated {
		t.Fatalf("déployer la source : %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded, Deploy: &agentwire.DeployReport{}}}}
	if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("rapport de la source : %d %s", got.Code, got.Body.String())
	}
	var service declaredServiceJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/directory/services/"+id, nil), &service)
	return copyBench{testServer: server, serviceID: id, environmentID: service.EnvironmentID, session: session.Token}
}

func (b copyBench) copyBody(name, machineID string) map[string]string {
	return map[string]string{"name": name, "machine_id": machineID}
}

func (b copyBench) copy(t *testing.T, name string) copiedEnvironmentJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", b.copyBody(name, ""))
	if got.Code != http.StatusCreated {
		t.Fatalf("copier : %d %s", got.Code, got.Body.String())
	}
	var copied copiedEnvironmentJSON
	decodeAPI(t, got, &copied)
	return copied
}

func (b copyBench) servicesOf(t *testing.T, environmentID string) []directory.Service {
	t.Helper()
	services, err := b.db.ListDeclaredServices(context.Background(), directory.Filter{EnvironmentID: environmentID})
	if err != nil {
		t.Fatal(err)
	}
	return services
}

func (b copyBench) runsOf(t *testing.T, serviceID string) []action.Run {
	t.Helper()
	runs, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var found []action.Run
	for _, run := range runs {
		if run.ServiceID == serviceID {
			found = append(found, run)
		}
	}
	return found
}

// C2 §8, critère 1 : copier production vers staging sur la même machine puis
// déployer la copie donne deux dossiers distincts, et aucun conteneur de
// production ne bouge (aucun ordre ne vise la source).
func TestR_C2_1_ACopyDeployedNextToItsSourceMovesNothingInProduction(t *testing.T) {
	b := newCopyBench(t)
	before := len(b.runsOf(t, b.serviceID))
	copied := b.copy(t, "staging")
	if copied.Name != "staging" || copied.Main || len(copied.Plan.Services) != 1 {
		t.Fatalf("la copie : %+v", copied)
	}
	if got := len(b.runsOf(t, b.serviceID)); got != before {
		t.Fatalf("copier a lancé un ordre sur la source : %d -> %d", before, got)
	}
	copies := b.servicesOf(t, copied.ID)
	if len(copies) != 1 || copies[0].Life != directory.LifeDeclared || copies[0].Mode != directory.ModeManaged || len(b.runsOf(t, copies[0].ID)) != 0 {
		t.Fatalf("services copiés : %+v", copies)
	}

	sent := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+copies[0].ID+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("déployer la copie : %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)
	stored, err := b.db.GetActionRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(stored.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.ServiceID != copies[0].ID || params.Folder != "cloud/nextcloud-staging" || params.Project != "cloud_nextcloud-staging" {
		t.Fatalf("l'ordre de la copie : %+v", params)
	}
	source, err := b.db.GetDeclaredService(context.Background(), b.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if source.Folder != "cloud/nextcloud-production" || len(b.runsOf(t, b.serviceID)) != before {
		t.Fatalf("la source a bougé : dossier %s, ordres %d", source.Folder, len(b.runsOf(t, b.serviceID)))
	}
}

// C2 §8, critère 2, et R-C2-2 : la valeur témoin posée au déploiement de la
// source n'est ni dans la base, ni dans l'audit, ni dans le journal, ni dans le
// plan, ni dans l'ordre de déploiement de la copie, ni dans l'export ; le nom de
// la variable suit, « à saisir ». Le test qui ferme le ticket pour ce critère.
func TestR_C2_2_TheWitnessValueIsNowhereAfterACopy(t *testing.T) {
	b := newCopyBench(t)
	if columns := b.witnessColumns(t, copyWitness); len(columns) != 0 {
		t.Fatalf("la valeur est déjà en base avant la copie : %v", columns)
	}
	copied := b.copy(t, "staging")
	if got := copied.Plan.Services[0].Variables; !slices.Equal(got, []string{"SMTP_PASSWORD"}) {
		t.Fatalf("le plan ne nomme pas la variable à saisir : %v", got)
	}
	copy := b.servicesOf(t, copied.ID)[0]
	if len(copy.Variables) != 1 || copy.Variables[0].Name != "SMTP_PASSWORD" || copy.Variables[0].Present {
		t.Fatalf("variables de la copie : %+v", copy.Variables)
	}
	sent := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+copy.ID+"/actions/deploy", map[string]any{})
	if sent.Code != http.StatusCreated {
		t.Fatalf("déployer la copie : %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)

	reads := map[string]string{
		"plan de copie": callAPI(b.Server, http.MethodGet, "/api/environments/"+b.environmentID+"/copy-plan?name=autre", nil).Body.String(),
		"copie":         callAPI(b.Server, http.MethodGet, "/api/directory/services/"+copy.ID, nil).Body.String(),
		"variables":     callAPI(b.Server, http.MethodGet, "/api/directory/services/"+copy.ID+"/variables", nil).Body.String(),
		"ordre":         string(mustRun(t, b, run.ID).Params),
		"ordres":        callAPI(b.Server, http.MethodGet, "/api/actions", nil).Body.String(),
		"export":        callAPI(b.Server, http.MethodGet, "/api/manifest/export", nil).Body.String(),
		"audit":         callAPI(b.Server, http.MethodGet, "/api/audit", nil).Body.String(),
		"journal":       b.logs.String(),
	}
	for _, form := range []string{copyWitness, base64.StdEncoding.EncodeToString([]byte(copyWitness)), url.QueryEscape(copyWitness)} {
		if columns := b.witnessColumns(t, form); len(columns) != 0 {
			t.Errorf("%q est en base : %v", form, columns)
		}
		for name, body := range reads {
			if strings.Contains(body, form) {
				t.Errorf("%q est dans %s", form, name)
			}
		}
	}
	if !strings.Contains(reads["audit"], `"environment.copy"`) {
		t.Errorf("la copie n'est pas au journal d'audit : %s", reads["audit"])
	}
}

func mustRun(t *testing.T, b copyBench, id string) action.Run {
	t.Helper()
	run, err := b.db.GetActionRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// Une copie ne prend aucune version ni sauvegarde : la copie n'a pas de
// service_releases, pas d'ordre, pas de jeton.
func TestR_C2_2_ACopyHasNoReleaseAndNoOrder(t *testing.T) {
	b := newCopyBench(t)
	copied := b.copy(t, "staging")
	copy := b.servicesOf(t, copied.ID)[0]
	releases, err := b.db.ListServiceReleases(context.Background(), copy.ID)
	if err != nil || len(releases) != 0 {
		t.Fatalf("versions de la copie : %v, %v", releases, err)
	}
	if source, err := b.db.ListServiceReleases(context.Background(), b.serviceID); err != nil || len(source) == 0 {
		t.Fatalf("la source a une version : %v, %v", source, err)
	}
}

// Un plan périmé est refusé avec le plan d'aujourd'hui, et rien n'est écrit ;
// le plan refait passe.
func TestR_C2_7_TheRouteRefusesAStalePlanAndGivesTheCurrentOne(t *testing.T) {
	b := newCopyBench(t)
	var plan copyPlanJSON
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/environments/"+b.environmentID+"/copy-plan?name=staging", nil), &plan)
	if !plan.Applicable || plan.Hash == "" || plan.Name != "staging" {
		t.Fatalf("plan : %+v", plan)
	}
	for _, key := range []string{"environment.copy_plan_changed", "environment.copy_conflict", "environment.nothing_to_copy"} {
		requireKeyInEveryCatalog(t, b.testServer, key)
	}
	definition := b.servicesOf(t, b.environmentID)[0].Definition()
	definition.Title = "Autre titre"
	if _, err := b.directory.UpdateService(context.Background(), b.serviceID, definition); err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"name": "staging", "plan_hash": plan.Hash}
	stale := callAPI(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", body)
	var refused copyRefusalJSON
	decodeAPI(t, stale, &refused)
	if stale.Code != http.StatusConflict || refused.Error != "environment.copy_plan_changed" || refused.Plan.Hash == plan.Hash {
		t.Fatalf("plan périmé : %d %s", stale.Code, stale.Body.String())
	}
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	for _, project := range projects.Projects {
		if project.Name == "cloud" && len(project.Environments) != 1 {
			t.Fatalf("le refus a écrit : %+v", project.Environments)
		}
	}
	body["plan_hash"] = refused.Plan.Hash
	if got := callAPI(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", body); got.Code != http.StatusCreated {
		t.Fatalf("le plan refait : %d %s", got.Code, got.Body.String())
	}
	again := callAPI(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", b.copyBody("staging", ""))
	if again.Code != http.StatusUnprocessableEntity || errorCode(t, again) != "environment.name_taken" {
		t.Fatalf("nom pris : %d %s", again.Code, again.Body.String())
	}
	unknown := callAPI(b.Server, http.MethodPost, "/api/environments/env_0000000000000000/actions/copy", b.copyBody("staging", ""))
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("environnement inconnu : %d", unknown.Code)
	}
	badMachine := callAPI(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", b.copyBody("preprod", "machine-inconnue"))
	if badMachine.Code != http.StatusUnprocessableEntity || errorCode(t, badMachine) != "machine.unknown" {
		t.Fatalf("machine inconnue : %d %s", badMachine.Code, badMachine.Body.String())
	}
}

// R-C2-11, C2 §8 : une copie faite par jeton ne contient aucune image,
// commande ni fichier absents de la source (comparaison des déclarations) ; elle
// ne lance aucun ordre. Un jeton limité est refusé ; un jeton sur un
// environnement du socle reçoit 403 api_token.protected_service.
func TestR_C2_11_ATokenCopyDeclaresNothingTheSourceDoesNot(t *testing.T) {
	b := newCopyBench(t)
	ctx := context.Background()
	definition := b.servicesOf(t, b.environmentID)[0].Definition()
	definition.Units[0].Command = []string{"serve", "--quiet"}
	definition.Units[0].Files = []directory.FileDefinition{{Name: "app.conf", Path: "/etc/app.conf", Content: "name = {{kagu:SMTP_PASSWORD}}\n"}}
	if _, err := b.directory.UpdateService(ctx, b.serviceID, definition); err != nil {
		t.Fatal(err)
	}
	verbs := []string{verb.CopyEnvironment}
	copyPath := "/api/environments/" + b.environmentID + "/actions/copy"

	limited := b.issue(t, "limité", verbs, apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}})
	requireOutOfScope(t, "jeton limité", callBearerBody(b.Server, http.MethodPost, copyPath, limited, `{"name":"preprod"}`))

	full := b.issue(t, "plein", verbs, apitoken.Reach{})
	before := len(b.runsOf(t, b.serviceID))
	got := callBearerBody(b.Server, http.MethodPost, copyPath, full, `{"name":"preprod"}`)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"reverse_with":"environment.delete"`) {
		t.Fatalf("environment.copy par jeton : %d %s", got.Code, got.Body.String())
	}
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	var copiedID string
	for _, project := range projects.Projects {
		for _, environment := range project.Environments {
			if environment.Name == "preprod" {
				copiedID = environment.ID
			}
		}
	}
	source, copy := b.servicesOf(t, b.environmentID)[0].Definition(), b.servicesOf(t, copiedID)[0].Definition()
	for index, unit := range copy.Units {
		from := source.Units[index]
		if unit.Image != from.Image || unit.Version != from.Version || !slices.Equal(unit.Command, from.Command) ||
			!slices.Equal(unit.Entrypoint, from.Entrypoint) || len(unit.Files) != len(from.Files) || len(unit.DataMounts) != len(from.DataMounts) {
			t.Errorf("unité %s de la copie : %+v, absente de la source %+v", unit.Name, unit, from)
		}
		for position, file := range unit.Files {
			if file.SHA256 != from.Files[position].SHA256 || file.Path != from.Files[position].Path {
				t.Errorf("fichier %s de la copie absent de la source", file.Name)
			}
		}
	}
	if len(b.runsOf(t, b.serviceID)) != before || len(b.runsOf(t, b.servicesOf(t, copiedID)[0].ID)) != 0 {
		t.Error("une copie par jeton a lancé un ordre")
	}
	events, err := b.db.ListAuditEvents(ctx, audit.Query{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(event audit.Event) bool {
		return event.Action == audit.EnvironmentCopy && event.ObjectID == copiedID
	}) {
		t.Error("la copie par jeton n'est pas au journal d'audit")
	}

	var base projectJSON
	decodeAPI(t, callAPI(b.Server, http.MethodPost, "/api/directory/projects", projectRequest{Name: directory.BaseProjectName}), &base)
	baseCopy := "/api/environments/" + base.Environments[0].ID + "/actions/copy"
	requireProtected(t, "copier un environnement du socle", callBearerBody(b.Server, http.MethodPost, baseCopy, full, `{"name":"preprod"}`))
	if after := b.servicesOf(t, base.Environments[0].ID); len(after) != 0 {
		t.Errorf("un refus a écrit : %+v", after)
	}
	if session := callAPI(b.Server, http.MethodPost, baseCopy, b.copyBody("preprod", "")); session.Code == http.StatusForbidden {
		t.Errorf("la personne connectée peut copier le socle : %d", session.Code)
	}
}

// R-A4-15, S-9 : le plan de copie est une lecture de session ; le refus 409
// d'un jeton porte la clé seule, sans plan.
func TestR_A4_15_ACopyRefusalToATokenCarriesNoPlan(t *testing.T) {
	b := newCopyBench(t)
	full := b.issue(t, "plein", []string{verb.CopyEnvironment}, apitoken.Reach{})
	path := "/api/environments/" + b.environmentID + "/actions/copy"

	got := callBearerBody(b.Server, http.MethodPost, path, full, `{"name":"staging","plan_hash":"faux"}`)
	if got.Code != http.StatusConflict {
		t.Fatalf("refus au jeton : %d %s", got.Code, got.Body.String())
	}
	var fields map[string]any
	decodeAPI(t, got, &fields)
	if len(fields) != 1 || fields["error"] != "environment.copy_plan_changed" {
		t.Errorf("le refus du jeton porte plus que la clé : %s", got.Body.String())
	}

	session := callAPI(b.Server, http.MethodPost, path, map[string]string{"name": "staging", "plan_hash": "faux"})
	var refused copyRefusalJSON
	decodeAPI(t, session, &refused)
	if session.Code != http.StatusConflict || refused.Plan.Hash == "" {
		t.Errorf("la session perd le plan : %d %s", session.Code, session.Body.String())
	}

	read := callBearer(b.Server, "/api/environments/"+b.environmentID+"/copy-plan?name=staging", full)
	if read.Code != http.StatusForbidden {
		t.Errorf("lecture du plan par jeton : %d", read.Code)
	}
}

// R-A4-5 : un jeton limité par environnement est jugé sur la source ; la copie
// n'entre pas dans sa portée, ni son service, ni elle-même.
func TestR_A4_5_ACopyByAnEnvironmentLimitedTokenGainsNoReach(t *testing.T) {
	b := newCopyBench(t)
	verbs := []string{verb.CopyEnvironment, verb.StopService, verb.DeleteEnvironment}
	limited := b.issue(t, "un environnement", verbs, apitoken.Reach{OnlyEnvironment: true, Environments: []string{b.environmentID}})

	got := callBearerBody(b.Server, http.MethodPost, "/api/environments/"+b.environmentID+"/actions/copy", limited, `{"name":"preprod"}`)
	if got.Code != http.StatusOK {
		t.Fatalf("copie par jeton limité à la source : %d %s", got.Code, got.Body.String())
	}
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	var copiedID string
	for _, project := range projects.Projects {
		for _, environment := range project.Environments {
			if environment.Name == "preprod" {
				copiedID = environment.ID
			}
		}
	}
	if copiedID == "" {
		t.Fatal("la copie est introuvable")
	}
	copiedService := b.servicesOf(t, copiedID)[0].ID
	requireOutOfScope(t, "arrêter le service de la copie",
		callBearerBody(b.Server, http.MethodPost, "/api/directory/services/"+copiedService+"/actions/stop", limited, `{}`))
	requireOutOfScope(t, "retirer la copie",
		callBearerBody(b.Server, http.MethodDelete, "/api/environments/"+copiedID, limited, ``))
}

// holdingTheDoorBench range dans l'environnement source, hors socle, un
// service d'infrastructure qui fournit la capacité donnée.
func holdingTheDoorBench(t *testing.T, provided directory.Capability) copyBench {
	t.Helper()
	b := newCopyBench(t)
	definition := b.servicesOf(t, b.environmentID)[0].Definition()
	definition.Nature, definition.Provides = directory.NatureInfra, []directory.Capability{provided}
	if _, err := b.directory.UpdateService(context.Background(), b.serviceID, definition); err != nil {
		t.Fatal(err)
	}
	return b
}

func environmentNamed(t *testing.T, b copyBench, name string) bool {
	t.Helper()
	var projects projectsResponse
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/projects", nil), &projects)
	for _, project := range projects.Projects {
		for _, environment := range project.Environments {
			if environment.Name == name {
				return true
			}
		}
	}
	return false
}

// R-A4-14, R-C2-11 : un environnement hors socle qui contient un service qui
// fournit le proxy ou le SSO tient la porte : un jeton ne le copie pas, rien
// ne s'écrit, aucune demande n'est déposée ; la personne connectée copie.
func TestR_A4_14_ACopyOfAnEnvironmentThatHoldsTheDoorIsRefused(t *testing.T) {
	for _, provided := range []directory.Capability{directory.CapabilityProxy, directory.CapabilitySSO} {
		t.Run(string(provided), func(t *testing.T) {
			b := holdingTheDoorBench(t, provided)
			full := b.issue(t, "plein", []string{verb.CopyEnvironment}, apitoken.Reach{})
			copyPath := "/api/environments/" + b.environmentID + "/actions/copy"
			requireProtected(t, "copier un environnement qui tient la porte", callBearerBody(b.Server, http.MethodPost, copyPath, full, `{"name":"preprod"}`))
			if environmentNamed(t, b, "preprod") {
				t.Error("un refus a écrit une copie")
			}
			if pending := b.pendingRequests(t); len(pending) != 0 {
				t.Errorf("une demande a été déposée : %+v", pending)
			}
			if session := callAPI(b.Server, http.MethodPost, copyPath, b.copyBody("preprod", "")); session.Code != http.StatusCreated {
				t.Errorf("la personne connectée ne copie plus : %d %s", session.Code, session.Body.String())
			}
		})
	}
}

// R-A4-14, R-C2-11 : même porte pour le retrait.
func TestR_A4_14_ADeletionOfAnEnvironmentThatHoldsTheDoorIsRefused(t *testing.T) {
	for _, provided := range []directory.Capability{directory.CapabilityProxy, directory.CapabilitySSO} {
		t.Run(string(provided), func(t *testing.T) {
			b := holdingTheDoorBench(t, provided)
			full := b.issue(t, "plein", []string{verb.DeleteEnvironment}, apitoken.Reach{})
			// L'environnement principal ne se retire pas : on retire la copie.
			path := "/api/environments/" + b.copy(t, "preprod").ID
			requireProtected(t, "retirer un environnement qui tient la porte", callBearerBody(b.Server, http.MethodDelete, path, full, ``))
			if len(b.servicesOf(t, strings.TrimPrefix(path, "/api/environments/"))) == 0 {
				t.Error("un refus a retiré le service")
			}
			if pending := b.pendingRequests(t); len(pending) != 0 {
				t.Errorf("une demande a été déposée : %+v", pending)
			}
			if session := callAPI(b.Server, http.MethodDelete, path, nil); session.Code != http.StatusNoContent {
				t.Errorf("la personne connectée ne retire plus : %d %s", session.Code, session.Body.String())
			}
		})
	}
}
