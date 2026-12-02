package verb

import "testing"

// T07-06 : les deux verbes du domaine de base et du nom public (D5 §6,
// « Verbes »), cible machine, ouverts aux jetons. Le nom public est de niveau 1
// et l'inverse de lui-même (il rejoue l'ancienne valeur). Le domaine de base
// décide sous quels noms un jeton pose une adresse seul (R-D5-16) : niveau 2,
// une personne confirme, sans inverse (ARB-51).
const (
	setBaseDomain = "machine.base_domain.set"
	setPublicName = "machine.public_name.set"
)

func TestR_D5_16_TheBaseDomainVerbAsksAPersonToConfirm(t *testing.T) {
	assertDomainVerb(t, setBaseDomain, "base_domain", 2)
	found, _ := Default.Lookup(setBaseDomain)
	if !found.Token || !found.AsksConfirmation() || found.Reverse != "" {
		t.Errorf("%s : jeton %v, demande %v, inverse %q ; attendu une demande à confirmer, sans inverse", setBaseDomain, found.Token, found.AsksConfirmation(), found.Reverse)
	}
}

func TestR_D5_22_ThePublicNameVerbIsLevelOneOnAMachineAndReversesItself(t *testing.T) {
	assertDomainVerb(t, setPublicName, "public_name", 1)
}

func assertDomainVerb(t *testing.T, id, field string, level int) {
	t.Helper()
	found, ok := Default.Lookup(id)
	if !ok {
		t.Fatalf("%s n'est pas au registre", id)
	}
	if found.Level != level || !found.Token {
		t.Errorf("%s : niveau %d, jeton %v ; attendu le niveau %d, ouvert aux jetons", id, found.Level, found.Token, level)
	}
	if found.Target != TargetMachine || found.TargetField != "" {
		t.Errorf("%s : cible %q (champ %q), attendu la machine nommée par {id}", id, found.Target, found.TargetField)
	}
	if level == 1 && (found.Reverse != id || found.AsksConfirmation()) {
		t.Errorf("%s : inverse %q, attendu lui-même avec l'ancienne valeur", id, found.Reverse)
	}
	if len(found.Body) != 1 || found.Body[0] != field {
		t.Errorf("%s : corps %v, attendu seulement %q", id, found.Body, field)
	}
	if found.Bounded {
		t.Errorf("%s est borné : le niveau vaut pour toute valeur", id)
	}
	if found.Order != "" {
		t.Errorf("%s porte un ordre d'agent (%q) : il n'écrit que dans la base", id, found.Order)
	}
	if found.Audit == "" {
		t.Errorf("%s n'a pas d'action d'audit", id)
	}
	if err := Default.Check(); err != nil {
		t.Errorf("registre : %v", err)
	}
}

// Les deux verbes ont chacun leur route : une route partagée en ferait un
// seul geste (ErrDuplicate), et un jeton qui n'en porte qu'un ne doit pas
// ouvrir l'autre.
func TestR_D5_22_TheTwoVerbsHaveTheirOwnRoute(t *testing.T) {
	base, okBase := Default.Lookup(setBaseDomain)
	public, okPublic := Default.Lookup(setPublicName)
	if !okBase || !okPublic {
		t.Fatalf("registre : %v %v", okBase, okPublic)
	}
	if base.Route == public.Route {
		t.Errorf("une route pour deux verbes : %s", base.Route)
	}
	for _, v := range []Verb{base, public} {
		if _, found := Default.ByRoute(v.Route); !found {
			t.Errorf("%s : la route %q ne retrouve pas son verbe", v.ID, v.Route)
		}
	}
}
