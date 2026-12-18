package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// PREP T08-04 : R-D6-11 (le niveau d'un jeton), R-D6-2 et R-MODE-1 (rien ne
// distingue le service installé), R-D6-12 (la catégorie), R-D6-6 (les quatre
// champs), R-D6-14 (le premier compte). Les modèles et la route sont ceux de
// catalog_assistant_prep_test.go.

const catalogInstallVerb = "catalog.install"

// pendingRaw rend les demandes en attente telles que l'écran les lit, sans
// passer par un type Go : « adds » est la forme proposée de « Ce que ça
// ajoute » dans la carte de demande.
func (ts *testServer) pendingRaw(t *testing.T) []map[string]json.RawMessage {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/verb-requests", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("list: %d %s", got.Code, got.Body.String())
	}
	var response struct {
		Requests []map[string]json.RawMessage `json:"requests"`
	}
	decodeAPI(t, got, &response)
	return response.Requests
}

func (ts *testServer) tokenInstall(bearer string, request installRequest, t *testing.T) (code int, body string) {
	t.Helper()
	got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer, request.body(t))
	return got.Code, got.Body.String()
}

// --- R-D6-11 : par jeton, une demande (niveau 2) ---

// R-D6-11 (critère 7) : un jeton qui appelle catalog.install reçoit 202 et
// une demande ; l'annuaire ne change pas. La demande montre « Ce que ça
// ajoute » (le plan d'apply, les unités et les images, rien d'écrit). Une
// personne la confirme : le service est écrit, l'audit nomme l'opérateur.
func TestR_D6_11_ATokenGetsA202AndARequestThatShowsWhatItAdds(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	before := ts.directoryCounts(t)

	got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer,
		installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b"}.body(t))

	reply := requireRequestOf(t, "install by token", got, catalogInstallVerb)
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v: a request writes nothing", before, after)
	}
	var shown map[string]json.RawMessage
	for _, request := range ts.pendingRaw(t) {
		var id string
		_ = json.Unmarshal(request["id"], &id)
		if id == reply.RequestID {
			shown = request
		}
	}
	if shown == nil {
		t.Fatalf("the request %s is not in the pending list", reply.RequestID)
	}
	var adds struct {
		Units []struct {
			Name  string `json:"name"`
			Image string `json:"image"`
		} `json:"units"`
		Folders []string `json:"folders"`
	}
	if json.Unmarshal(shown["adds"], &adds) != nil || len(adds.Units) != 2 || adds.Units[0].Name != "app" || adds.Units[1].Name != "db" {
		t.Fatalf("the request carries no « Ce que ça ajoute » (adds): %s", shown["adds"])
	}
	for _, forbidden := range []string{"secrets", "password"} {
		if strings.Contains(strings.ToLower(string(shown["body"])), forbidden) {
			t.Errorf("the body of the request carries %q: %s", forbidden, shown["body"])
		}
	}

	auditBefore := ts.latestAuditID(t)
	if confirmed := ts.confirmRequest(reply.RequestID); confirmed.Code != http.StatusOK && confirmed.Code != http.StatusCreated {
		t.Fatalf("confirm: %d %s", confirmed.Code, confirmed.Body.String())
	}
	if after := ts.directoryCounts(t); after.services != before.services+1 || after.projects != before.projects {
		t.Fatalf("after the confirmation %+v -> %+v: want the service alone", before, after)
	}
	written := false
	for _, event := range ts.auditSince(t, auditBefore) {
		if event.Action == audit.ServiceInstall {
			written = true
			if event.Actor.Kind != audit.ActorOperator {
				t.Errorf("event %+v: the person who confirmed is the actor", event)
			}
		}
	}
	if !written {
		t.Error("the confirmation wrote no service.install event")
	}
}

// R-D6-11 : cela vaut pour tout jeton, sans limite de portée, avec ou sans
// durée. Piège du ticket : laisser catalog.install au niveau 1 pour un jeton
// (il installerait seul, 201).
func TestR_D6_11_NoTokenInstallsAloneWhateverItsSettings(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	allVerbs, _ := ts.issueWriteToken(t, "everything", allVerbIDs()...)
	only, _ := ts.issueWriteToken(t, "only-install", catalogInstallVerb)
	before := ts.directoryCounts(t)

	for label, bearer := range map[string]string{"every verb": allVerbs, "the install alone": only} {
		code, body := ts.tokenInstall(bearer, installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b"}, t)
		if code != http.StatusAccepted {
			t.Errorf("%s: %d %s, want 202", label, code, body)
		}
	}
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v: a token never writes the directory by itself", before, after)
	}
}

