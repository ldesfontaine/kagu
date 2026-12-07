package verb

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// service.revert est au registre avec sa route
// (AGENTS.md, « un geste a son niveau avant d'avoir une route »). Niveau 1 :
// il agit et se défait (D2 §6, « Verbes ») ; il vise le service de {id} par
// le seul rang de la version (number), envoie un docker.update sous son
// droit. Son inverse est inscrit : revenir à la version quittée. Ouvert aux
// jetons et borné (R-D2-13, TestR_GESTE_5_ARevertToAnotherImageRepositoryIsARequest).
func TestServiceRevert_IsInTheRegistryAtLevelOne(t *testing.T) {
	revert, found := Default.Lookup(RevertService)
	if !found {
		t.Fatal("service.revert is not in the registry")
	}
	if revert.Route != "POST /api/directory/services/{id}/actions/revert" || !slices.Equal(revert.Params, []string{"id"}) || revert.Target != TargetService {
		t.Errorf("route %q, params %v, target %q", revert.Route, revert.Params, revert.Target)
	}
	// Seul le rang vise une version ; ni nom, ni .env, ni données (R-D2-3).
	if !slices.Equal(revert.Body, []string{"number"}) {
		t.Errorf("body %v, want [number]", revert.Body)
	}
	if revert.Level != 1 || revert.Order != agentwire.KindDockerUpdate || !revert.Bounded || !revert.Token {
		t.Errorf("level %d, order %q, bounded %v, token %v", revert.Level, revert.Order, revert.Bounded, revert.Token)
	}
	if _, found := Default.Lookup(revert.Reverse); revert.Reverse == "" || !found {
		t.Errorf("reverse %q is not a registered verb", revert.Reverse)
	}
	if err := Default.Check(); err != nil {
		t.Error(err)
	}
}
