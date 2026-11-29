package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Le fichier de l'annuaire (R-A4-21) : le juger et l'appliquer sont de niveau
// 3. Un fichier peut tout déclarer, images et commandes comprises : aucun
// jeton ne l'applique, ni n'en demande le plan ; un agent IA déclare par ses
// propres verbes. Le plan ne fait que préparer l'application : il nomme la
// même action, qu'il n'écrit pas.
func init() {
	const reason = "gesture.reason_apply"
	Default.MustRegister(Verb{
		ID: "manifest.plan", Route: "POST /api/manifest/plan", Params: []string{}, Body: []string{"file", "file_name", "prune"},
		Label: "api_token.verb_manifest_plan", Summary: "api_token.verb_manifest_plan_text",
		Level: 3, Reason: reason, Audit: audit.ManifestApply,
	})
	Default.MustRegister(Verb{
		ID: "manifest.apply", Route: "POST /api/manifest/apply", Params: []string{}, Body: []string{"file", "file_name", "prune", "plan_hash"},
		Label: "api_token.verb_manifest_apply", Summary: "api_token.verb_manifest_apply_text",
		Level: 3, Reason: reason, Audit: audit.ManifestApply,
	})
}
