package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le retour par jeton, jugé sur ce qu'il exécute (R-D2-13, R-GESTE-5).
const tokenRevertVerb = verb.RevertService

// tokenRevertBench : le banc du retour (revertBench : nextcloud, app
// nextcloud:29.0.4 et db postgres:16.4, chaque déploiement rapporte ses
// empreintes). Chaque déploiement réussi fait une version active, la
// précédente devient ancienne.
type tokenRevertBench struct {
	*revertBench
}

func newTokenRevertBench(t *testing.T) *tokenRevertBench {
	t.Helper()
	return &tokenRevertBench{newRevertBench(t)}
}

// first : la version 1, active.
func (b *tokenRevertBench) first(t *testing.T) {
	t.Helper()
	b.deployment(t, "/actions/deploy", agentwire.ActionSucceeded, "")
}

// shipped : l'opérateur change la déclaration, puis redéploie ; l'agent
// rapporte state. Réussi, c'est la nouvelle active ; en échec, l'active ne
// bouge pas et la dernière version est en échec.
func (b *tokenRevertBench) shipped(t *testing.T, state agentwire.ActionState, change func(*directory.ServiceDefinition)) {
	t.Helper()
	declared := b.declared(t)
	change(&declared)
	if got := callAPI(b.server.Server, http.MethodPut, "/api/directory/services/"+b.id, declaredServiceRequestOf(declared)); got.Code != http.StatusOK {
		t.Fatalf("declare: %d %s", got.Code, got.Body.String())
	}
	reason := ""
	if state == agentwire.ActionFailed {
		reason = agentwire.ReasonComposeFailed
	}
	b.deployment(t, "/actions/redeploy", state, reason)
}

func (b *tokenRevertBench) declared(t *testing.T) directory.ServiceDefinition {
	t.Helper()
	found, err := b.server.reader.GetDeclaredService(context.Background(), b.id)
	if err != nil {
		t.Fatal(err)
	}
	return found.Definition()
}

func (b *tokenRevertBench) appImage(t *testing.T) string {
	t.Helper()
	declared := b.declared(t)
	index := slices.IndexFunc(declared.Units, func(unit directory.UnitDefinition) bool { return unit.Name == "app" })
	if index < 0 {
		t.Fatal("no app unit")
	}
	return declared.Units[index].Image
}

func (b *tokenRevertBench) bearer(t *testing.T) (string, apitoken.Token) {
	t.Helper()
	return b.server.issueWriteToken(t, "agent", tokenRevertVerb)
}

func (b *tokenRevertBench) revertBy(bearer string, number int) *httptest.ResponseRecorder {
	return b.revertWith(bearer, fmt.Sprintf(`{"number":%d}`, number))
}