// R-D6-11 (critère 7), R-GESTE-6 : vers « socle », refus : aucune demande
// déposée, l'annuaire inchangé. Le refus se juge avant le niveau (R-A4-14).
func TestR_D6_11_AnInstallIntoSocleByATokenIsRefusedAndAsksNothing(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: directory.BaseProjectName}); err != nil {
		t.Fatal(err)
	}
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	before, waiting := ts.directoryCounts(t), len(ts.pendingRaw(t))

	for _, request := range []installRequest{
		{Model: "wordpress", MachineID: remoteID, Project: directory.BaseProjectName},
		{Model: "wordpress", MachineID: remoteID, Project: directory.BaseProjectName, Environment: "preprod"},
	} {
		got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer, request.body(t))
		if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenProtected {
			t.Errorf("%+v: %d %s, want 403 %s", request, got.Code, got.Body.String(), codeAPITokenProtected)
		}
	}
	if after := ts.directoryCounts(t); after != before || len(ts.pendingRaw(t)) != waiting {
		t.Fatalf("counts %+v -> %+v, requests %d -> %d: the refusal leaves nothing", before, after, waiting, len(ts.pendingRaw(t)))
	}
}

// R-D6-11 : un modèle nature infra (le proxy, le SSO) ne s'installe que dans
// « socle », hors de portée de tout jeton : refusé à un jeton quel que soit le
// projet nommé, aucune demande déposée.
func TestR_D6_11_AnInfraModelIsOutOfReachOfEveryToken(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, infraModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	before, waiting := ts.directoryCounts(t), len(ts.pendingRaw(t))

	for _, project := range []string{"", "client-b", directory.BaseProjectName} {
		code, body := ts.tokenInstall(bearer, installRequest{Model: "authelia", MachineID: remoteID, Project: project}, t)
		if code != http.StatusForbidden {
			t.Errorf("project %q: %d %s, want 403", project, code, body)
		}
	}
	if after := ts.directoryCounts(t); after != before || len(ts.pendingRaw(t)) != waiting {
		t.Fatalf("counts %+v -> %+v: nothing is asked, nothing is written", before, after)
	}
}

// Critère 6 : un jeton borné ne crée pas de projet. Limité à des machines, il
// est refusé (out_of_scope) pour un projet neuf comme pour un projet qui
// existe, jusqu'à la portée par environnement (T11-03) ; aucune demande, rien
// d'écrit. Le projet créé d'office est réservé à une personne.
func TestR_D6_11_ALimitedTokenCreatesNoProjectAndAsksNothing(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	cleartext, _, err := ts.apiTokens.Create(context.Background(), apitoken.Request{
		Client: "test", Name: "limited", Scope: apitoken.ScopeWrite, Verbs: []string{catalogInstallVerb},
		Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, waiting := ts.directoryCounts(t), len(ts.pendingRaw(t))

	for _, request := range []installRequest{
		{Model: "wordpress", MachineID: remoteID, Project: "acme"},
		{Model: "wordpress", MachineID: remoteID, Project: "acme", Environment: "preprod"},
		{Model: "wordpress", MachineID: remoteID},
		{Model: "wordpress", MachineID: remoteID, Project: "client-b"},
		{Model: "wordpress", MachineID: remoteID, Project: "client-b", Environment: "preprod"},
	} {
		got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, cleartext, request.body(t))
		if got.Code == http.StatusAccepted || got.Code == http.StatusCreated || got.Code < 400 {
			t.Errorf("%+v: %d %s, want a refusal", request, got.Code, got.Body.String())
		}
	}
	if after := ts.directoryCounts(t); after != before || len(ts.pendingRaw(t)) != waiting {
		t.Fatalf("counts %+v -> %+v, requests %d -> %d", before, after, waiting, len(ts.pendingRaw(t)))
	}
	if _, found := ts.projectNamed(t, "acme"); found {
		t.Fatal("a limited token made the project acme")
	}
}

// Un jeton, même sans limite, ne crée aucun projet : il en nomme un qui existe.
func TestR_D6_11_AnUnlimitedTokenCreatesNoProjectEither(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	before, waiting := ts.directoryCounts(t), len(ts.pendingRaw(t))

	got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer, installRequest{Model: "wordpress", MachineID: remoteID, Project: "ghost"}.body(t))

	if got.Code < 400 || got.Code >= 500 || ts.directoryCounts(t) != before || len(ts.pendingRaw(t)) != waiting {
		t.Fatalf("%d %s: want a refusal and nothing asked or written", got.Code, got.Body.String())
	}
}

