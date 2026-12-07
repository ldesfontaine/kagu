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

// R-A4-12 (registre) : service.revert est ouvert aux jetons et borné : le
// serveur juge à chaque requête s'il agit ou dépose une demande, et depuis
// une décision en attente il dépose toujours (deploy.RevertAsksPerson).
func TestR_A4_12_RevertNeverDecidesByToken(t *testing.T) {
	revert, found := Default.Lookup("service.revert")
	if !found {
		t.Fatal("service.revert is not in the registry")
	}
	if !revert.Token || !revert.Bounded {
		t.Errorf("service.revert: token %v, bounded %v, want both: R-A4-12 is judged per request", revert.Token, revert.Bounded)
	}
}