func (b *tokenRevertBench) revertWith(bearer, body string) *httptest.ResponseRecorder {
	return callBearerBody(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/revert", bearer, body)
}

// pendingReverts rend les demandes de retour en attente sur ce service.
func (b *tokenRevertBench) pendingReverts(t *testing.T) []verbrequest.Request {
	t.Helper()
	pending, err := b.server.requests.ListPending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(pending, func(request verbrequest.Request) bool {
		return request.Verb != tokenRevertVerb || request.ObjectID() != b.id
	})
}

// requireRevertRequest : 202, le verbe, une demande en attente sur ce
// service.
func (b *tokenRevertBench) requireRevertRequest(t *testing.T, label string, got *httptest.ResponseRecorder) verbRequestReplyJSON {
	t.Helper()
	if got.Code != http.StatusAccepted {
		t.Fatalf("%s: %d %s, want 202 and a request", label, got.Code, got.Body.String())
	}
	var reply verbRequestReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != tokenRevertVerb || reply.RequestID == "" || reply.State != "awaiting_confirmation" {
		t.Fatalf("%s: reply %+v", label, reply)
	}
	if !slices.ContainsFunc(b.pendingReverts(t), func(request verbrequest.Request) bool { return request.ID == reply.RequestID }) {
		t.Fatalf("%s: request %s not pending on %s", label, reply.RequestID, b.id)
	}
	return reply
}

// requireRevertActed : niveau 1, la réponse d'un verbe qui envoie un ordre.
func requireRevertActed(t *testing.T, label string, got *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != http.StatusOK {
		t.Fatalf("%s: %d %s, want 200 (level 1)", label, got.Code, got.Body.String())
	}
	var reply verbReplyJSON
	decodeAPI(t, got, &reply)
	if reply.Verb != tokenRevertVerb || reply.RunID == nil || *reply.RunID == "" {
		t.Fatalf("%s: reply %+v, want the run of the revert", label, reply)
	}
}

// changesOf rend la différence que l'opérateur voit pour une demande
// (GET /api/verb-requests).
func (b *tokenRevertBench) changesOf(t *testing.T, requestID string) *declarationJSON {
	t.Helper()
	got := callAPI(b.server.Server, http.MethodGet, "/api/verb-requests", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("verb requests: %d %s", got.Code, got.Body.String())
	}
	var listed verbRequestsResponse
	decodeAPI(t, got, &listed)
	index := slices.IndexFunc(listed.Requests, func(request verbRequestJSON) bool { return request.ID == requestID })
	if index < 0 {
		t.Fatalf("request %s not listed", requestID)
	}
	return listed.Requests[index].Declaration
}

func requireRedefined(t *testing.T, changes *declarationJSON, field, before, after string) {
	t.Helper()
	if changes == nil {
		t.Fatal("the request shows no difference")
	}
	if !slices.Contains(changes.Redefines, declarationFieldJSON{Field: field, Before: before, After: after}) {
		t.Fatalf("redefines %+v, want %s: %q -> %q", changes.Redefines, field, before, after)
	}
}

func withAppImage(image, version string) func(*directory.ServiceDefinition) {
	return func(declared *directory.ServiceDefinition) {
		for index := range declared.Units {
			if declared.Units[index].Name == "app" {
				declared.Units[index].Image, declared.Units[index].Version = image, version
			}
		}
	}
}

// R-D2-13 (ferme le ticket) : par jeton, un retour vers une version d'un
// autre dépôt d'image reçoit 202 et une demande, avec la différence ; rien ne
// part et la déclaration ne bouge pas. Un retour vers une version qui ne
// diffère que par le tag reste au niveau 1 : l'ordre part.
func TestR_D2_13_ATokenRevertIsJudgedOnWhatItRuns(t *testing.T) {
	t.Run("another image repository is a request", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)                                                                    // 1 : nextcloud:29.0.4
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1")) // 2 : active
		bearer, _ := b.bearer(t)
		before := b.updateRuns(t)

		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))

		if got := b.updateRuns(t); got != before {
			t.Fatalf("%d orders left before a person confirmed", got-before)
		}
		if image := b.appImage(t); image != "ghcr.io/x/cloud" {
			t.Fatalf("the declaration moved to %q before a person confirmed", image)
		}
		requireRedefined(t, b.changesOf(t, reply.RequestID), "units[app].image", "ghcr.io/x/cloud", "nextcloud")
	})
	t.Run("only the tag acts at level 1", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)                                                                   // 1 : nextcloud:29.0.4
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("nextcloud", "29.0.5")) // 2 : active
		bearer, _ := b.bearer(t)
		before := b.updateRuns(t)

		requireRevertActed(t, "revert to 1", b.revertBy(bearer, 1))

		if got := b.updateRuns(t); got != before+1 {
			t.Fatalf("%d orders left, want one docker.update", got-before)
		}
		if pending := b.pendingReverts(t); len(pending) != 0 {
			t.Fatalf("a revert at level 1 filed %d requests", len(pending))
		}
	})
}

