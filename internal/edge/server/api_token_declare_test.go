package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// declareBench est l'annuaire d'un agent IA : « blog » rangé dans
// blog/production, un SSO rangé dans le même environnement, et le proxy dans
// « socle ». Le jeton porte service.declare, sans limite de portée.
type declareBench struct {
	*testServer
	bearer      string
	blog        string
	sso         string
	proxy       string
	proxyAside  string
	blogEnv     string
	socleEnv    string
	blogDeclare directory.ServiceDefinition
}

func newDeclareBench(t *testing.T) *declareBench {
	t.Helper()
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	ctx := context.Background()
	environmentOf := func(name string) string {
		project, err := server.directory.CreateProject(ctx, directory.ProjectDefinition{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return project.Environments[0].ID
	}
	bench := &declareBench{testServer: server, blogEnv: environmentOf("blog"), socleEnv: environmentOf(directory.BaseProjectName)}
	declare := func(definition directory.ServiceDefinition) string {
		created, err := server.directory.CreateService(ctx, definition)
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	bench.blog = declare(directory.ServiceDefinition{
		MachineID: remoteID, Name: "blog", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "blog",
		EnvironmentID: bench.blogEnv,
		Units:         []directory.UnitDefinition{{Name: "app", Image: "ghost", Version: "5.80", Ports: []string{"2368"}, DataMounts: []directory.DataMount{{Name: "data", Path: "/var/lib/ghost"}}}},
	})
	bench.sso = declare(directory.ServiceDefinition{
		MachineID: remoteID, Name: "auth", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "auth",
		EnvironmentID: bench.blogEnv, Provides: []directory.Capability{directory.CapabilitySSO},
		Units: []directory.UnitDefinition{{Name: "authelia", Image: "authelia/authelia", Version: "4.38"}},
	})
	bench.proxy = declare(directory.ServiceDefinition{
		MachineID: remoteID, Name: "caddy", Nature: directory.NatureApplication, Origin: directory.OriginCompose, ComposeProject: "caddy",
		EnvironmentID: bench.socleEnv,
		Units:         []directory.UnitDefinition{{Name: "caddy", Image: "caddy", Version: "2.8"}},
	})
	bench.proxyAside = declare(directory.ServiceDefinition{
		MachineID: remoteID, Name: "relay", Nature: directory.NatureInfra, Origin: directory.OriginCompose, ComposeProject: "relay",
		EnvironmentID: bench.blogEnv, Provides: []directory.Capability{directory.CapabilityProxy},
		Units: []directory.UnitDefinition{{Name: "relay", Image: "caddy", Version: "2.7"}},
	})
	bench.bearer, _ = server.issueWriteToken(t, "agent", verb.DeclareService)
	bench.blogDeclare = bench.declaration(t, bench.blog)
	return bench
}

// declaration rend la déclaration d'un service telle qu'en base.
func (b *declareBench) declaration(t *testing.T, id string) directory.ServiceDefinition {
	t.Helper()
	found, err := b.reader.GetDeclaredService(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return found.Definition()
}

// bodyOf écrit une déclaration comme le formulaire, et le client d'un jeton,
// l'envoient.
func bodyOf(t *testing.T, definition directory.ServiceDefinition) string {
	t.Helper()
	body, err := json.Marshal(declaredServiceRequestOf(definition))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func (b *declareBench) update(bearer, id, body string) *httptest.ResponseRecorder {
	return callBearerBody(b.Server, http.MethodPut, "/api/directory/services/"+id, bearer, body)
}

func (b *declareBench) create(bearer, body string) *httptest.ResponseRecorder {
	return callBearerBody(b.Server, http.MethodPost, "/api/directory/services", bearer, body)
}

func (b *declareBench) serviceCount(t *testing.T) int {
	t.Helper()
	found, err := b.reader.ListDeclaredServices(context.Background(), directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

// requireRequest vérifie la réponse d'un verbe passé en demande : 202, le
// verbe et l'identifiant de la demande.
func requireRequest(t *testing.T, label string, got *httptest.ResponseRecorder) verbRequestReplyJSON {
	t.Helper()
	if got.Code != http.StatusAccepted {
		t.Fatalf("%s: %d %s, want 202", label, got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != verb.DeclareService || reply.RequestID == "" || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
	return reply
}

func requireProtected(t *testing.T, label string, got *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenProtected {
		t.Errorf("%s: %d %s, want 403 %s", label, got.Code, got.Body.String(), codeAPITokenProtected)
	}
}

// redefinitions sont les déclarations de blog qu'un jeton ne fait pas sans
// confirmation : chacune change ce que le service exécute.
func (b *declareBench) redefinitions() map[string]directory.ServiceDefinition {
	edits := map[string]func(*directory.ServiceDefinition){
		"another repository": func(d *directory.ServiceDefinition) { d.Units[0].Image, d.Units[0].Version = "ghcr.io/x/debug", "1" },
		"another registry":   func(d *directory.ServiceDefinition) { d.Units[0].Image = "ghcr.io/library/ghost" },
		"an added unit": func(d *directory.ServiceDefinition) {
			d.Units = append(d.Units, directory.UnitDefinition{Name: "db", Image: "postgres", Version: "16"})
		},
		"a data path": func(d *directory.ServiceDefinition) {
			d.Units[0].DataMounts = []directory.DataMount{{Name: "data", Path: "/" + "etc"}}
		},
		"a port":       func(d *directory.ServiceDefinition) { d.Units[0].Ports = []string{"2368", "22"} },
		"the title":    func(d *directory.ServiceDefinition) { d.Title = "Blog" },
		"another host": func(d *directory.ServiceDefinition) { d.ComposeProject = "other" },
	}
	redefined := map[string]directory.ServiceDefinition{}
	for label, edit := range edits {
		definition := b.blogDeclare
		definition.Units = slices.Clone(definition.Units)
		edit(&definition)
		redefined[label] = definition
	}
	return redefined
}

// R-A4-13 (W-H1) : par jeton, une création, une image d'un autre dépôt, une
// unité ajoutée, ou tout ce qui change ce que le service exécute, reçoit 202
// et l'identifiant d'une demande : l'annuaire est inchangé. Le même jeton qui
// ne change que la version d'une image déjà déclarée agit, 200. Confirmée, la
// demande s'écrit, et l'audit nomme les champs changés.
func TestR_A4_13_ARepositoryChangeOrANewUnitByTokenBecomesARequest(t *testing.T) {
	b := newDeclareBench(t)
	count := b.serviceCount(t)

	created := b.blogDeclare
	created.Name, created.ComposeProject, created.Units = "notes", "notes", []directory.UnitDefinition{{Name: "app", Image: "ghost", Version: "5.80"}}
	requireRequest(t, "creation", b.create(b.bearer, bodyOf(t, created)))
	if b.serviceCount(t) != count {
		t.Fatal("a creation by token wrote the directory")
	}

	var imageRequest string
	for label, definition := range b.redefinitions() {
		reply := requireRequest(t, label, b.update(b.bearer, b.blog, bodyOf(t, definition)))
		if label == "another repository" {
			imageRequest = reply.RequestID
		}
		if now := b.declaration(t, b.blog); bodyOf(t, now) != bodyOf(t, b.blogDeclare) {
			t.Fatalf("%s: the directory changed: %+v", label, now)
		}
	}

	pending := b.pendingRequests(t)
	index := slices.IndexFunc(pending, func(request verbRequestJSON) bool { return request.ID == imageRequest })
	if index < 0 || pending[index].Declaration == nil {
		t.Fatalf("the request of the image carries no diff: %+v", pending)
	}
	redefines := pending[index].Declaration.Redefines
	if len(redefines) != 2 || redefines[0] != (declarationFieldJSON{Field: "units[app].image", Before: "ghost", After: "ghcr.io/x/debug"}) {
		t.Fatalf("diff %+v", pending[index].Declaration)
	}

	versionOnly := b.blogDeclare
	versionOnly.Units = slices.Clone(versionOnly.Units)
	versionOnly.Units[0].Version = "5.81"
	acted := b.update(b.bearer, b.blog, bodyOf(t, versionOnly))
	if acted.Code != http.StatusOK {
		t.Fatalf("version only: %d %s, want 200", acted.Code, acted.Body.String())
	}
	if reply := replyOf(t, acted); reply.Verb != verb.DeclareService || reply.ReverseWith != verb.DeclareService || reply.State != "done" {
		t.Fatalf("reply %+v", reply)
	}
	if now := b.declaration(t, b.blog); now.Units[0].Version != "5.81" {
		t.Fatalf("the version did not change: %+v", now.Units[0])
	}

	before := b.latestAuditID(t)
	if got := b.confirmRequest(imageRequest); got.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	if now := b.declaration(t, b.blog); now.Units[0].Image != "ghcr.io/x/debug" {
		t.Fatalf("the confirmed declaration was not written: %+v", now.Units[0])
	}
	written := false
	for _, event := range b.auditSince(t, before) {
		if event.Action == audit.ServiceUpdate && event.ObjectID == b.blog {
			written = true
			if event.Details["fields"] != "units[app].image,units[app].version" || event.Actor.Kind != audit.ActorOperator {
				t.Fatalf("event %+v", event)
			}
		}
	}
	if !written {
		t.Fatal("the confirmation wrote no service.update")
	}
}

// R-D3-11 (Lucas 6 déc., ARB-82) : par jeton, un alias ajouté fait écrire la
// valeur sous un autre nom : 202 et une demande qui nomme le champ, l'annuaire
// inchangé. La même déclaration qui n'ajoute que le nom agit, 200.
func TestR_D3_11_AnAliasByTokenBecomesARequest(t *testing.T) {
	b := newDeclareBench(t)
	password := directory.Variable{Name: "DB_PASSWORD", Required: true, Birth: directory.BirthTyped}

	aliased := b.blogDeclare
	aliasedPassword := password
	aliasedPassword.Aliases = []string{"POSTGRES_PASSWORD"}
	aliased.Variables = []directory.Variable{aliasedPassword}
	reply := requireRequest(t, "alias", b.update(b.bearer, b.blog, bodyOf(t, aliased)))
	if now := b.declaration(t, b.blog); len(now.Variables) != 0 {
		t.Fatalf("the directory changed: %+v", now.Variables)
	}
	pending := b.pendingRequests(t)
	index := slices.IndexFunc(pending, func(request verbRequestJSON) bool { return request.ID == reply.RequestID })
	if index < 0 || pending[index].Declaration == nil {
		t.Fatalf("the request carries no diff: %+v", pending)
	}
	redefines := pending[index].Declaration.Redefines
	if len(redefines) != 1 || redefines[0] != (declarationFieldJSON{Field: "variables[DB_PASSWORD].aliases", Before: "", After: "POSTGRES_PASSWORD"}) {
		t.Fatalf("redefines %+v", redefines)
	}

	named := b.blogDeclare
	named.Variables = []directory.Variable{password}
	if acted := b.update(b.bearer, b.blog, bodyOf(t, named)); acted.Code != http.StatusOK {
		t.Fatalf("name only: %d %s, want 200", acted.Code, acted.Body.String())
	}
	if now := b.declaration(t, b.blog); len(now.Variables) != 1 || now.Variables[0].Name != "DB_PASSWORD" {
		t.Fatalf("the name was not declared: %+v", now.Variables)
	}
}

// R-C1-12 : seule une version (et l'empreinte) d'une image du même dépôt agit
// au niveau 1 ; le dépôt se juge par registry.Parse, une autre écriture du
// même dépôt reste le même. L'opérateur, lui, déclare sans demande.
func TestR_C1_12_OnlyAVersionOfTheSameRepositoryActsAtLevelOne(t *testing.T) {
	b := newDeclareBench(t)
	same := b.blogDeclare
	same.Units = slices.Clone(same.Units)
	same.Units[0].Image = "docker.io/library/ghost"
	same.Units[0].Version = "5.82"
	same.Units[0].Digest = "sha256:" + strings.Repeat("ab", 32)
	if got := b.update(b.bearer, b.blog, bodyOf(t, same)); got.Code != http.StatusOK {
		t.Fatalf("same repository: %d %s, want 200", got.Code, got.Body.String())
	}
	other := same
	other.Units = slices.Clone(same.Units)
	other.Units[0].Image = "ghcr.io/library/ghost"
	requireRequest(t, "another registry", b.update(b.bearer, b.blog, bodyOf(t, other)))

	operator := callAPI(b.Server, http.MethodPut, "/api/directory/services/"+b.blog, declaredServiceRequestOf(other))
	if operator.Code != http.StatusOK {
		t.Fatalf("operator: %d %s", operator.Code, operator.Body.String())
	}
	if now := b.declaration(t, b.blog); now.Units[0].Image != "ghcr.io/library/ghost" {
		t.Fatalf("the operator's declaration was not written: %+v", now.Units[0])
	}
}

// R-GESTE-5 : aucun réglage de jeton ne lève la borne. Tous les verbes, sans
// échéance, une portée limitée à la machine du service ou à des invités : la
// même redéfinition est toujours une demande.
func TestR_GESTE_5_NoTokenSettingLiftsTheBound(t *testing.T) {
	b := newDeclareBench(t)
	weekLived := 7
	requests := map[string]apitoken.Request{
		"every verb":       {Verbs: allVerbIDs()},
		"one week":         {Verbs: []string{verb.DeclareService}, Days: &weekLived},
		"reach of machine": {Verbs: []string{verb.DeclareService}, Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}}},
		"reach of guests":  {Verbs: []string{verb.DeclareService}, Reach: apitoken.Reach{OnlyGuests: true, Guests: []int{200}}},
	}
	redefinition := b.redefinitions()["another repository"]
	for label, request := range requests {
		request.Name, request.Client, request.Scope = label, "test", apitoken.ScopeWrite
		bearer, _, err := b.apiTokens.Create(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		requireRequest(t, label, b.update(bearer, b.blog, bodyOf(t, redefinition)))
	}
	if now := b.declaration(t, b.blog); now.Units[0].Image != "ghost" {
		t.Fatalf("a token setting lifted the bound: %+v", now.Units[0])
	}
}

// R-A4-14 (W-H3) : un jeton qui vise le proxy du socle, ou un service qui
// fournit le SSO rangé ailleurs, reçoit 403 protected_service, même pour une
// simple version et même quand sa portée couvre la machine. Faire entrer un
// service dans le socle, ou lui faire fournir le proxy ou le SSO, l'est
// aussi, par création comme par modification ; en sortir le proxy aussi : le
// service se juge tel qu'en base, pas seulement tel que le corps le déclare.
// Rien ne s'écrit, et le refus est journalisé.
func TestR_A4_14_NoTokenVerbReachesAServiceOfSocleOrThatProvidesProxyOrSSO(t *testing.T) {
	b := newDeclareBench(t)
	limited, _, err := b.apiTokens.Create(context.Background(), apitoken.Request{
		Client: "test", Name: "limité", Scope: apitoken.ScopeWrite, Verbs: []string{verb.DeclareService},
		Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	versionOf := func(id string) string {
		definition := b.declaration(t, id)
		definition.Units[0].Version += "1"
		return bodyOf(t, definition)
	}
	before := b.latestAuditID(t)
	for _, bearer := range []string{b.bearer, limited} {
		requireProtected(t, "the proxy of socle", b.update(bearer, b.proxy, versionOf(b.proxy)))
		requireProtected(t, "a service that provides sso", b.update(bearer, b.sso, versionOf(b.sso)))
		requireProtected(t, "a proxy outside the base", b.update(bearer, b.proxyAside, versionOf(b.proxyAside)))
	}
	// Seul le service en base tient ici la porte : le corps l'en sortirait.
	outOfSocle := b.declaration(t, b.proxy)
	outOfSocle.EnvironmentID = b.blogEnv
	requireProtected(t, "the proxy moved out of socle", b.update(b.bearer, b.proxy, bodyOf(t, outOfSocle)))
	intoSocle := b.blogDeclare
	intoSocle.EnvironmentID = b.socleEnv
	requireProtected(t, "moved into socle", b.update(b.bearer, b.blog, bodyOf(t, intoSocle)))
	providing := b.blogDeclare
	providing.Nature, providing.Provides = directory.NatureInfra, []directory.Capability{" proxy "}
	requireProtected(t, "made a proxy", b.update(b.bearer, b.blog, bodyOf(t, providing)))
	created := intoSocle
	created.Name, created.ComposeProject, created.Units = "relay", "relay", []directory.UnitDefinition{{Name: "app", Image: "caddy"}}
	requireProtected(t, "created in socle", b.create(b.bearer, bodyOf(t, created)))
	created.EnvironmentID, created.Nature, created.Provides = b.blogEnv, directory.NatureInfra, []directory.Capability{directory.CapabilitySSO}
	requireProtected(t, "created as sso", b.create(b.bearer, bodyOf(t, created)))

	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("a protected service filed a request: %+v", pending)
	}
	if now := b.declaration(t, b.proxy); now.Units[0].Version != "2.8" {
		t.Fatalf("the proxy changed: %+v", now.Units[0])
	}
	refused := 0
	for _, event := range b.auditSince(t, before) {
		switch event.Action {
		case audit.ServiceUpdate, audit.ServiceCreate:
			t.Fatalf("a refused declaration was written: %+v", event)
		case audit.APITokenDeny:
			if event.Details["reason"] == "protected_service" && event.Details["verb"] == verb.DeclareService {
				refused++
			}
		}
	}
	if refused == 0 {
		t.Fatal("no refusal was audited")
	}
}

// R-GESTE-6 : le socle se juge sur le service visé, à chaque requête, et pour
// tout verbe de service. Une demande déposée sur un service ordinaire, que
// l'opérateur range ensuite dans le socle, devient caduque à la confirmation ;
// un autre verbe de service (link.declare) est refusé aussi.
func TestR_GESTE_6_SocleIsOutOfEveryToken(t *testing.T) {
	b := newDeclareBench(t)
	reply := requireRequest(t, "image", b.update(b.bearer, b.blog, bodyOf(t, b.redefinitions()["another repository"])))

	moved := b.blogDeclare
	moved.EnvironmentID = b.socleEnv
	if _, err := b.directory.UpdateService(context.Background(), b.blog, moved); err != nil {
		t.Fatal(err)
	}
	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusConflict || errorCode(t, got) != "verb_request.lapsed" {
		t.Fatalf("confirm after the move: %d %s", got.Code, got.Body.String())
	}
	if now := b.declaration(t, b.blog); now.Units[0].Image != "ghost" {
		t.Fatalf("a lapsed request replayed: %+v", now.Units[0])
	}

	linker, _ := b.issueWriteToken(t, "liens", "link.declare")
	body := `{"from_service_id":"` + b.proxy + `","to_service_id":"` + b.sso + `","port":443}`
	requireProtected(t, "link from the proxy", callBearerBody(b.Server, http.MethodPost, "/api/directory/links", linker, body))
}

// Un corps qu'aucune route ne lirait est refusé tout de suite, un service
// inconnu est 404, et une déclaration que l'écriture refuserait ne dépose
// aucune demande : l'écran de l'opérateur ne s'encombre pas.
func TestDeclare_AnUnreadableOrInvalidDeclarationFilesNothing(t *testing.T) {
	b := newDeclareBench(t)
	if got := b.update(b.bearer, b.blog, `{"name":"blog","units":[],"unknown":1}`); got.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d %s", got.Code, got.Body.String())
	}
	if got := b.update(b.bearer, "svc_inconnu", bodyOf(t, b.blogDeclare)); got.Code != http.StatusNotFound {
		t.Errorf("unknown service: %d %s", got.Code, got.Body.String())
	}
	invalid := b.blogDeclare
	invalid.Name = "Blog Invalide"
	if got := b.create(b.bearer, bodyOf(t, invalid)); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("invalid name: %d %s", got.Code, got.Body.String())
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("requests filed: %+v", pending)
	}
}

// Le client d'un jeton lit les deux routes du verbe, et qu'il est borné.
func TestDeclare_TheTokenReadsBothRoutesAndTheBound(t *testing.T) {
	b := newDeclareBench(t)
	var response tokenVerbsResponse
	decodeAPI(t, callBearerWith(b.Server, http.MethodGet, "/api/token/verbs", b.bearer, ""), &response)
	if len(response.Verbs) != 1 {
		t.Fatalf("verbs %+v", response.Verbs)
	}
	declared := response.Verbs[0]
	if declared.Method != http.MethodPost || declared.Path != "/api/directory/services" || !declared.Bounded || declared.Confirm || declared.Level != 1 {
		t.Fatalf("verb %+v", declared)
	}
	if len(declared.Also) != 1 || declared.Also[0].Method != http.MethodPut || declared.Also[0].Path != "/api/directory/services/{id}" || !slices.Equal(declared.Also[0].Params, []string{"id"}) {
		t.Fatalf("also %+v", declared.Also)
	}
}

// R-A4-14, R-GESTE-6 : un lien se juge à la porte sur le service qui dépend,
// le même que la portée : celui de from_service_id pour la déclaration, celui
// de l'extrémité from du lien pour le retrait, jamais l'identifiant du lien.
// Un jeton ne retire ni ne déclare un lien depuis le proxy du socle ou un
// service qui fournit le SSO ; il déclare un lien vers eux. Le jeton est sans
// limite : la porte ferme seule sur le doute (S-9) — une clé d'une autre
// casse n'est pas une clé du verbe (400), une clé répétée vaut sa dernière
// valeur pour la porte comme pour le handler, un champ absent ou un lien
// qu'aucun service déclaré ne porte ferment la porte.
func TestR_A4_14_ALinkIsJudgedAtTheDoorOnTheServiceThatDepends(t *testing.T) {
	b := newDeclareBench(t)
	ctx := context.Background()
	written := map[string]string{}
	for label, from := range map[string]string{"the proxy of socle": b.proxy, "a service that provides sso": b.sso} {
		created, err := b.directory.DeclareLink(ctx, directory.LinkDefinition{FromServiceID: from, ToServiceID: b.blog, Port: 2368})
		if err != nil {
			t.Fatal(err)
		}
		written[label] = created.ID
	}
	// Un lien écrit depuis une instance qu'aucun service déclaré ne porte.
	unattached, err := link.New(b.db, slog.New(slog.DiscardHandler)).Declare(ctx, link.Definition{
		From: link.Endpoint{MachineID: remoteID, Key: "compose:inconnu/app"},
		To:   link.Endpoint{MachineID: remoteID, Key: "compose:blog/app"}, Port: 2368,
	})
	if err != nil {
		t.Fatal(err)
	}
	linker, _ := b.issueWriteToken(t, "liens", "link.declare", "link.remove")
	post := func(body string) *httptest.ResponseRecorder {
		return callBearerBody(b.Server, http.MethodPost, "/api/directory/links", linker, body)
	}
	declare := func(from, to string) *httptest.ResponseRecorder {
		return post(`{"from_service_id":"` + from + `","to_service_id":"` + to + `","port":443}`)
	}

	before := b.latestAuditID(t)
	for label, linkID := range written {
		requireProtected(t, "remove a link from "+label, callBearerBody(b.Server, http.MethodDelete, "/api/directory/links/"+linkID, linker, ""))
	}
	requireProtected(t, "remove a link that no service carries", callBearerBody(b.Server, http.MethodDelete, "/api/directory/links/"+unattached.ID, linker, ""))
	requireProtected(t, "declare a link from the sso", declare(b.sso, b.blog))
	requireProtected(t, "no service", post(`{"to_service_id":"`+b.blog+`","port":443}`))
	requireProtected(t, "repeated key", post(`{"from_service_id":"`+b.blog+`","from_service_id":"`+b.proxy+`","to_service_id":"`+b.blog+`","port":443}`))
	anotherCase := post(`{"from_service_id":"` + b.blog + `","From_Service_ID":"` + b.proxy + `","to_service_id":"` + b.blog + `","port":443}`)
	if anotherCase.Code != http.StatusBadRequest || errorCode(t, anotherCase) != codeBadJSON {
		t.Errorf("another case: %d %s, want 400 %s", anotherCase.Code, anotherCase.Body.String(), codeBadJSON)
	}
	if unknown := declare("inconnu", b.blog); unknown.Code < 400 {
		t.Errorf("unknown service: %d %s, want a refusal", unknown.Code, unknown.Body.String())
	}
	if links := serviceLinksOf(t, b.testServer, b.blog).Links; len(links) != len(written)+1 {
		t.Fatalf("a refused verb changed the links: %+v", links)
	}
	for _, from := range []string{b.proxy, b.sso} {
		if links := serviceLinksOf(t, b.testServer, from).Links; len(links) != 1 {
			t.Fatalf("a refused verb changed the links of %s: %+v", from, links)
		}
	}
	protectedUnattached := false
	for _, event := range b.auditSince(t, before) {
		if event.Action == audit.LinkDelete || event.Action == audit.LinkCreate {
			t.Errorf("a refused verb was written: %+v", event)
		}
		protectedUnattached = protectedUnattached || (event.Action == audit.APITokenDeny &&
			event.Details["reason"] == "protected_service" && event.Details["object"] == unattached.ID)
	}
	if !protectedUnattached {
		t.Error("the link that no service carries was not refused at the audit")
	}

	if got := declare(b.blog, b.proxy); got.Code != http.StatusOK {
		t.Errorf("a link to the proxy: %d %s, want 200", got.Code, got.Body.String())
	}
}

// R-GESTE-6 (W-H3) : le projet « socle » lui-même est hors de tout jeton,
// même sans limite. Aucun jeton ne le renomme, ne le retire (aucune demande),
// ne le crée — qu'il existe ou que l'opérateur l'ait renommé — ni n'y range
// un service, par son environnement ou par son nom : 403 protected_service,
// rien d'écrit, refus à l'audit. Le proxy reste hors de portée ; l'opérateur,
// lui, renomme et range.
func TestR_GESTE_6_TheBaseProjectItselfIsOutOfEveryToken(t *testing.T) {
	b := newDeclareBench(t)
	ctx := context.Background()
	socle := b.projectOf(t, b.socleEnv)
	agent, _ := b.issueWriteToken(t, "rangement", verb.UpdateProject, verb.DeleteProject, verb.CreateProject, verb.MoveService)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		return callBearerBody(b.Server, method, path, agent, body)
	}
	move := func(body string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/api/directory/services/"+b.blog+"/actions/move", body)
	}

	before := b.latestAuditID(t)
	requireProtected(t, "rename socle", call(http.MethodPut, "/api/directory/projects/"+socle.ID, `{"name":"ancien"}`))
	requireProtected(t, "delete socle", call(http.MethodDelete, "/api/directory/projects/"+socle.ID, ""))
	requireProtected(t, "create socle while it exists", call(http.MethodPost, "/api/directory/projects", `{"name":"socle"}`))
	requireProtected(t, "rename blog socle", call(http.MethodPut, "/api/directory/projects/"+b.projectOf(t, b.blogEnv).ID, `{"name":" socle "}`))
	requireProtected(t, "move into an environment of socle", move(`{"environment_id":"`+b.socleEnv+`"}`))
	requireProtected(t, "move into a project named socle", move(`{"project_name":"socle"}`))
	proxy := b.declaration(t, b.proxy)
	proxy.Units[0].Version = "2.9"
	requireProtected(t, "declare the proxy", b.update(b.bearer, b.proxy, bodyOf(t, proxy)))

	renamed := callAPI(b.Server, http.MethodPut, "/api/directory/projects/"+socle.ID, map[string]string{"name": "ancien"})
	if renamed.Code != http.StatusOK {
		t.Fatalf("the operator renames socle: %d %s", renamed.Code, renamed.Body.String())
	}
	requireProtected(t, "create socle after the operator renamed it", call(http.MethodPost, "/api/directory/projects", `{"name":"socle"}`))
	requireProtected(t, "move into a new project named socle", move(`{"project_name":"socle"}`))

	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("a request was filed: %+v", pending)
	}
	projects, err := b.reader.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 || slices.ContainsFunc(projects, func(project directory.Project) bool { return project.IsTheBase() }) {
		t.Fatalf("a refused verb changed the projects: %+v", projects)
	}
	if now := b.declaration(t, b.blog); now.EnvironmentID != b.blogEnv {
		t.Fatalf("blog was moved: %+v", now)
	}
	if now := b.declaration(t, b.proxy); now.Units[0].Version != "2.8" {
		t.Fatalf("the proxy changed: %+v", now.Units[0])
	}
	// Les refus sont tracés sous la limite d'un jeton (apiVerbDenyBurst) :
	// chaque verbe l'est au moins une fois.
	refused := map[string]bool{}
	for _, event := range b.auditSince(t, before) {
		switch {
		case event.Action == audit.APITokenDeny && event.Details["reason"] == "protected_service":
			refused[event.Details["verb"]] = true
		case event.Actor.Kind == audit.ActorAPI:
			t.Errorf("a refused verb was written: %+v", event)
		}
	}
	for _, id := range []string{verb.UpdateProject, verb.DeleteProject, verb.CreateProject, verb.MoveService, verb.DeclareService} {
		if !refused[id] {
			t.Errorf("%s: no refusal audited (%v)", id, refused)
		}
	}

	// L'opérateur, lui, range où il veut.
	if moved := callAPI(b.Server, http.MethodPost, "/api/directory/services/"+b.blog+"/actions/move", map[string]string{"environment_id": b.socleEnv}); moved.Code != http.StatusOK {
		t.Fatalf("the operator files blog with the former socle: %d %s", moved.Code, moved.Body.String())
	}
}

// projectOf rend le projet d'un environnement.
func (b *declareBench) projectOf(t *testing.T, environmentID string) directory.Project {
	t.Helper()
	projects, err := b.reader.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	project, _, err := directory.EnvironmentOf(projects, environmentID)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

// La porte lit l'arrivée d'un verbe qui range (Into) comme service.move la
// lit (moveRequest, entersTheBase) : un verbe qui rangerait par d'autres
// champs passerait la porte sans qu'elle voie où.
func TestDoor_AVerbThatFilesIsReadAsAMove(t *testing.T) {
	for _, offered := range verb.Default.All() {
		if offered.Into != "" && !slices.Equal(offered.Body, []string{"environment_id", "project_name"}) {
			t.Errorf("%s files into %s by %v: the door reads environment_id and project_name only", offered.ID, offered.Into, offered.Body)
		}
	}
}

// new_environment et new_project créent un projet ou un environnement : ce
// sont des champs de l'écran, hors du corps de service.declare. Un jeton qui
// les envoie reçoit 400 (readVerbBody) et rien n'est créé.
func TestTokenDeclareRefusesTheScreenPlacementFields(t *testing.T) {
	bench := newDeclareBench(t)
	for _, field := range []string{
		`"new_environment":{"project_id":"` + "prj_x" + `","name":"staging"}`,
		`"new_project":{"name":"neuf","environment":"production"}`,
	} {
		body := bodyOf(t, bench.blogDeclare)
		body = body[:len(body)-1] + "," + field + "}"
		before := bench.serviceCount(t)
		if got := bench.create(bench.bearer, body); got.Code != http.StatusBadRequest {
			t.Fatalf("%s : %d %s", field, got.Code, got.Body.String())
		}
		if bench.serviceCount(t) != before {
			t.Fatalf("%s : un service a été créé", field)
		}
		projects, err := bench.reader.ListProjects(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(projects) != 2 {
			t.Fatalf("%s : projets %d, want 2 (blog et socle)", field, len(projects))
		}
		for _, project := range projects {
			if len(project.Environments) != 1 {
				t.Fatalf("%s : un environnement a été créé dans %s", field, project.Name)
			}
		}
	}
}

// R-GESTE-5 (ARB-ETAPE-T06 (a)) : un jeton qui ajoute une variable tirée
// dépose une demande et rien ne s'applique ; un nom à saisir reste de niveau 1.
func TestR_GESTE_5_AGeneratedVariableFromATokenIsARequest(t *testing.T) {
	b := newDeclareBench(t)
	withVariable := func(variable directory.Variable) string {
		definition := b.blogDeclare
		definition.Variables = []directory.Variable{variable}
		return bodyOf(t, definition)
	}
	generated := directory.Variable{Name: "DB_PASSWORD", Birth: directory.BirthGenerated, Generator: directory.GeneratorPassword, Length: 32}
	requireRequest(t, "generated variable", b.update(b.bearer, b.blog, withVariable(generated)))
	if now := b.declaration(t, b.blog); len(now.Variables) != 0 {
		t.Fatalf("a generated variable was applied: %+v", now.Variables)
	}

	typed := directory.Variable{Name: "API_KEY", Birth: directory.BirthTyped}
	if got := b.update(b.bearer, b.blog, withVariable(typed)); got.Code != http.StatusOK {
		t.Fatalf("typed variable: %d %s, want 200", got.Code, got.Body.String())
	}
	if now := b.declaration(t, b.blog); len(now.Variables) != 1 || now.Variables[0].Name != "API_KEY" {
		t.Fatalf("a typed variable was not applied: %+v", now.Variables)
	}
}

// S-6 : soixante-quatre variables de 256 octets s'affichent une à une, sans
// qu'aucune ne soit coupée.
func TestS_6_ACutValueSaysItIsCut(t *testing.T) {
	env := map[string]string{}
	for index := range 64 {
		env[fmt.Sprintf("KEY_%02d", index)] = strings.Repeat("x", 256)
	}
	added := directory.ServiceDefinition{Units: []directory.UnitDefinition{{Name: "db", Image: "postgres", Version: "16", Env: env}}}
	_, redefines := directory.Classify(directory.ServiceDefinition{}, added)
	var lines int
	for _, field := range declarationFieldsJSON(redefines) {
		if strings.HasPrefix(field.Field, "units[db].env[") {
			lines++
			if field.AfterCut != 0 || len(field.After) != 256 {
				t.Fatalf("%s cut: %d hidden, %d kept", field.Field, field.AfterCut, len(field.After))
			}
		}
	}
	if lines != 64 {
		t.Fatalf("%d env lines, want 64", lines)
	}
}

func TestS_6_AValueBeyondTheBoundCarriesTheHiddenBytes(t *testing.T) {
	long := strings.Repeat("y", maxDeclarationValueBytes+100)
	shown := declarationFieldsJSON([]directory.Field{{Name: "env", After: long}})
	if len(shown[0].After) != maxDeclarationValueBytes || shown[0].AfterCut != 100 || shown[0].BeforeCut != 0 {
		t.Fatalf("kept %d, hidden %d/%d", len(shown[0].After), shown[0].BeforeCut, shown[0].AfterCut)
	}
}
