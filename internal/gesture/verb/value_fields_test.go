package verb

import (
	"slices"
	"strings"
	"testing"
)

// Aucun agent IA ne pose une valeur (R-SEC-4, R-D3-4) ; aucun verbe n'a donc
// de champ pour elle, une demande à confirmer non plus (son corps est celui
// du verbe). Les noms se comparent sans la casse : encoding/json lit
// « Variables » dans le champ variables.
var valueFields = []string{"variables", "env", "value"}

// Les champs au nom réservé qui ne portent pas de valeur, déclarés avec leur
// raison. Écart à trancher par Lucas : le ticket T06-27 dit « aucun verbe » ;
// les retirer défait T06-24 (un jeton dit qu'une variable manque, R-SEC-4) ou
// renomme deux routes hors du ticket. Chaque raison est tenue par un test :
// TestR_SEC_1_TheServerKnowsOnlyTheNames (internal/edge/server) pour la
// première, TestR_SEC_4_TheValueOfARightIsClosedToTokens pour la seconde.
var valueFieldExceptions = map[string]string{
	"service.declare:variables": "les noms des variables secrètes d'une déclaration, leur naissance et leur aide : jamais une valeur (R-D3-6, directory.DeclaredVariables)",
	"right.request:value":       "l'argument du droit demandé (un chemin, un vmid) ; niveau 3, fermé aux jetons",
}

// valueFieldsOf rend les champs du corps du verbe qui porteraient une valeur.
func valueFieldsOf(v Verb) []string {
	var found []string
	for _, field := range v.Body {
		for _, reserved := range valueFields {
			if strings.EqualFold(field, reserved) && valueFieldExceptions[v.ID+":"+field] == "" {
				found = append(found, field)
			}
		}
	}
	return found
}

// R-SEC-4 : aucun verbe du registre, quel que soit son niveau, ne déclare un
// champ de valeur.
func TestR_SEC_4_NoVerbHasAFieldForAValue(t *testing.T) {
	verbs := Default.All()
	if len(verbs) == 0 {
		t.Fatal("empty registry")
	}
	for _, v := range verbs {
		if found := valueFieldsOf(v); len(found) > 0 {
			t.Errorf("%s (level %d) declares %v in its body", v.ID, v.Level, found)
		}
	}
}

// La garde mord : un verbe à champ de valeur, même dans une autre casse, est
// vu.
func TestR_SEC_4_TheGuardSeesAValueField(t *testing.T) {
	for _, field := range []string{"variables", "Variables", "ENV", "value"} {
		v := valid()
		v.Body = []string{"label", field}
		if len(valueFieldsOf(v)) != 1 {
			t.Errorf("%q is not seen", field)
		}
	}
	v := valid()
	v.Body = []string{"label", "environment_id", "units", "env_help"}
	if found := valueFieldsOf(v); len(found) != 0 {
		t.Errorf("fields that carry no value are seen: %v", found)
	}
}

// Une exception déclarée vise un champ qui existe : elle ne survit pas à son
// verbe.
func TestR_SEC_4_EveryExceptionIsStillADeclaredField(t *testing.T) {
	for key := range valueFieldExceptions {
		id, field, _ := strings.Cut(key, ":")
		v, found := Default.Lookup(id)
		if !found || !slices.Contains(v.Body, field) {
			t.Errorf("exception %s: no such field in the registry", key)
		}
	}
}

// L'exception de right.request tient sa raison : le verbe reste fermé aux
// jetons, au niveau 3.
func TestR_SEC_4_TheValueOfARightIsClosedToTokens(t *testing.T) {
	v, found := Default.Lookup("right.request")
	if !found {
		t.Fatal("right.request is not registered")
	}
	if v.Token || v.Level < 3 {
		t.Errorf("right.request: token %v, level %d; its value field is excepted only while closed to tokens", v.Token, v.Level)
	}
}
