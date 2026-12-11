package verb

import (
	"errors"
	"testing"
)

// R-SEC-4 : aucun verbe du registre, quel que soit son niveau, ne déclare un
// champ de valeur.
func TestR_SEC_4_NoVerbHasAFieldForAValue(t *testing.T) {
	verbs := Default.All()
	if len(verbs) == 0 {
		t.Fatal("empty registry")
	}
	for _, v := range verbs {
		for _, field := range v.Body {
			if IsValueField(field) {
				t.Errorf("%s (level %d) declares %q in its body", v.ID, v.Level, field)
			}
		}
	}
}

// La garde mord : un nom de valeur, même dans une autre casse, est vu.
func TestR_SEC_4_TheGuardSeesAValueField(t *testing.T) {
	for _, field := range []string{"variables", "Variables", "ENV", "value", "VALUE"} {
		if !IsValueField(field) {
			t.Errorf("%q is not seen", field)
		}
	}
	for _, field := range []string{"label", "environment_id", "units", "env_help", ""} {
		if IsValueField(field) {
			t.Errorf("%q carries no value but is seen", field)
		}
	}
}

// Register ferme la porte : un verbe à champ de valeur n'entre pas au
// registre, quelle que soit la casse.
func TestRegister_RefusesAFieldForAValue(t *testing.T) {
	for _, field := range []string{"variables", "Variables", "ENV", "value"} {
		v := valid()
		v.Body = []string{"label", field}
		if err := (&Registry{}).Register(v); !errors.Is(err, ErrValueField) {
			t.Errorf("%q: got %v, want ErrValueField", field, err)
		}
	}
	v := valid()
	v.Body = []string{"label", "env_help"}
	if err := (&Registry{}).Register(v); err != nil {
		t.Errorf("fields that carry no value are refused: %v", err)
	}
}