// Un jeton sans le verbe ne fait rien : 403 verb_forbidden, aucune demande.
func TestR_D6_11_ATokenWithoutTheVerbCannotAsk(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	bearer, _ := ts.issueWriteToken(t, "agent", verb.DeclareService)

	got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer, installRequest{Model: "wordpress", MachineID: remoteID}.body(t))

	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenVerbForbidden || len(ts.pendingRaw(t)) != 0 {
		t.Fatalf("%d %s, want 403 %s and no request", got.Code, got.Body.String(), codeAPITokenVerbForbidden)
	}
}

// R-SEC-4, D6 §3 : un jeton ne saisit aucun secret et n'installe pas un
// modèle qui en exige un. Le corps d'une demande est gardé en clair en base
// et montré à l'écran : un secret n'y entre jamais.
func TestR_D6_11_ATokenNeverCarriesASecretNorInstallsAModelThatNeedsOne(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	ts.seedAssistantModel(t, vaultwardenModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	const secret = "Un-secret-de-jeton-7531"

	withSecret, _ := ts.tokenInstall(bearer, installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b", Secrets: map[string]string{"X": secret}}, t)
	needsOne, _ := ts.tokenInstall(bearer, installRequest{Model: "vaultwarden", MachineID: remoteID, Project: "client-b"}, t)

	for label, code := range map[string]int{"a token that sends a secret": withSecret, "a model that needs a typed secret": needsOne} {
		if code < 400 || code >= 500 {
			t.Errorf("%s: %d, want a 4xx refusal", label, code)
		}
	}
	if len(ts.pendingRaw(t)) != 0 {
		t.Fatalf("a request was filed: %v", ts.pendingRaw(t))
	}
	if dump := testkit.DumpDatabase(t, ts.state.Name()); strings.Contains(dump, secret) {
		t.Fatal("the secret of the token is in the database")
	}
}

// D6 §6 : « la confirmation porte l'empreinte du modèle ; si elle a changé,
// le modèle a changé, relis ». La demande d'un jeton garde l'empreinte vue à
// la demande ; un import qui change le modèle avant la confirmation la fait
// refuser (409), sans rien écrire.
func TestR_D6_11_AModelThatChangedBeforeTheConfirmationIsNotInstalled(t *testing.T) {
	ts := newAssistantBench(t)
	model := ts.seedAssistantModel(t, wordpressModel())
	if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "client-b"}); err != nil {
		t.Fatal(err)
	}
	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	got := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer,
		installRequest{Model: "wordpress", MachineID: remoteID, Project: "client-b"}.body(t))
	reply := requireRequestOf(t, "ask", got, catalogInstallVerb)
	changed := model
	changed.Version = 3
	ts.replaceAssistantModel(t, changed)
	before := ts.directoryCounts(t)

	confirmed := ts.confirmRequest(reply.RequestID)

	if confirmed.Code != http.StatusConflict {
		t.Fatalf("confirm: %d %s, want 409", confirmed.Code, confirmed.Body.String())
	}
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v: the changed model wrote something", before, after)
	}
}

// requireRequestOf vérifie qu'une réponse est une demande déposée pour ce
// verbe (requireRequest de l'existant est celle de service.declare).
func requireRequestOf(t *testing.T, label string, got interface {
	Result() *http.Response
}, verbID string) verbRequestReplyJSON {
	t.Helper()
	response := got.Result()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("%s: %d, want 202", label, response.StatusCode)
	}
	var reply verbRequestReplyJSON
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply.Verb != verbID || reply.RequestID == "" || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
	return reply
}

// --- R-D6-2, R-MODE-1, R-D6-12 : rien ne distingue le service installé ---

// serviceJSONOf lit le service tel que l'API le rend.
func (ts *testServer) serviceJSONOf(t *testing.T, id string) map[string]any {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/directory/services/"+id, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("service %s: %d %s", id, got.Code, got.Body.String())
	}
	var found map[string]any
	decodeAPI(t, got, &found)
	return found
}

