package verb

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-14 : les verbes de la prise en main (D1 « Verbes », A4 §160) ont
// leur niveau au registre avant d'avoir une route. Les routes suivent celles
// d'un service (/actions/…) (ARB-77, P11).
// service.adopt range le service (corps de service.move) et prépare son
// dossier (docker.deploy) ; service.unadopt n'écrit que dans la base.
func TestR_MODE_5_AdoptAndUnadoptAreLevelOneAndUndoEachOther(t *testing.T) {
	adopt, found := Default.Lookup("service.adopt")
	if !found {
		t.Fatal("service.adopt is not registered")
	}
	unadopt, found := Default.Lookup("service.unadopt")
	if !found {
		t.Fatal("service.unadopt is not registered")
	}
	if adopt.Route != "POST /api/directory/services/{id}/actions/adopt" || adopt.Target != TargetService || !slices.Equal(adopt.Params, []string{"id"}) {
		t.Errorf("adopt route %q target %q params %v", adopt.Route, adopt.Target, adopt.Params)
	}
	// Ranger se juge au départ et à l'arrivée, comme service.move.
	if adopt.Into != TargetEnvironment || !slices.Equal(adopt.Body, []string{"environment_id", "project_name"}) {
		t.Errorf("adopt into %q body %v", adopt.Into, adopt.Body)
	}
	if adopt.Order != agentwire.KindDockerDeploy || adopt.Right != agentpolicy.CapabilityDockerDeploy {
		t.Errorf("adopt order %q right %q", adopt.Order, adopt.Right)
	}
	if unadopt.Route != "POST /api/directory/services/{id}/actions/unadopt" || unadopt.Target != TargetService || unadopt.Order != "" {
		t.Errorf("unadopt route %q target %q order %q", unadopt.Route, unadopt.Target, unadopt.Order)
	}
	for _, verb := range []Verb{adopt, unadopt} {
		if verb.Level != 1 || !verb.Token || verb.Audit == "" || verb.Label == "" || verb.Summary == "" {
			t.Errorf("%s: level %d token %v audit %q label %q", verb.ID, verb.Level, verb.Token, verb.Audit, verb.Label)
		}
		if byRoute, found := Default.ByRoute(verb.Route); !found || byRoute.ID != verb.ID {
			t.Errorf("route %s opens %q", verb.Route, byRoute.ID)
		}
	}
	if adopt.Reverse != "service.unadopt" || unadopt.Reverse != "service.adopt" {
		t.Errorf("reverses %q, %q", adopt.Reverse, unadopt.Reverse)
	}
}
