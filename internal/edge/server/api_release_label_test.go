package server

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le renommage de T06-21 (D2 §5, « Verbes ») et sa clé de refus.
const (
	releaseLabelRoute   = "PUT /api/directory/services/{id}/releases/{number}/label"
	releaseLabelVerb    = "service.release.label"
	releaseLabelRefusal = "deploy.release_label_invalid"
)

// labeledReply : le nom d'une version dans l'API. label est ce qui est
// gardé, shown_label ce que l'écran montre, rendu par le serveur.
type labeledReply struct {
	Number     int    `json:"number"`
	State      string `json:"state"`
	Label      string `json:"label"`
	ShownLabel string `json:"shown_label"`
}

func (b *releaseBench) labeled(t *testing.T) []labeledReply {
	t.Helper()
	got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("releases: %d %s", got.Code, got.Body.String())
	}
	var reply struct {
		Releases []labeledReply `json:"releases"`
	}
	decodeAPI(t, got, &reply)
	return reply.Releases
}

func (b *releaseBench) rename(number, label string) int {
	path := "/api/directory/services/" + b.id + "/releases/" + number + "/label"
	return callAPI(b.server.Server, http.MethodPut, path, map[string]any{"label": label}).Code
}

// R-D2-12 par l'API : sans nom, l'étiquette de l'unité principale
// (nextcloud:29.0.4) ; « label » du corps de « Déployer » tel quel. Le rang
// est rendu pour viser, à côté du nom, jamais dedans.
func TestR_D2_12_TheDeployBodyCarriesTheName(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	b.send(t, "/actions/redeploy", map[string]any{"label": "5.2.3"}, agentwire.ActionSucceeded, "")

	got := b.labeled(t)
	if len(got) != 2 {
		t.Fatalf("releases %+v", got)
	}
	if got[0].Number != 2 || got[0].Label != "5.2.3" || got[0].ShownLabel != "5.2.3" {
		t.Errorf("named release %+v", got[0])
	}
	if got[1].Number != 1 || got[1].Label != "29.0.4" || got[1].ShownLabel != "29.0.4" {
		t.Errorf("default release %+v", got[1])
	}
}

// Un nom de 65 caractères, ou qui porte un caractère de contrôle, est refusé
// par 422 sous sa clé, avant toute écriture : aucune version, aucun ordre.
func TestR_D2_12_ARefusedNameWritesNothing(t *testing.T) {
	b := newReleaseBench(t)
	for name, label := range map[string]string{
		"65 characters": strings.Repeat("a", 65),
		"control":       "5.96\r\nX-Injected: 1",
		"bidi":          "5.96\u202e",
	} {
		got := callAPI(b.server.Server, http.MethodPost, "/api/directory/services/"+b.id+"/actions/deploy", map[string]any{"label": label})
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != releaseLabelRefusal {
			t.Errorf("%s: %d %s, want 422 %s", name, got.Code, got.Body.String(), releaseLabelRefusal)
		}
	}
	if got := b.labeled(t); len(got) != 0 {
		t.Errorf("a refused name wrote releases: %+v", got)
	}
}

// « Renommer » (niveau 1) change le nom de la version de ce rang, jamais son
// rang ni son état ; l'audit écrit le nom et garde le rang dans ses
// détails (D2 §2, « Nommer une version »).
func TestR_D2_12_RenameChangesOnlyTheName(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	b.send(t, "/actions/redeploy", map[string]any{}, agentwire.ActionSucceeded, "")
	before := b.labeled(t)
	after := b.server.latestAuditID(t)

	if code := b.rename("1", "première mise en ligne"); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("rename: %d", code)
	}
	got := b.labeled(t)
	if len(got) != len(before) || got[1].Number != 1 || got[1].State != before[1].State || got[1].Label != "première mise en ligne" {
		t.Fatalf("after rename %+v, before %+v", got, before)
	}
	if got[0] != before[0] {
		t.Errorf("rename touched another release: %+v -> %+v", before[0], got[0])
	}

	renamed, ok := verb.Default.Lookup(releaseLabelVerb)
	if !ok {
		t.Fatalf("verb %s not registered", releaseLabelVerb)
	}
	events := b.server.auditSince(t, after)
	index := slices.IndexFunc(events, func(event audit.Event) bool { return string(event.Action) == string(renamed.Audit) })
	if index < 0 {
		t.Fatalf("no audit event %s in %+v", renamed.Audit, events)
	}
	if details := events[index].Details; details["number"] != "1" || details["label"] != "première mise en ligne" {
		t.Errorf("audit details %+v, want the name and the rank", details)
	}
}

// Le corps du renommage ne porte que le nom : un « number » glissé dedans ne
// change aucun rang, quelle que soit la réponse.
func TestR_D2_12_RenameNeverMovesTheRank(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	path := "/api/directory/services/" + b.id + "/releases/1/label"
	callAPI(b.server.Server, http.MethodPut, path, map[string]any{"label": "x", "number": 7})
	if got := b.labeled(t); len(got) != 1 || got[0].Number != 1 {
		t.Fatalf("releases %+v", got)
	}
}

// Une version se vise par son rang écrit exactement, comme GET
// …/releases/{number} : « 01 », « +1 », « 0 », un nom, un rang absent ne
// visent rien (404). Un nom refusé au déploiement l'est au renommage.
func TestR_D2_12_RenameTargetsTheExactRank(t *testing.T) {
	b := newReleaseBench(t)
	b.send(t, "/actions/deploy", map[string]any{}, agentwire.ActionSucceeded, "")
	for _, number := range []string{"01", "+1", "0", "-1", "1.0", "29.0.4", "2"} {
		if code := b.rename(number, "x"); code != http.StatusNotFound {
			t.Errorf("rank %q: %d, want 404", number, code)
		}
	}
	for _, label := range []string{strings.Repeat("a", 65), "5.96\n5.97", ""} {
		if code := b.rename("1", label); code != http.StatusUnprocessableEntity {
			t.Errorf("rename to %q: %d, want 422", label, code)
		}
	}
	if got := b.labeled(t); got[0].Label != "29.0.4" {
		t.Errorf("a refused rename wrote: %+v", got[0])
	}
}

// Piège du ticket : rien ne vise une version par son nom. La route de
// renommage existe, aucune route n'a de segment {label}, et le verbe vise par
// {id} et {number}.
func TestR_D2_12_NoRouteTargetsAReleaseByItsName(t *testing.T) {
	routes, err := os.ReadFile("testdata/routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(routes), releaseLabelRoute+"\n") {
		t.Errorf("routes.txt lacks %s", releaseLabelRoute)
	}
	if strings.Contains(string(routes), "{label}") {
		t.Error("a route targets a release by its name")
	}
	renamed, ok := verb.Default.Lookup(releaseLabelVerb)
	if !ok {
		t.Fatalf("verb %s not registered", releaseLabelVerb)
	}
	if renamed.Route != releaseLabelRoute || !slices.Equal(renamed.Params, []string{"id", "number"}) || !slices.Equal(renamed.Body, []string{"label"}) {
		t.Errorf("verb %+v", renamed)
	}
}