// R-D6-2, R-MODE-1 (critères du ticket) : le service installé ne diffère d'un
// service écrit à la main que par « vient de nom@version ». La définition du
// service installé, redéclarée à la main ailleurs, donne le même service :
// mêmes unités, même nature, même catégorie, même origine, même déclarant,
// même mode. Le seul champ en plus est model, avec nom, version, empreinte.
func TestR_D6_2_TheInstalledServiceDiffersFromAHandWrittenOneOnlyByItsModel(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	service := ts.declaredService(t, installed.Service.ID)

	other, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: "by-hand"})
	if err != nil {
		t.Fatal(err)
	}
	definition := service.Definition()
	definition.EnvironmentID, definition.ComposeProject = other.Environments[0].ID, "by-hand_wordpress-production"
	written, err := ts.directory.CreateService(context.Background(), definition)
	if err != nil {
		t.Fatal(err)
	}
	byHand := ts.declaredService(t, written.ID)

	if service.Nature != byHand.Nature || service.Category != byHand.Category || service.Origin != byHand.Origin ||
		service.DeclaredBy != byHand.DeclaredBy || service.Title != byHand.Title || service.PublicURL != byHand.PublicURL ||
		!slices.Equal(service.Provides, byHand.Provides) {
		t.Errorf("installed %+v, by hand %+v", service, byHand)
	}
	if len(service.Units) != len(byHand.Units) {
		t.Fatalf("units %d and %d", len(service.Units), len(byHand.Units))
	}
	for index, unit := range service.Units {
		other := byHand.Units[index]
		if unit.Name != other.Name || unit.Image != other.Image || unit.Version != other.Version || unit.Digest != other.Digest ||
			!slices.Equal(unit.Ports, other.Ports) || !slices.Equal(unit.DataMounts, other.DataMounts) || unit.UpdatePolicy != other.UpdatePolicy {
			t.Errorf("unit %d: installed %+v, by hand %+v", index, unit, other)
		}
	}

	installedJSON, handJSON := ts.serviceJSONOf(t, service.ID), ts.serviceJSONOf(t, byHand.ID)
	if model, _ := installedJSON["model"].(map[string]any); model["name"] != "wordpress" || model["version"] != float64(2) || model["digest"] == "" {
		t.Errorf("model of the installed service %v: want wordpress@2 with its digest", installedJSON["model"])
	}
	if handJSON["model"] != nil {
		t.Errorf("the hand-written service says it comes from %v", handJSON["model"])
	}
	for _, key := range []string{"model", "id", "name", "compose_project", "environment_id", "project_id", "created_at", "updated_at", "units", "state", "public_url"} {
		delete(installedJSON, key)
		delete(handJSON, key)
	}
	left, _ := json.Marshal(installedJSON)
	right, _ := json.Marshal(handJSON)
	if string(left) != string(right) {
		t.Errorf("the two services differ by more than their model:\n installed %s\n by hand   %s", left, right)
	}
}

// R-MODE-1 : un modèle donne toujours un service géré ; après l'installation,
// rien ne le distingue d'un service géré à la main. Le mode et la vie ne
// s'écrivent que par la prise en main (Directory.ManageService, au premier
// « Déployer », ARB-18) : l'installation ne les pose pas à part. Elle range
// le service pour que son dossier se déduise (R-D1-9) : prête à la prise en
// main, comme un service rangé à la main (P7).
func TestR_MODE_1_AnInstalledServiceIsTakenInHandLikeAHandWrittenOne(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	before := ts.declaredService(t, installed.Service.ID)
	if _, placed := before.PlannedFolder(); !placed {
		t.Fatal("an installed service is ranged: its folder is known before the first deploy")
	}

	managed, err := ts.directory.ManageService(context.Background(), installed.Service.ID, directory.ManagedByDeploy)
	if err != nil {
		t.Fatalf("the first deploy cannot take the installed service in hand: %v", err)
	}

	if managed.Mode != directory.ModeManaged || managed.Life != directory.LifeDeclared || managed.Folder != "acme/wordpress-production" {
		t.Errorf("service %+v: want managed, declared, folder acme/wordpress-production", managed)
	}
	if after := ts.serviceJSONOf(t, installed.Service.ID); after["model"] == nil {
		t.Error("taking it in hand lost where it comes from")
	}
}

// R-D6-12 (critère 8) : un modèle `category: files` installé donne un service
// dont ShownCategory() vaut files, sans traduction ; la catégorie est posée
// comme celle du service (pas déduite de l'image).
func TestR_D6_12_AnInstalledModelOfCategoryFilesShowsFiles(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, nextcloudModel())
	installed := ts.mustInstall(t, installRequest{Model: "nextcloud", MachineID: remoteID, Project: "acme", Name: "files"})

	service := ts.declaredService(t, installed.Service.ID)

	if string(service.Category) != "files" || string(service.ShownCategory()) != "files" {
		t.Errorf("category %q, shown %q, want files", service.Category, service.ShownCategory())
	}
	if shown := ts.serviceJSONOf(t, service.ID)["category_shown"]; shown != "files" {
		t.Errorf("category_shown %v, want files", shown)
	}
}

