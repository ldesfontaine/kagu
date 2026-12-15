package verb

import (
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le geste qui retire une machine ne se défait pas : il est offert à un jeton
// au niveau 2. Le jeton dépose une demande, l'opérateur la confirme dans
// l'interface, et seulement alors la route d'opérateur s'exécute.
func init() {
	Default.MustRegister(Verb{
		ID: "machine.delete", Route: "DELETE /api/machines/{id}", Params: []string{"id"}, Body: []string{"keep_history"}, Target: TargetMachine,
		Label: "api_token.verb_machine_delete", Summary: "api_token.verb_machine_delete_text",
		Level: 2, Token: true, Erases: true, Audit: audit.MachineDelete,
	})
}

// Le domaine de base décide sous quels noms un jeton pose une adresse seul
// (R-D5-16) : une personne confirme, niveau 2, sans inverse au registre.
func init() {
	Default.MustRegister(Verb{
		ID: "machine.base_domain.set", Route: "PUT /api/machines/{id}/base-domain", Params: []string{"id"}, Body: []string{"base_domain"}, Target: TargetMachine,
		Label: "api_token.verb_machine_base_domain_set", Summary: "api_token.verb_machine_base_domain_set_text",
		Level: 2, Token: true, Audit: audit.MachineBaseDomain,
	})
}

// Le nom public n'écrit que dans la base : niveau 1, il se défait par
// lui-même avec l'ancienne valeur, que l'audit garde.
func init() {
	Default.MustRegister(Verb{
		ID: "machine.public_name.set", Route: "PUT /api/machines/{id}/public-name", Params: []string{"id"}, Body: []string{"public_name"}, Target: TargetMachine,
		Label: "api_token.verb_machine_public_name_set", Summary: "api_token.verb_machine_public_name_set_text", Reverse: "machine.public_name.set",
		Level: 1, Token: true, Audit: audit.MachinePublicName,
	})
}

// « Remplacer par cette machine » (R-E3-11) passe les services d'une machine
// perdue sur une autre et y restaure leurs données : niveau 3, interface seule,
// en tapant le nom de la machine perdue (R-OBJ-12).
func init() {
	Default.MustRegister(Verb{
		ID: "machine.replace", Route: "POST /api/machines/{id}/actions/replace", Params: []string{"id"}, Body: []string{"by", "name"}, Target: TargetMachine,
		Label: "api_token.verb_machine_replace", Summary: "api_token.verb_machine_replace_text",
		Level: 3, Reason: "api_token.verb_machine_replace_reason",
		Order: agentwire.KindResticRestore, Right: agentpolicy.CapabilityResticRestore, Audit: audit.MachineReplace,
	})
}