// R-D2-13, piège du ticket : après un échec, la dernière version n'est pas
// celle qui tourne. Le retour se compare à l'active, ni à la dernière ni à la
// déclaration d'aujourd'hui (celle de la version en échec).
func TestR_D2_13_ARevertIsJudgedAgainstTheActiveRelease(t *testing.T) {
	t.Run("the last failed on the target's repository, the active runs another", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)                                                                    // 1 : nextcloud:29.0.4
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1")) // 2 : active
		b.shipped(t, agentwire.ActionFailed, withAppImage("nextcloud", "30.0.0"))     // 3 : failed
		bearer, _ := b.bearer(t)
		before := b.updateRuns(t)

		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))

		if got := b.updateRuns(t); got != before {
			t.Fatalf("%d orders left: the revert was compared to the last release, not the active one", got-before)
		}
		requireRedefined(t, b.changesOf(t, reply.RequestID), "units[app].image", "ghcr.io/x/cloud", "nextcloud")
	})
	t.Run("the last failed on another repository, the active runs the target's", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)                                                                   // 1 : nextcloud:29.0.4
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("nextcloud", "29.0.5")) // 2 : active
		b.shipped(t, agentwire.ActionFailed, withAppImage("ghcr.io/x/cloud", "1"))   // 3 : failed
		bearer, _ := b.bearer(t)

		requireRevertActed(t, "revert to 1", b.revertBy(bearer, 1))
	})
}

// R-D2-13 : une unité, un dossier, un port : tout ce que la liste blanche ne
// garde pas fait du retour une demande, qui nomme le champ.
func TestR_D2_13_EveryChangeOfWhatRunsIsARequest(t *testing.T) {
	cases := []struct {
		name   string
		change func(*directory.ServiceDefinition)
		field  string
	}{
		{"a unit that comes back", func(declared *directory.ServiceDefinition) {
			declared.Units = slices.DeleteFunc(declared.Units, func(unit directory.UnitDefinition) bool { return unit.Name == "db" })
		}, "units[db].image"},
		{"a published port", func(declared *directory.ServiceDefinition) { declared.Units[0].Ports = []string{"8081:80"} }, "units[app].ports"},
		{"a data folder", func(declared *directory.ServiceDefinition) {
			declared.Units[0].DataMounts = append(declared.Units[0].DataMounts, directory.DataMount{Name: "other", Path: "/srv/other"})
		}, "units[app].data_mounts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newTokenRevertBench(t)
			b.first(t)
			b.shipped(t, agentwire.ActionSucceeded, tc.change)
			bearer, _ := b.bearer(t)
			before := b.updateRuns(t)

			reply := b.requireRevertRequest(t, tc.name, b.revertBy(bearer, 1))

			if got := b.updateRuns(t); got != before {
				t.Fatalf("%d orders left before a person confirmed", got-before)
			}
			changes := b.changesOf(t, reply.RequestID)
			if changes == nil || !slices.ContainsFunc(changes.Redefines, func(field declarationFieldJSON) bool { return field.Field == tc.field }) {
				t.Fatalf("the request does not show %s: %+v", tc.field, changes)
			}
		})
	}
}