// --- R-D6-6 : les quatre champs, la page ---

// R-D6-6 (critère 1, 2) : quatre champs préremplis : « Projet » porte le nom
// du modèle, « Environnement » « production », « Secrets » dit les noms tirés
// sur la machine ; aucun secret saisi n'est demandé quand le modèle n'en a pas.
func TestR_D6_6_TheFormHasFourPrefilledFields(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	form := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}})

	if form.Project.Value != "wordpress" || form.Project.Exists || form.Environment.Value != "production" || form.Environment.Exists {
		t.Errorf("form %+v: want project wordpress and environment production, both new", form)
	}
	if !slices.Equal(form.Secrets.Drawn, []string{"MARIADB_PASSWORD"}) || len(form.Secrets.Typed) != 0 {
		t.Errorf("secrets %+v: one name drawn on the machine, nothing to type", form.Secrets)
	}
	if form.Folder != "wordpress/wordpress-production" {
		t.Errorf("folder %q", form.Folder)
	}
}

// R-D6-6 : un secret `typed` requis ouvre son champ ; un facultatif reste
// replié. Le premier compte (R-D6-14 a) : un seul mot de passe saisi, celui du
// compte d'administration.
func TestR_D6_6_ARequiredTypedSecretOpensItsFieldAndAnOptionalOneStaysFolded(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, vaultwardenModel())

	form := ts.assistantForm(t, "vaultwarden", url.Values{"machine": {remoteID}})

	if len(form.Secrets.Typed) != 2 {
		t.Fatalf("typed %+v, want the two the model declares", form.Secrets.Typed)
	}
	for _, typed := range form.Secrets.Typed {
		wantOpen := typed.Name == "ADMIN_PASSWORD"
		if typed.Open != wantOpen || typed.Required != wantOpen {
			t.Errorf("%+v: only the required one is open", typed)
		}
	}
}

// R-D6-6 : « Projet » propose les projets qui existent (à la frappe) ; un
// projet choisi est dit existant, avec ses environnements ; « socle » n'est
// pas proposé pour une application.
func TestR_D6_6_TheProjectFieldOffersTheProjectsThatExist(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	for _, name := range []string{"acme", "client-b", directory.BaseProjectName} {
		if _, err := ts.directory.CreateProject(context.Background(), directory.ProjectDefinition{Name: name}); err != nil {
			t.Fatal(err)
		}
	}

	form := ts.assistantForm(t, "wordpress", url.Values{"project": {"acme"}})

	if !form.Project.Exists || !slices.Contains(form.Project.Choices, "acme") || !slices.Contains(form.Project.Choices, "client-b") {
		t.Errorf("project %+v: want the existing projects offered, acme chosen", form.Project)
	}
	if slices.Contains(form.Project.Choices, directory.BaseProjectName) {
		t.Errorf("choices %v offer socle to an application", form.Project.Choices)
	}
	if !slices.Contains(form.Environment.Choices, "production") || !form.Environment.Exists {
		t.Errorf("environment %+v: production is the main one of acme", form.Environment)
	}
}

// R-D6-6, D6 §5 : sous « Plus de réglages », le nom du service (« -2 » s'il
// est pris dans l'environnement sur cette machine) ; le serveur le dit.
func TestR_D6_6_TheServiceNameFoldedAwayBecomesTwoWhenTaken(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})

	taken := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}, "project": {"acme"}, "environment": {"production"}})
	elsewhere := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}, "project": {"client-b"}})

	if taken.More.ServiceName != "wordpress-2" || elsewhere.More.ServiceName != "wordpress" {
		t.Errorf("names %q and %q, want wordpress-2 and wordpress", taken.More.ServiceName, elsewhere.More.ServiceName)
	}
}

