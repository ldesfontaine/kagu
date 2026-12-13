package verb

import (
	"slices"
	"testing"
)

// PREP T08-04 : catalog.install est ouvert à tous les modèles (R-D6-11). La
// route et le corps sont ceux que T07-01 propose (PREP-T07-01.md §2, P4), plus
// les champs de l'assistant (PREP-T08-04.md §3) : si le code les change, ces
// constantes suivent, rien d'autre.
const (
	assistantInstallID    = "catalog.install"
	assistantInstallRoute = "POST /api/catalog/install"
	assistantDiscardID    = "service.discard"
)

// R-D6-11 : une personne installe au niveau 1, un jeton dépose une demande
// pour tout modèle. Le registre ne dit qu'un niveau par verbe : le niveau 1 +
// Bounded est le patron de service.declare (le serveur calcule le niveau de
// chaque requête d'un jeton). Piège du ticket : laisser le verbe au niveau 1
// pour un jeton. Le test serveur (TestR_D6_11_*) tient le comportement ; ici,
// le registre.
func TestR_D6_11_CatalogInstallIsOpenToTokensAndEveryRequestOfATokenIsJudged(t *testing.T) {
	install, found := Default.Lookup(assistantInstallID)
	if !found {
		t.Fatalf("%s is not in the registry", assistantInstallID)
	}
	if install.Route != assistantInstallRoute {
		t.Errorf("route %q, want %q", install.Route, assistantInstallRoute)
	}
	if !install.Token {
		t.Error("catalog.install is closed to tokens: R-D6-11 opens it, as a request")
	}
	if install.Level != 1 || !install.Bounded {
		t.Errorf("level %d, bounded %v: want level 1 for a person and bounded, so the server asks for confirmation on every token request (PREP-T08-04.md P2)", install.Level, install.Bounded)
	}
	if install.Reverse != assistantDiscardID {
		t.Errorf("reverse %q, want %s", install.Reverse, assistantDiscardID)
	}
	if install.Target != TargetEnvironment {
		t.Errorf("target %q, want an environment (D6 « Verbes »)", install.Target)
	}
	for _, field := range []string{"model", "model_digest", "machine_id", "project", "environment", "address", "name", "secrets"} {
		if !slices.Contains(install.Body, field) {
			t.Errorf("body %v lacks %q", install.Body, field)
		}
	}
	if install.Audit == "" {
		t.Error("a gesture that ends is written to the audit")
	}
}

// Aucun secret ne passe par un jeton : le champ « secrets » du corps est
// celui de la personne ; le serveur le refuse à un jeton (TestR_D6_11 côté
// serveur). Ici : le registre ne fait pas de l'installation un verbe de
// niveau 3 ou 4 (pas de raison de fermer aux jetons : c'est une demande).
func TestR_D6_11_CatalogInstallIsNotClosedByALevelReason(t *testing.T) {
	install, found := Default.Lookup(assistantInstallID)
	if !found {
		t.Fatalf("%s is not in the registry", assistantInstallID)
	}
	if install.Level >= 3 || install.Reason != "" {
		t.Errorf("level %d reason %q: closed to tokens, which R-D6-11 does not say", install.Level, install.Reason)
	}
}

// R-GESTE-1 : l'inverse de l'installation existe, au niveau 1, sans quoi Check
// (R-A4-4) refuse le registre au démarrage. Il retire un service jamais
// déployé ; pas service.remove (niveau 2, qui garde des données).
func TestR_D6_2_TheReverseOfTheInstallIsServiceDiscardAndNotServiceRemove(t *testing.T) {
	if err := Default.Check(); err != nil {
		t.Fatalf("the registry is not coherent: %v", err)
	}
	discard, found := Default.Lookup(assistantDiscardID)
	if !found {
		t.Fatalf("%s is not in the registry", assistantDiscardID)
	}
	if discard.Level != 2 || discard.Token {
		t.Errorf("%s level %d, token %v, want level 2 closed to tokens until D6 decides (D6 « Verbes », ARB-91)", assistantDiscardID, discard.Level, discard.Token)
	}
	if discard.Target != TargetService {
		t.Errorf("%s targets %q, want the service it discards", assistantDiscardID, discard.Target)
	}
	if remove, found := Default.Lookup("service.remove"); found && remove.Level == 1 {
		t.Errorf("service.remove is level 1: the discard is not it")
	}
}