// R-GESTE-5 : aucun réglage du jeton ne lève la borne du retour. Tous les
// verbes, sans échéance, une portée limitée à la machine du service : le
// même retour vers un autre dépôt est toujours une demande.
func TestR_GESTE_5_NoTokenSettingLiftsTheRevertBound(t *testing.T) {
	b := newTokenRevertBench(t)
	b.first(t)
	b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1"))
	weekLived := 7
	requests := map[string]apitoken.Request{
		"every verb":       {Verbs: allVerbIDs()},
		"one week":         {Verbs: []string{tokenRevertVerb}, Days: &weekLived},
		"reach of machine": {Verbs: []string{tokenRevertVerb}, Reach: apitoken.Reach{OnlyMachines: true, Machines: []string{remoteID}}},
	}
	before := b.updateRuns(t)
	for label, request := range requests {
		request.Name, request.Client, request.Scope = label, "test", apitoken.ScopeWrite
		bearer, _, err := b.server.apiTokens.Create(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		b.requireRevertRequest(t, label, b.revertBy(bearer, 1))
	}
	if got := b.updateRuns(t); got != before {
		t.Fatalf("a token setting lifted the bound: %d orders left", got-before)
	}
}

// La borne est celle des jetons : la personne connectée revient vers un
// autre dépôt sans demande (D2 chemin 7, niveau 1).
func TestR_D2_13_APersonRevertsWithoutARequest(t *testing.T) {
	b := newTokenRevertBench(t)
	b.first(t)
	b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1"))
	before := b.updateRuns(t)

	if got := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/revert", map[string]any{"number": 1}); got.Code != http.StatusCreated {
		t.Fatalf("revert by a person: %d %s", got.Code, got.Body.String())
	}
	if got := b.updateRuns(t); got != before+1 {
		t.Fatalf("%d orders left, want one", got-before)
	}
	if pending := b.pendingReverts(t); len(pending) != 0 {
		t.Fatalf("a person's revert filed %d requests", len(pending))
	}
}

// R-GESTE-8 appliqué au retour : la demande confirmée se rejoue sous le jeton
// (verbReplayOf), un seul ordre part et la déclaration revient à la 1. Un
// jeton révoqué avant la confirmation ne rejoue rien.
func TestR_D2_13_TheConfirmedRevertIsReplayedUnderTheToken(t *testing.T) {
	t.Run("confirmed", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1"))
		bearer, _ := b.bearer(t)
		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))
		before := b.updateRuns(t)

		confirmed := callAPI(b.server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)
		if confirmed.Code < 200 || confirmed.Code > 299 {
			t.Fatalf("confirm: %d %s", confirmed.Code, confirmed.Body.String())
		}
		if got := b.updateRuns(t); got != before+1 {
			t.Fatalf("%d orders left at the confirmation, want one", got-before)
		}
		if image := b.appImage(t); image != "nextcloud" {
			t.Fatalf("declared image %q after the revert, want nextcloud", image)
		}
	})
	t.Run("the token is revoked first", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t)
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1"))
		bearer, token := b.bearer(t)
		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))
		if err := b.server.apiTokens.Revoke(context.Background(), token.ID); err != nil {
			t.Fatal(err)
		}
		before := b.updateRuns(t)

		confirmed := callAPI(b.server.Server, http.MethodPost, "/api/verb-requests/"+reply.RequestID+"/actions/confirm", nil)
		if confirmed.Code >= 200 && confirmed.Code <= 299 {
			t.Fatalf("a request of a revoked token was replayed: %d %s", confirmed.Code, confirmed.Body.String())
		}
		if got := b.updateRuns(t); got != before {
			t.Fatalf("%d orders left under a revoked token", got-before)
		}
		if image := b.appImage(t); image != "ghcr.io/x/cloud" {
			t.Fatalf("the declaration moved to %q under a revoked token", image)
		}
	})
}