// R-D6-6 : « Sur quelle machine ? » n'apparaît que s'il y en a plusieurs ; une
// machine sans droit docker.deploy est grisée avec sa raison et la ligne
// `grant` (A3, le même Fix que partout), jamais cachée.
func TestR_D6_6_AMachineWithoutDockerDeployIsGreyedWithItsReasonAndTheGrantLine(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	connectMachineWithRights(t, ts, "vps-lyon-2", "66666666-2222-4333-8444-555555555555", "observe")

	form := ts.assistantForm(t, "wordpress", url.Values{})

	if !form.More.ChooseMachine {
		t.Error("two machines: the field is offered")
	}
	greyed := 0
	for _, machine := range form.More.Machines {
		switch machine.ID {
		case remoteID:
			if !machine.Usable {
				t.Errorf("%s has docker.deploy and is greyed: %+v", machine.ID, machine)
			}
		case "66666666-2222-4333-8444-555555555555":
			greyed++
			if machine.Usable || machine.Reason == "" || machine.Fix == nil || machine.Fix.Right != "docker.deploy" || machine.Fix.Command == "" {
				t.Errorf("%+v: want greyed, with a reason and the grant line for docker.deploy", machine)
			}
		}
	}
	if greyed != 1 {
		t.Errorf("machines %+v: m-lyon-2 is not listed", form.More.Machines)
	}
	// Refuser d'avance ne suffit pas : l'écriture le juge aussi (le serveur ne
	// fait pas confiance à un champ grisé).
	before := ts.directoryCounts(t)
	got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, installRequest{Model: "wordpress", MachineID: "66666666-2222-4333-8444-555555555555", Project: "acme"})
	if got.Code < 400 || got.Code >= 500 || ts.directoryCounts(t) != before {
		t.Fatalf("install on a machine without the right: %d %s, counts %+v -> %+v", got.Code, got.Body.String(), before, ts.directoryCounts(t))
	}
}

// R-D6-6 : une machine dont l'agent ne sait pas rendre le modèle
// (docker.deploy@2 non annoncé) est grisée avec « Mettre à jour l'agent » :
// le genre est lu des genres annoncés. Pont : l'annonce partielle.
func TestR_D6_6_AnAgentThatDoesNotAnnounceDeployTwoAsksForAnUpdate(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())
	t.Skip("PREP T08-04 : en attente du code (annonce partielle des genres : storetest.AnnounceKinds les annonce tous ; voir PREP-T08-04.md P9)")
}

// --- R-D6-14 : le premier compte n'est pas laissé au premier venu ---

// R-D6-14 (a) : l'application naît installée, avec un compte dont le mot de
// passe est un secret saisi, requis. Sans lui : refusé, rien d'écrit. Un nom
// que le modèle ne déclare pas : refusé.
func TestR_D6_14_ARequiredTypedSecretMissingRefusesTheInstall(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, vaultwardenModel())
	before := ts.directoryCounts(t)

	for label, secrets := range map[string]map[string]string{
		"none":          nil,
		"empty":         {"ADMIN_PASSWORD": ""},
		"blank":         {"ADMIN_PASSWORD": "   "},
		"only optional": {"SMTP_PASSWORD": "x"},
	} {
		got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, installRequest{Model: "vaultwarden", MachineID: remoteID, Secrets: secrets})
		if got.Code < 400 || got.Code >= 500 {
			t.Errorf("%s: %d %s, want a 4xx refusal", label, got.Code, got.Body.String())
		}
	}
	if after := ts.directoryCounts(t); after != before {
		t.Fatalf("counts %+v -> %+v", before, after)
	}
	ts.mustInstall(t, installRequest{Model: "vaultwarden", MachineID: remoteID, Secrets: map[string]string{"ADMIN_PASSWORD": "Un-mot-de-passe-long-9876"}})
}

