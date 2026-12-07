package verb

import (
	"slices"
	"testing"
)

// R-GESTE-5 (registre) : un retour vers une version d'un autre dépôt
// d'image est une demande, pour tout jeton. Le registre ne connaît ni les
// versions ni leurs images (verb n'importe pas deploy) : il dit que le niveau
// 1 de service.revert est borné, calculé à chaque requête d'un jeton comme
// celui de service.declare (Bounded), et que rien du jeton ne lève la borne :
// le verbe reste de niveau 1 ouvert aux jetons (la borne ne se lève pas en
// le fermant), et aucune autre route ni aucun champ du corps ne vise une
// version autrement que par son rang. Le calcul lui-même est jugé par
// TestR_D2_13_* (internal/domain/deploy, internal/edge/server).
func TestR_GESTE_5_ARevertToAnotherImageRepositoryIsARequest(t *testing.T) {
	revert, found := Default.Lookup(RevertService)
	if !found {
		t.Fatal("service.revert is not in the registry")
	}
	if !revert.Bounded || revert.Level != 1 || !revert.Token {
		t.Errorf("level %d, token %v, bounded %v: want level 1, open to tokens, bounded", revert.Level, revert.Token, revert.Bounded)
	}
	if len(revert.Also) != 0 {
		t.Errorf("another route reaches the revert: %+v", revert.Also)
	}
	if !slices.Equal(revert.Body, []string{"number"}) {
		t.Errorf("body %v: only the number targets a release", revert.Body)
	}
	// Les deux verbes qui changent ce qu'un service exécute ont la même borne.
	declare, _ := Default.Lookup(DeclareService)
	if declare.Bounded != revert.Bounded {
		t.Errorf("service.declare bounded %v, service.revert bounded %v", declare.Bounded, revert.Bounded)
	}
	if err := Default.Check(); err != nil {
		t.Error(err)
	}
}