// Négatifs de sécurité : un retour que le geste refuserait ne dépose pas de
// demande (comme askDeclaration juge par CheckDeclaration avant de la
// déposer), et ne répond jamais 500. Une version en échec d'un autre dépôt :
// le refus de T06-19, pas une demande ; un rang inconnu : un refus ; un corps
// illisible : 400.
func TestR_D2_13_ARevertThatWouldBeRefusedFilesNoRequest(t *testing.T) {
	b := newTokenRevertBench(t)
	b.first(t)                                                                   // 1
	b.shipped(t, agentwire.ActionSucceeded, withAppImage("nextcloud", "29.0.5")) // 2 : active
	b.shipped(t, agentwire.ActionFailed, withAppImage("ghcr.io/x/cloud", "1"))   // 3 : failed
	bearer, _ := b.bearer(t)
	before := b.updateRuns(t)

	if got := b.revertBy(bearer, 3); got.Code != http.StatusConflict || errorCode(t, got) != "deploy.release_failed" {
		t.Errorf("revert to a failed release: %d %s, want 409 deploy.release_failed", got.Code, got.Body.String())
	}
	if got := b.revertBy(bearer, 99); got.Code < 400 || got.Code > 499 {
		t.Errorf("revert to an unknown release: %d %s, want a refusal", got.Code, got.Body.String())
	}
	for _, body := range []string{`{"number":"1"}`, `{"number":1,"name":"x"}`, `not json`} {
		if got := b.revertWith(bearer, body); got.Code != http.StatusBadRequest {
			t.Errorf("body %s: %d %s, want 400", body, got.Code, got.Body.String())
		}
	}
	if pending := b.pendingReverts(t); len(pending) != 0 {
		t.Fatalf("%d requests filed for reverts that would be refused", len(pending))
	}
	if got := b.updateRuns(t); got != before {
		t.Fatalf("%d orders left", got-before)
	}
}

// fileOnApp pose ce fichier sur l'unité app, comme apply le fait : par
// l'annuaire ; le prochain déploiement le porte dans sa version.
func (b *tokenRevertBench) fileOnApp(t *testing.T, file directory.FileDefinition) {
	t.Helper()
	declared := b.declared(t)
	for index := range declared.Units {
		if declared.Units[index].Name == "app" {
			declared.Units[index].Files = []directory.FileDefinition{file}
		}
	}
	if _, err := b.server.directory.UpdateService(context.Background(), b.id, declared); err != nil {
		t.Fatal(err)
	}
}

// R-D4-8 : un retour qui ramène un ancien fichier en change un ; sa demande
// montre la différence du fichier, deux contenus entiers, comme une
// déclaration. Un retour qui ne touche aucun fichier rend une liste vide.
func TestR_D4_8_ARevertRequestShowsTheFileDifference(t *testing.T) {
	older := "server {\n  listen 80;\n}\n"
	newer := "server {\n  listen 8080;\n}\n"
	t.Run("the target brings back an older file", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.fileOnApp(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: older})
		b.first(t) // 1
		b.fileOnApp(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: newer})
		b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "") // 2 : active
		bearer, _ := b.bearer(t)

		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))

		shown := b.changesOf(t, reply.RequestID).Files
		want := declarationFileJSON{Unit: "app", Name: "nginx.conf", Path: nginxPath, Change: "changed", Before: newer, After: older, Refs: []string{}}
		if len(shown) != 1 || !shownFileEqual(shown[0], want) {
			t.Fatalf("the request shows %+v, want %+v", shown, want)
		}
	})
	t.Run("the target had no file", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.first(t) // 1
		b.fileOnApp(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: newer})
		b.deployment(t, "/actions/redeploy", agentwire.ActionSucceeded, "") // 2 : active
		bearer, _ := b.bearer(t)

		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))

		shown := b.changesOf(t, reply.RequestID).Files
		want := declarationFileJSON{Unit: "app", Name: "nginx.conf", Path: nginxPath, Change: "removed", Before: newer, Refs: []string{}}
		if len(shown) != 1 || !shownFileEqual(shown[0], want) {
			t.Fatalf("the request shows %+v, want %+v", shown, want)
		}
	})
	t.Run("no file changes", func(t *testing.T) {
		b := newTokenRevertBench(t)
		b.fileOnApp(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: older})
		b.first(t)                                                                    // 1
		b.shipped(t, agentwire.ActionSucceeded, withAppImage("ghcr.io/x/cloud", "1")) // 2 : active
		bearer, _ := b.bearer(t)

		reply := b.requireRevertRequest(t, "revert to 1", b.revertBy(bearer, 1))

		if shown := b.changesOf(t, reply.RequestID).Files; shown == nil || len(shown) != 0 {
			t.Fatalf("the request shows files %#v, want an empty list", shown)
		}
	})
}
