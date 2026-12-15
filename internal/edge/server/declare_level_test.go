package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
)

// La clé du refus de R-D1-16, telle que la fiche l'écrit.
const keyRegistryLocal = "directory.registry_local"

// levelRedefinitions sont les déclarations de blog que la fiche nomme au
// premier rang de R-D1-15 : chacune change ce que le service exécute.
func (b *declareBench) levelRedefinitions() map[string]func(*testing.T) directory.ServiceDefinition {
	edited := func(edit func(*directory.ServiceDefinition)) directory.ServiceDefinition {
		definition := b.blogDeclare
		definition.Units = slices.Clone(definition.Units)
		edit(&definition)
		return definition
	}
	return map[string]func(*testing.T) directory.ServiceDefinition{
		"repository": func(*testing.T) directory.ServiceDefinition {
			return edited(func(d *directory.ServiceDefinition) { d.Units[0].Image, d.Units[0].Version = "ghcr.io/x/debug", "1" })
		},
		"command": func(t *testing.T) directory.ServiceDefinition {
			return declareWithCommand(t, b.blogDeclare, []string{"sh", "-c", "env"})
		},
		"health.test": func(t *testing.T) directory.ServiceDefinition {
			return declareWithHealthTest(t, b.blogDeclare, []string{"sh", "-c", "cat /proc/1/environ"})
		},
		"declared file": func(t *testing.T) directory.ServiceDefinition {
			return declareWithFile(t, b.blogDeclare, "/etc/nginx/nginx.conf", "events {}")
		},
		"env value": func(t *testing.T) directory.ServiceDefinition {
			return declareWithEnvValue(t, b.blogDeclare, "NODE_OPTIONS", "--require /var/lib/ghost/x.js")
		},
		"join_proxy": func(t *testing.T) directory.ServiceDefinition {
			return declareWithJoinProxy(t, b.blogDeclare)
		},
	}
}

// shownFieldOf est ce que le nom du champ redéfini, dans la demande, porte
// pour chaque redéfinition (forme proposée : P5 de PREP-T06-15.md).
var shownFieldOf = map[string]string{
	"repository": "units[app].image", "command": "units[app].command", "health.test": "units[app].health",
	"declared file": "units[app].files", "env value": "units[app].env", "join_proxy": "units[app].join_proxy",
}

// requireUnchanged vérifie que la déclaration de blog est celle d'avant.
func (b *declareBench) requireUnchanged(t *testing.T, label string) {
	t.Helper()
	if now := b.declaration(t, b.blog); bodyOf(t, now) != bodyOf(t, b.blogDeclare) {
		t.Fatalf("%s: the directory changed: %+v", label, now)
	}
}

// reorderedBody réécrit un corps clés triées, sans espace : un autre texte
// pour la même déclaration.
func reorderedBody(t *testing.T, body string) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	reordered, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if string(reordered) == body {
		t.Fatal("the reordered body is the same text")
	}
	return string(reordered)
}

