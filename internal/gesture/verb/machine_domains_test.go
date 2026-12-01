package verb

import "testing"

// T07-06 : les deux verbes du domaine de base et du nom public (D5 §6,
// « Verbes »). Niveau 1, cible machine, chacun l'inverse de lui-même (il
// rejoue l'ancienne valeur), ouverts aux jetons : poser un domaine de base ne
// change rien sur une machine, il se défait par le même geste.
const (
	setBaseDomain = "machine.base_domain.set"
	setPublicName = "machine.public_name.set"
)

func TestR_D5_23_TheBaseDomainVerbIsLevelOneOnAMachineAndReversesItself(t *testing.T) {
	assertDomainVerb(t, setBaseDomain, "base_domain")
}

func TestR_D5_22_ThePublicNameVerbIsLevelOneOnAMachineAndReversesItself(t *testing.T) {
	assertDomainVerb(t, setPublicName, "public_name")
}

func assertDomainVerb(t *testing.T, id, field string) {
	t.Helper()
	found, ok := Default.Lookup(id)
	if !ok {
		t.Fatalf("%s n'est pas au registre", id)
	}
	if found.Level != 1 || !found.Token || found.AsksConfirmation() {
		t.Errorf("%s : niveau %d, jeton %v ; attendu le niveau 1, ouvert aux jetons", id, found.Level, found.Token)
	}
	if found.Target != TargetMachine || found.TargetField != "" {
		t.Errorf("%s : cible %q (champ %q), attendu la machine nommée par {id}", id, found.Target, found.TargetField)
	}
	if found.Reverse != id {
		t.Errorf("%s : inverse %q, attendu lui-même avec l'ancienne valeur", id, found.Reverse)
	}
	if len(found.Body) != 1 || found.Body[0] != field {
		t.Errorf("%s : corps %v, attendu seulement %q", id, found.Body, field)
	}
	if found.Bounded {
		t.Errorf("%s est borné : le niveau 1 vaut pour toute valeur, elle se défait", id)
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