// R-D6-14, R-SEC-2 : la valeur saisie n'est ni dans la réponse, ni dans le
// journal d'audit, ni dans les journaux du serveur, ni dans la base en clair.
// Elle attend le « Déployer » dans le navigateur (FIX-ARB204-SECRET) : elle
// part alors dans le secret scellé de l'ordre, jamais dans ses paramètres, et
// un déploiement sans elle est refusé.
func TestR_D6_14_ATypedSecretValueNeverLeavesTheInstall(t *testing.T) {
	ts := newTestServer(t)
	_, session := deploySetupSession(t, ts, "observe,docker.deploy,docker.update")
	ts.seedAssistantModel(t, vaultwardenModel())
	const secret = "Mot-de-passe-admin-4172-xyz"

	got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, installRequest{Model: "vaultwarden", MachineID: remoteID, Secrets: map[string]string{"ADMIN_PASSWORD": secret}})

	if got.Code != http.StatusCreated {
		t.Fatalf("install: %d %s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), secret) {
		t.Error("the reply carries the secret")
	}
	if dump := testkit.DumpDatabase(t, ts.state.Name()); strings.Contains(dump, secret) {
		t.Error("the database holds the secret in clear")
	}
	if strings.Contains(ts.logs.String(), secret) {
		t.Error("the server logs carry the secret")
	}
	for _, event := range ts.auditSince(t, 0) {
		encoded, _ := json.Marshal(event)
		if strings.Contains(string(encoded), secret) {
			t.Errorf("audit event %s carries the secret", event.Action)
		}
	}
	// Les noms, eux, sont dits : l'écran de fin sait quoi demander.
	if after := ts.assistantForm(t, "vaultwarden", url.Values{}); len(after.Secrets.Typed) == 0 {
		t.Error("the form no longer names the typed secrets")
	}

	var installed installedJSON
	decodeAPI(t, got, &installed)
	deploy := "/api/directory/services/" + installed.Service.ID + "/actions/deploy"
	drainOrders(session)
	without := callAPI(ts.Server, http.MethodPost, deploy, map[string]any{})
	if without.Code < 400 || without.Code >= 500 {
		t.Fatalf("deploy without the value: %d %s, want a 4xx refusal", without.Code, without.Body.String())
	}
	if orders := drainOrders(session); len(orders) != 0 {
		t.Fatalf("a refused deploy left %d order(s)", len(orders))
	}
	sent := callAPI(ts.Server, http.MethodPost, deploy, map[string]any{"variables": map[string]string{"ADMIN_PASSWORD": secret}})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	orders := drainOrders(session)
	if len(orders) != 1 {
		t.Fatalf("%d order(s) sent, want one", len(orders))
	}
	if strings.Contains(string(orders[0].Params), secret) {
		t.Error("the value is in the parameters of the order")
	}
	if !strings.Contains(string(orders[0].Secret), secret) {
		t.Errorf("the value is not in the secret of the order: %s", orders[0].Secret)
	}
	if strings.Contains(sent.Body.String(), secret) {
		t.Error("the deploy reply carries the secret")
	}
	if dump := testkit.DumpDatabase(t, ts.state.Name()); strings.Contains(dump, secret) {
		t.Error("the database holds the secret in clear after the deploy")
	}
	for _, event := range ts.auditSince(t, 0) {
		encoded, _ := json.Marshal(event)
		if strings.Contains(string(encoded), secret) {
			t.Errorf("audit event %s carries the secret after the deploy", event.Action)
		}
	}
}

// drainOrders rend les ordres signés envoyés à la machine, secret ouvert comme
// l'agent le lit.
func drainOrders(session *machine.Session) []agentwire.OrderBody {
	var orders []agentwire.OrderBody
	for len(session.Events()) > 0 {
		event := <-session.Events()
		signed, err := agentwire.DecodeSignedOrder(event.Data)
		if event.Name != agentwire.EventOrder || err != nil {
			continue
		}
		var body agentwire.OrderBody
		if json.Unmarshal(signed.Body, &body) == nil {
			opened, _ := storetest.OpenedOrder(body)
			orders = append(orders, opened)
		}
	}
	return orders
}

// R-D6-14 (b) : une application qui ne sait pas naître installée porte
// l'avertissement sur son service : l'écran de fin et la tuile le lisent de
// l'API (une règle, un côté), avec le lien, jusqu'à ce qu'une personne ferme
// la marque. Une application née installée n'en porte pas. Le geste qui ferme
// la marque n'est pas au ticket : P8.
func TestR_D6_14_AModelThatCannotBeBornInstalledMarksItsServiceWithTheWarning(t *testing.T) {
	ts := newAssistantBench(t)
	warns := wordpressModel()
	warns.Name, warns.FirstAccount = "matomo", "open"
	ts.seedAssistantModel(t, warns)
	ts.seedAssistantModel(t, nextcloudModel())

	marked := ts.mustInstall(t, installRequest{Model: "matomo", MachineID: remoteID, Project: "acme"})
	born := ts.mustInstall(t, installRequest{Model: "nextcloud", MachineID: remoteID, Project: "acme", Name: "files"})

	var firstAccount struct {
		Warning bool `json:"warning"`
		Closed  bool `json:"closed"`
	}
	raw, _ := json.Marshal(ts.serviceJSONOf(t, marked.Service.ID)["first_account"])
	if json.Unmarshal(raw, &firstAccount) != nil || !firstAccount.Warning || firstAccount.Closed {
		t.Errorf("first_account of the marked service %s: want an open warning", raw)
	}
	if mark := ts.serviceJSONOf(t, born.Service.ID)["first_account"]; mark != nil {
		t.Errorf("first_account of a service born installed %v: want none", mark)
	}
	// La tuile et l'écran de fin lisent la même marque dans la réponse de
	// l'installation.
	if !strings.Contains(callAPI(ts.Server, http.MethodGet, "/api/directory/services/"+marked.Service.ID, nil).Body.String(), "first_account") {
		t.Error("the service JSON does not carry the mark")
	}
}

