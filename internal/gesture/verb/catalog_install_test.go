package verb

import (
	"slices"
	"testing"
)

// PREP T07-01 : catalog.install (D5 « Verbes ») n'est pas encore au registre.
// La route et le corps sont proposés (PREP-T07-01.md §6, P4) : si le code les
// change, ces constantes suivent, rien d'autre.
const (
	catalogInstallRoute = "POST /api/catalog/install"
	catalogInstallID    = "catalog.install"
	serviceDiscardID    = "service.discard"
)

// R-GESTE-1, R-D6-11 : catalog.install est un geste de niveau 1 qui vise un
// environnement nommé par le corps et se défait par service.discard. Il est
// ouvert aux jetons, bornés : le serveur en fait toujours une demande, et le
// socle reste hors de portée de tout jeton (R-GESTE-6), par la porte, pas par
// le registre.
func TestR_GESTE_6_CatalogInstallIsLevelOneAndBoundedForTokens(t *testing.T) {
	install, found := Default.Lookup(catalogInstallID)
	if !found {
		t.Fatalf("%s is not in the registry", catalogInstallID)
	}
	if install.Route != catalogInstallRoute {
		t.Errorf("route %q, want %q", install.Route, catalogInstallRoute)
	}
	if install.Level != 1 || !install.Token || install.AsksConfirmation() || !install.Bounded {
		t.Errorf("level %d, token %v, bounded %v: want level 1, open to tokens, bounded", install.Level, install.Token, install.Bounded)
	}
	if install.Target != TargetEnvironment || install.TargetField != "environment_id" || !slices.Contains(install.Body, "environment_id") {
		t.Errorf("target %q by %q in %v: want an environment named by the body", install.Target, install.TargetField, install.Body)
	}
	if install.Reverse != serviceDiscardID {
		t.Errorf("reverse %q, want %s", install.Reverse, serviceDiscardID)
	}
	if !slices.Contains(install.Body, "model") || !slices.Contains(install.Body, "machine_id") {
		t.Errorf("body %v: the model and the machine are named by the body", install.Body)
	}
	if install.Audit == "" {
		t.Error("a gesture that ends is written to the audit")
	}
	if !slices.ContainsFunc(Default.OpenToTokens(), func(open Verb) bool { return open.ID == catalogInstallID }) {
		t.Fatal("catalog.install is not offered to tokens")
	}
}

// L'inverse existe, sans quoi Check (R-A4-4) refuse le registre au démarrage.
// Au ticket, il n'est ouvert à aucun jeton non plus : D6 l'ouvre (P5).
func TestR_GESTE_6_TheReverseOfTheInstallIsRegisteredAndClosedToTokens(t *testing.T) {
	if err := Default.Check(); err != nil {
		t.Fatalf("the registry is not coherent: %v", err)
	}
	discard, found := Default.Lookup(serviceDiscardID)
	if !found {
		t.Fatalf("%s is not in the registry", serviceDiscardID)
	}
	if discard.Token {
		t.Errorf("%s is open to tokens before D6 decides", serviceDiscardID)
	}
	if discard.Target != TargetService {
		t.Errorf("%s targets %q, want the service it discards", serviceDiscardID, discard.Target)
	}
}

// Un seul verbe porte l'installation, et aucune autre route du registre ne
// reprend la sienne (R-A4-4 : une route, un geste).
func TestR_GESTE_6_NoOtherVerbInstallsAModel(t *testing.T) {
	count := 0
	for _, v := range Default.All() {
		for _, route := range v.Routes() {
			if route.Route == catalogInstallRoute {
				count++
				if v.ID != catalogInstallID {
					t.Errorf("%s answers on the route of catalog.install", v.ID)
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("the route %q is open %d times, want once", catalogInstallRoute, count)
	}
}