// R-D1-15 (critère 4 de D1 §8) : un jeton qui change le dépôt de l'image,
// command, health.test, un fichier déclaré, une valeur d'env ou join_proxy
// reçoit 202 et une demande qui nomme le champ ; l'annuaire est inchangé. Le
// même jeton qui change la seule version agit, 200. Le corps se compare
// typé : des clés déplacées ne changent rien au niveau, ni dans un sens ni
// dans l'autre.
func TestR_D1_15_AnythingButTheVersionOfADeclaredImageIsLevel2(t *testing.T) {
	b := newDeclareBench(t)
	for label, redefinition := range b.levelRedefinitions() {
		t.Run(label, func(t *testing.T) {
			reply := requireRequest(t, label, b.update(b.bearer, b.blog, bodyOf(t, redefinition(t))))
			b.requireUnchanged(t, label)
			pending := b.pendingRequests(t)
			index := slices.IndexFunc(pending, func(request verbRequestJSON) bool { return request.ID == reply.RequestID })
			if index < 0 || pending[index].Declaration == nil || len(pending[index].Declaration.Redefines) == 0 {
				t.Fatalf("%s: the request shows no redefinition: %+v", label, pending)
			}
			named := slices.ContainsFunc(pending[index].Declaration.Redefines, func(field declarationFieldJSON) bool {
				return strings.Contains(field.Field, shownFieldOf[label])
			})
			if !named {
				t.Errorf("%s: no redefined field names it: %+v", label, pending[index].Declaration.Redefines)
			}
		})
	}

	t.Run("keys moved around an image change", func(t *testing.T) {
		body := reorderedBody(t, bodyOf(t, b.levelRedefinitions()["repository"](t)))
		requireRequest(t, "keys moved", b.update(b.bearer, b.blog, body))
		b.requireUnchanged(t, "keys moved")
	})

	t.Run("an image change with the ports reordered", func(t *testing.T) {
		two := b.blogDeclare
		two.Units = slices.Clone(two.Units)
		two.Units[0].Ports = []string{"2368", "9000"}
		if got := callAPI(b.Server, http.MethodPut, "/api/directory/services/"+b.blog, declaredServiceRequestOf(two)); got.Code != http.StatusOK {
			t.Fatalf("operator: %d %s", got.Code, got.Body.String())
		}
		b.blogDeclare = b.declaration(t, b.blog)
		changed := b.blogDeclare
		changed.Units = slices.Clone(changed.Units)
		changed.Units[0].Image = "ghcr.io/x/debug"
		changed.Units[0].Ports = []string{"9000", "2368"}
		requireRequest(t, "ports reordered", b.update(b.bearer, b.blog, bodyOf(t, changed)))
		b.requireUnchanged(t, "ports reordered")
	})

	t.Run("the version alone, keys moved", func(t *testing.T) {
		version := b.blogDeclare
		version.Units = slices.Clone(version.Units)
		version.Units[0].Version = "5.81"
		got := b.update(b.bearer, b.blog, reorderedBody(t, bodyOf(t, version)))
		if got.Code != http.StatusOK {
			t.Fatalf("version only: %d %s, want 200", got.Code, got.Body.String())
		}
		if now := b.declaration(t, b.blog); now.Units[0].Version != "5.81" {
			t.Fatalf("the version did not change: %+v", now.Units[0])
		}
	})
}

// R-GESTE-8 pour R-D1-15 : la demande confirmée est rejouée sous le jeton et
// rejugée. Un jeton révoqué entre le dépôt et la confirmation : rien ne
// s'écrit (la révocation clôt ses demandes, la confirmation répond 404).
func TestR_D1_15_TheConfirmedRequestIsReplayedUnderTheToken(t *testing.T) {
	b := newDeclareBench(t)
	bearer, token := b.issueWriteToken(t, "agent-revoked", verb.DeclareService)
	reply := requireRequest(t, "repository", b.update(bearer, b.blog, bodyOf(t, b.levelRedefinitions()["repository"](t))))
	if err := b.apiTokens.Revoke(context.Background(), token.ID); err != nil {
		t.Fatal(err)
	}
	if got := b.confirmRequest(reply.RequestID); got.Code/100 == 2 {
		t.Fatalf("confirm under a revoked token: %d %s, want a refusal", got.Code, got.Body.String())
	}
	b.requireUnchanged(t, "revoked")
}

// everyTokenSetting : les réglages les plus larges d'un jeton d'écriture, que
// les tests de R-GESTE-5 essaient chacun : tous les verbes, sans échéance, une
// portée limitée à la machine.
func everyTokenSetting() map[string]apitoken.Request {
	weekLived := 7
	settings := map[string]apitoken.Request{
		"every verb":       {Verbs: allVerbIDs()},
		"every verb, ever": {Verbs: allVerbIDs(), Days: &weekLived},
		"reach of machine": {Verbs: allVerbIDs(), Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}}},
	}
	for label, request := range settings {
		request.Name, request.Client, request.Scope = label, "test", apitoken.ScopeWrite
		settings[label] = request
	}
	return settings
}

