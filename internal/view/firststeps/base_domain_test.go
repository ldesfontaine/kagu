package firststeps

import "testing"

// T07-06 : « Donner un domaine de base » est la deuxième ligne de « Premiers
// pas » (06-interface.md:259 ; écart N-10 de docs/projet/v2/ecarts-dossier.md).
// Le test lit Steps() par le texte de la ligne : le nom de la constante est au
// code. Ce que dit la ligne « faite » est un point ouvert (PREP-T07-06, 9) :
// ce test ne tient que la place et le nom.
func TestR_D5_6_FirstStepsAsksForTheBaseDomainAfterFollowingTheMachine(t *testing.T) {
	steps := Steps()
	if len(steps) < 2 || string(steps[0]) != "followed" || string(steps[1]) != "base_domain" {
		t.Fatalf("lignes %v, attendu followed puis base_domain (« home.step_base_domain »)", steps)
	}
}
