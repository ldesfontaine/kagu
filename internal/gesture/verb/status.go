package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Le retour d'une page de statut figée aux composants automatiques est de
// niveau 3 : la personne connectée seule, aucun jeton. Le projet se donne par
// ?project=, pas par un paramètre de chemin.
func init() {
	Default.MustRegister(Verb{
		ID: "status.components.reset", Route: "POST /api/status/components/reset", Params: []string{}, Body: []string{},
		Label: "api_token.verb_status_components_reset", Summary: "api_token.verb_status_components_reset_text",
		Level: 3, Reason: "api_token.verb_status_components_reset_reason", Audit: audit.StatusComponentDelete,
	})
}
