package verb

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les verbes d'un service déployé (D1 « Verbes »). Les
// identifiants sont ceux de la fiche ; les routes suivent celles d'un
// service (/actions/…).
type lifecycleVerb struct {
	id      string
	route   string
	order   agentwire.Kind
	level   int
	token   bool
	reverse string
}

var lifecycleVerbs = []lifecycleVerb{
	{"service.stop", "POST /api/directory/services/{id}/actions/stop", agentwire.KindDockerStop, 1, true, "service.start"},
	{"service.start", "POST /api/directory/services/{id}/actions/start", agentwire.KindDockerStart, 1, true, "service.stop"},
	// Un jeton dépose une demande, que l'opérateur confirme (D1 « Agent IA »).
	{"service.remove", "POST /api/directory/services/{id}/actions/remove", agentwire.KindDockerRemove, 2, true, ""},
	// Interface seulement : un jeton ne purge pas.
	{"service.purge", "POST /api/directory/services/{id}/actions/purge", agentwire.KindDockerPurge, 3, false, ""},
}

// R-VIE-6, R-A4-2 : chaque geste a son niveau au registre avant d'avoir une
// route, vise le service de son {id} et envoie son ordre, avec le droit du
// genre (docker.update).
func TestR_VIE_6_ServiceGesturesHaveTheirLevel(t *testing.T) {
	for _, want := range lifecycleVerbs {
		t.Run(want.id, func(t *testing.T) {
			got, found := Default.Lookup(want.id)
			if !found {
				t.Fatalf("%s is not registered", want.id)
			}
			if got.Route != want.route || got.Target != TargetService || !slices.Equal(got.Params, []string{"id"}) {
				t.Errorf("route %q target %q params %v", got.Route, got.Target, got.Params)
			}
			if got.Level != want.level || got.Token != want.token || got.Reverse != want.reverse {
				t.Errorf("level %d token %v reverse %q, want %d %v %q", got.Level, got.Token, got.Reverse, want.level, want.token, want.reverse)
			}
			if got.Order != want.order || got.Right != agentpolicy.CapabilityDockerUpdate {
				t.Errorf("order %q right %q", got.Order, got.Right)
			}
			if byRoute, found := Default.ByRoute(want.route); !found || byRoute.ID != want.id {
				t.Errorf("route %s opens %q", want.route, byRoute.ID)
			}
		})
	}
}

// R-D1-8 : purger est de niveau 3 ; aucun jeton ne le porte, et le registre
// dit pourquoi. Un jeton qui le demande n'a pas de route.
func TestR_D1_8_ATokenNeverPurges(t *testing.T) {
	purge, found := Default.Lookup("service.purge")
	if !found {
		t.Fatal("service.purge is not registered")
	}
	if purge.Level != 3 || purge.Token || purge.Reason == "" || purge.AsksConfirmation() {
		t.Errorf("service.purge: level %d token %v reason %q", purge.Level, purge.Token, purge.Reason)
	}
	for _, open := range Default.OpenToTokens() {
		if open.ID == "service.purge" || open.Order == agentwire.KindDockerPurge {
			t.Errorf("%s is open to tokens and purges", open.ID)
		}
	}
}