// ARB-111/112 : catalog.install part des mêmes lignes que la grille, import
// écarté mis de côté (importSetAside). Un nom dont seules des versions
// importées écartées existent ne se construit pas (le masque exige une ligne
// officielle du même nom) : le cas qui reste est l'import wordpress@5 posé
// avant l'officiel wordpress@2. Personne et jeton installent l'officiel ;
// l'empreinte de l'import, même vue ailleurs, est refusée.
func TestR_D6_4_CatalogInstallNeverTakesAnImportSetAside(t *testing.T) {
	ts := newAssistantBench(t)
	imported := wordpressModel()
	imported.Version, imported.Source = 5, "import"
	imported.Fragment = strings.Replace(imported.Fragment, "6.7.1", "6.8.0", 1)
	imported = ts.seedAssistantModel(t, imported)
	official := ts.seedAssistantModel(t, wordpressModel())
	requireFromOfficial := func(label, serviceID string) {
		t.Helper()
		model := ts.declaredService(t, serviceID).Model
		if model.Name != "wordpress" || model.Version != official.Version || model.Digest != official.Digest {
			t.Errorf("%s: installed from %+v, want wordpress@%d %s (the official, never the import set aside)",
				label, model, official.Version, official.Digest)
		}
	}

	installed := ts.mustInstall(t, installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme"})
	requireFromOfficial("by a person", installed.Service.ID)

	before := ts.directoryCounts(t)
	got := callAPI(ts.Server, http.MethodPost, assistantInstallPath,
		installRequest{Model: "wordpress", ModelDigest: imported.Digest, MachineID: remoteID, Project: "acme", Name: "wordpress-import"})
	if got.Code != http.StatusConflict || errorCode(t, got) != "catalog.model_changed" {
		t.Errorf("the digest of the import set aside: %d %s, want 409 catalog.model_changed", got.Code, got.Body.String())
	}
	if after := ts.directoryCounts(t); after != before {
		t.Errorf("counts %+v -> %+v: a refusal writes nothing", before, after)
	}

	bearer, _ := ts.issueWriteToken(t, "agent", catalogInstallVerb)
	asked := callBearerBody(ts.Server, http.MethodPost, assistantInstallPath, bearer,
		installRequest{Model: "wordpress", MachineID: remoteID, Project: "acme", Name: "wordpress-token"}.body(t))
	reply := requireRequestOf(t, "install by token", asked, catalogInstallVerb)
	if confirmed := ts.confirmRequest(reply.RequestID); confirmed.Code != http.StatusOK && confirmed.Code != http.StatusCreated {
		t.Fatalf("confirm: %d %s", confirmed.Code, confirmed.Body.String())
	}
	services, err := ts.reader.ListDeclaredServices(context.Background(), directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	byToken := ""
	for _, service := range services {
		if service.Name == "wordpress-token" {
			byToken = service.ID
		}
	}
	if byToken == "" {
		t.Fatal("the confirmed request declared no wordpress-token")
	}
	requireFromOfficial("by a token", byToken)
}

// R-D6-6, E08-01 : un modèle dont l'env cite ${address} le dit à l'assistant,
// pour que l'écran prévienne avant « Installer » qu'il ne se déploie pas sans
// adresse. L'adresse proposée vient du domaine de base ; un modèle qui ne la
// cite pas ne la déclare jamais requise.
func TestR_D6_6_TheFormSaysWhenTheModelCitesTheAddressAndThereIsNone(t *testing.T) {
	citing := assistantModel{
		Name: "citing", Version: 1, Title: "Citing", Category: "security", Nature: "application",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/vaultwarden/server, version: "1.32.7", digest: "sha256:` + hex64("e") + `", expose: ["80"], env: { DOMAIN: "https://${address}" } }
`,
	}
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, citing)
	ts.seedAssistantModel(t, wordpressModel())

	withoutDomain := ts.assistantForm(t, "citing", url.Values{"machine": {remoteID}})
	if !withoutDomain.Address.Required || withoutDomain.Address.Value != "" {
		t.Errorf("address %+v: the model cites it and the machine proposes none", withoutDomain.Address)
	}
	if plain := ts.assistantForm(t, "wordpress", url.Values{"machine": {remoteID}}); plain.Address.Required {
		t.Errorf("address %+v: wordpress cites no address", plain.Address)
	}

	ts.setBaseDomain(t, remoteID, "example.org")
	withDomain := ts.assistantForm(t, "citing", url.Values{"machine": {remoteID}})
	if !withDomain.Address.Required || withDomain.Address.Value == "" {
		t.Errorf("address %+v: with a base domain the address is proposed", withDomain.Address)
	}
}