// R-GESTE-5 : aucun réglage de jeton ne lève le niveau 2. Tous les verbes,
// sans échéance, une portée limitée à la machine : chaque redéfinition de
// R-D1-15 reçoit le même 202, et l'annuaire ne change pas.
func TestR_GESTE_5_NoTokenSettingLiftsLevel2(t *testing.T) {
	b := newDeclareBench(t)
	bearers := map[string]string{}
	for label, request := range everyTokenSetting() {
		bearer, _, err := b.apiTokens.Create(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		bearers[label] = bearer
	}
	for change, redefinition := range b.levelRedefinitions() {
		t.Run(change, func(t *testing.T) {
			body := bodyOf(t, redefinition(t))
			for setting, bearer := range bearers {
				requireRequest(t, setting+", "+change, b.update(bearer, b.blog, body))
			}
			b.requireUnchanged(t, change)
		})
	}
}

// requireRegistryLocal vérifie le refus de R-D1-16 : la clé, aucun 2xx.
func requireRegistryLocal(t *testing.T, label string, got *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code/100 == 2 || errorCode(t, got) != keyRegistryLocal {
		t.Fatalf("%s: %d %s, want %s", label, got.Code, got.Body.String(), keyRegistryLocal)
	}
}

// R-D1-16 (critère 5 de D1 §8) : un jeton qui déclare une image d'un
// registre sur la boucle locale ou le pont Docker reçoit
// directory.registry_local, par création comme par modification : aucune
// demande, rien d'écrit. L'accord que la personne donne ne vaut pas pour un
// jeton. Une personne reçoit d'abord la même clé (l'écran pose la question),
// puis déclare après avoir confirmé. Une image qui reste se change au niveau
// 1 par jeton : seule une image nouvelle se juge.
func TestR_D1_16_ALocalRegistryIsDeclaredOnlyByAPerson(t *testing.T) {
	for _, image := range []string{"127.0.0.1:5000/x", "172.17.0.1:5000/x", "[::1]/x"} {
		t.Run(image, func(t *testing.T) {
			b := newDeclareBench(t)
			count, pending := b.serviceCount(t), len(b.pendingRequests(t))

			created := b.blogDeclare
			created.Name, created.ComposeProject = "notes", "notes"
			created.Units = []directory.UnitDefinition{{Name: "app", Image: image, Version: "1"}}
			requireRegistryLocal(t, "token, creation", b.create(b.bearer, bodyOf(t, created)))

			changed := b.blogDeclare
			changed.Units = slices.Clone(changed.Units)
			changed.Units[0].Image = image
			requireRegistryLocal(t, "token, update", b.update(b.bearer, b.blog, bodyOf(t, changed)))

			if b.serviceCount(t) != count || len(b.pendingRequests(t)) != pending {
				t.Fatal("a token's local registry wrote the directory or filed a request")
			}
			b.requireUnchanged(t, "token")

			requireRegistryLocal(t, "person, unconfirmed", callAPI(b.Server, http.MethodPost, "/api/directory/services", declaredServiceRequestOf(created)))
			if b.serviceCount(t) != count {
				t.Fatal("an unconfirmed local registry was declared")
			}

			t.Run("the person confirms", func(t *testing.T) {
				body := confirmingLocalRegistry(t, bodyOf(t, created))
				got := callAPI(b.Server, http.MethodPost, "/api/directory/services", json.RawMessage(body))
				if got.Code != http.StatusCreated {
					t.Fatalf("person, confirmed: %d %s, want 201", got.Code, got.Body.String())
				}
			})

			t.Run("the token sends the person's confirmation", func(t *testing.T) {
				body := confirmingLocalRegistry(t, bodyOf(t, changed))
				if got := b.update(b.bearer, b.blog, body); got.Code/100 == 2 {
					t.Fatalf("token, confirmation forged: %d %s", got.Code, got.Body.String())
				}
				b.requireUnchanged(t, "token, confirmation forged")
			})

			t.Run("a version of an image that stays", func(t *testing.T) {
				local := b.blogDeclare
				local.Name, local.ComposeProject = "mirror", "mirror"
				local.Units = []directory.UnitDefinition{{Name: "app", Image: image, Version: "1"}}
				id := declareLocalByPerson(t, b, local)
				bumped := b.declaration(t, id)
				bumped.Units = slices.Clone(bumped.Units)
				bumped.Units[0].Version = "2"
				if got := b.update(b.bearer, id, bodyOf(t, bumped)); got.Code != http.StatusOK {
					t.Fatalf("token, version of a local image: %d %s, want 200", got.Code, got.Body.String())
				}
			})
		})
	}
}

// R-D1-16 : un nom de registre que le serveur ne résout pas refuse un jeton
// sous la même clé qu'un registre local (pas d'oracle sur le DNS du serveur),
// par création comme par modification, sans demande ni écriture ; une
// personne le déclare sans question ni accord.
func TestR_D1_16_AnUnresolvedRegistryIsRefusedToATokenOnly(t *testing.T) {
	b := newDeclareBench(t)
	image := unresolvedRegistry + "/essai/app"
	count, pending := b.serviceCount(t), len(b.pendingRequests(t))

	created := b.blogDeclare
	created.Name, created.ComposeProject = "notes", "notes"
	created.Units = []directory.UnitDefinition{{Name: "app", Image: image, Version: "1"}}
	requireRegistryLocal(t, "token, creation", b.create(b.bearer, bodyOf(t, created)))

	changed := b.blogDeclare
	changed.Units = slices.Clone(changed.Units)
	changed.Units[0].Image = image
	requireRegistryLocal(t, "token, update", b.update(b.bearer, b.blog, bodyOf(t, changed)))

	if b.serviceCount(t) != count || len(b.pendingRequests(t)) != pending {
		t.Fatal("a token's unresolved registry wrote the directory or filed a request")
	}
	b.requireUnchanged(t, "token")

	got := callAPI(b.Server, http.MethodPost, "/api/directory/services", declaredServiceRequestOf(created))
	if got.Code != http.StatusCreated {
		t.Fatalf("person, unresolved, no accord: %d %s, want 201", got.Code, got.Body.String())
	}
}

// R-D1-16 et R-GESTE-8 : une demande en attente qui porte un registre local
// (déposée avant ce code, ou par une autre route) est rejugée au rejeu sous
// le jeton : la confirmation de la personne ne la fait pas passer. Un corps
// gardé qui porterait l'accord du registre ne passe pas non plus : local_registry
// n'est pas dans le corps du verbe, l'admission du rejeu clôt la demande.
func TestR_D1_16_AConfirmedRequestIsJudgedAgainUnderTheToken(t *testing.T) {
	b := newDeclareBench(t)
	_, token := b.issueWriteToken(t, "agent-before", verb.DeclareService)
	changed := b.blogDeclare
	changed.Units = slices.Clone(changed.Units)
	changed.Units[0].Image = "127.0.0.1:5000/x"
	file := func(body string) string {
		filed, err := b.verbRequests.Submit(context.Background(), verbrequest.Submission{
			Verb: verb.DeclareService, ObjectName: "blog", Params: map[string]string{"id": b.blog},
			Body: body, TokenID: token.ID, TokenName: token.Name,
		})
		if err != nil {
			t.Fatal(err)
		}
		return filed.ID
	}
	requireRegistryLocal(t, "replay", b.confirmRequest(file(bodyOf(t, changed))))
	b.requireUnchanged(t, "replay")

	if got := b.confirmRequest(file(confirmingLocalRegistry(t, bodyOf(t, changed)))); got.Code/100 == 2 {
		t.Fatalf("replay with the accord: %d %s, want a refusal", got.Code, got.Body.String())
	}
	b.requireUnchanged(t, "replay with the accord")
}

// confirmingLocalRegistry rend le corps d'une déclaration avec l'accord de
// la personne à la question du registre local.
func confirmingLocalRegistry(t *testing.T, body string) string {
	t.Helper()
	var request declaredServiceRequest
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	request.LocalRegistry = true
	confirmed, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return string(confirmed)
}

// declareLocalByPerson déclare, comme une personne qui a confirmé, un
// service dont l'image vient d'un registre local ; rend son identifiant.
func declareLocalByPerson(t *testing.T, b *declareBench, definition directory.ServiceDefinition) string {
	t.Helper()
	request := declaredServiceRequestOf(definition)
	request.LocalRegistry = true
	got := callAPI(b.Server, http.MethodPost, "/api/directory/services", request)
	if got.Code != http.StatusCreated {
		t.Fatalf("person, confirmed: %d %s", got.Code, got.Body.String())
	}
	var created declaredServiceJSON
	decodeAPI(t, got, &created)
	return created.ID
}
