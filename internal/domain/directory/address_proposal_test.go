package directory

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// T07-06 : l'adresse proposée sous le domaine de base (D5 R-D5-6, R-ADR-2).
// La personne n'a rien à saisir ; l'écran affiche ce que le serveur rend.

// Le test qui ferme R-D5-6, tel que le ticket le dit.
func TestR_D5_6(t *testing.T) {
	const base = "apps.example.org"
	cases := []struct {
		name string
		in   proposalCase
		want string
	}{
		{"principal", proposalCase{Base: base, Service: "wiki", Project: "wiki", Environment: "production", Main: true}, "wiki.apps.example.org"},
		{"autre environnement", proposalCase{Base: base, Service: "wiki", Project: "wiki", Environment: "preprod"}, "wiki-preprod.apps.example.org"},
		{"projet d'un autre nom", proposalCase{Base: base, Service: "wordpress", Project: "jiffy", Environment: "production", Main: true}, "jiffy-wordpress.apps.example.org"},
		{"projet d'un autre nom, autre environnement", proposalCase{Base: base, Service: "wordpress", Project: "jiffy", Environment: "preprod"}, "jiffy-wordpress-preprod.apps.example.org"},
		// Le principal est celui qui porte main = 1, quel que soit son nom
		// (04-modele-donnees.md:383) : « preprod » principal donne l'adresse nue.
		{"le principal s'appelle preprod", proposalCase{Base: base, Service: "wiki", Project: "wiki", Environment: "preprod", Main: true}, "wiki.apps.example.org"},
		// Une production non principale n'est pas le principal.
		{"production non principale", proposalCase{Base: base, Service: "wiki", Project: "wiki", Environment: "production"}, "wiki-production.apps.example.org"},
		{"un domaine nu sert de base", proposalCase{Base: "example.org", Service: "wiki", Project: "wiki", Environment: "production", Main: true}, "wiki.example.org"},
	}
	for _, c := range cases {
		// Pas de t.Run : un saut dans un sous-test laisserait le test vert.
		got, ok := proposeAddressForTest(t, c.in)
		if !ok || got != c.want {
			t.Errorf("%s : %+v : %q (%v), attendu %q", c.name, c.in, got, ok, c.want)
		}
	}
}

// Sans domaine de base la machine ne propose rien : l'écran passe à « Joignable
// sur le port … » (06-interface.md:343, R-ADR-7).
func TestR_D5_6_WithoutABaseDomainThereIsNoProposal(t *testing.T) {
	if got, ok := proposeAddressForTest(t, proposalCase{Service: "wiki", Project: "wiki", Environment: "production", Main: true}); ok || got != "" {
		t.Errorf("proposition sans domaine de base : %q (%v)", got, ok)
	}
}

// Un service non rangé n'a ni projet ni environnement (R-OBJ-3) : il est
// proposé comme le principal. Point ouvert 7 de PREP-T07-06 ; le test prend la
// proposition.
func TestR_D5_6_AnUnplacedServiceIsProposedItsOwnName(t *testing.T) {
	got, ok := proposeAddressForTest(t, proposalCase{Base: "apps.example.org", Service: "wiki"})
	if !ok || got != "wiki.apps.example.org" {
		t.Errorf("service non rangé : %q (%v)", got, ok)
	}
}

// Invariant de forme : tout hôte proposé est un nom d'hôte valide, même quand
// la somme des parties dépasse un label de 63 caractères. Le code choisit
// (coupe, refus) ; il ne rend jamais un nom que le DNS refuse (point ouvert 8).
func TestR_D5_6_AProposedHostIsAlwaysAValidHostname(t *testing.T) {
	long := "a123456789a123456789a123456789"
	for _, in := range []proposalCase{
		{Base: "apps.example.org", Service: long, Project: long, Environment: "preprod"},
		{Base: "apps.example.org", Service: long + "b", Project: "jiffy", Environment: "production", Main: true},
		{Base: "apps.example.org", Service: "wiki", Project: "wiki", Environment: "preprod"},
	} {
		if got, ok := proposeAddressForTest(t, in); ok && !machine.IsHostname(got) {
			t.Errorf("%+v : %q n'est pas un nom d'hôte", in, got)
		}
	}
}

// La proposition est une proposition : elle n'écrit rien et ne juge pas la
// concurrence (« address.host_taken » est T07-05, R-D5-16). Appelée deux fois,
// elle rend la même chose.
func TestR_D5_6_TheProposalIsPureAndStable(t *testing.T) {
	in := proposalCase{Base: "apps.example.org", Service: "wiki", Project: "wiki", Environment: "preprod"}
	first, _ := proposeAddressForTest(t, in)
	second, _ := proposeAddressForTest(t, in)
	if first != second {
		t.Errorf("deux appels, deux réponses : %q, %q", first, second)
	}
}
