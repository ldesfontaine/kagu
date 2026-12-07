package verb

import (
	"slices"
	"testing"
)

// Un geste a son niveau avant d'avoir sa route. service.keep
// garde la version qui attend une décision (elle devient active) : niveau 2
// (R-A4-12), ouvert aux jetons pour qu'ils déposent une demande ; il vise le
// service de {id}, sans corps ; il n'envoie aucun ordre (la version tourne
// déjà) et n'a pas d'inverse (niveau 2).
func TestServiceKeep_IsInTheRegistryAtLevelTwo(t *testing.T) {
	keep, found := Default.Lookup("service.keep")
	if !found {
		t.Fatal("service.keep is not in the registry")
	}
	if keep.Route != "POST /api/directory/services/{id}/actions/keep" || !slices.Equal(keep.Params, []string{"id"}) || keep.Target != TargetService {
		t.Errorf("route %q, params %v, target %q", keep.Route, keep.Params, keep.Target)
	}
	if len(keep.Body) != 0 {
		t.Errorf("body %v, want none: the release kept is the one that awaits", keep.Body)
	}
	if keep.Level != 2 || !keep.Token || !keep.AsksConfirmation() || keep.Reverse != "" {
		t.Errorf("level %d, token %v, reverse %q", keep.Level, keep.Token, keep.Reverse)
	}
	if err := Default.Check(); err != nil {
		t.Error(err)
	}
}

// R-A4-12 (registre) : depuis une décision en attente, service.revert ne
// tranche jamais par jeton. Il est fermé aux jetons tant que le registre ne
// juge pas ce que la version visée exécute (ARB-86, T06-22) : plus strict
// que le niveau 2, il le reste ici. Quand T06-22 l'ouvre, il doit porter le
// niveau 2 depuis une décision (R-A4-12) : ce test changera avec lui.
func TestR_A4_12_RevertNeverDecidesByToken(t *testing.T) {
	revert, found := Default.Lookup("service.revert")
	if !found {
		t.Fatal("service.revert is not in the registry")
	}
	if revert.Token {
		t.Errorf("service.revert is open to tokens: R-A4-12 must be judged per request first")
	}
}
