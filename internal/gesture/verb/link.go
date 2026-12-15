package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// DeclareLink et RemoveLink : le lien se déclare, et se retire (inverses).
const (
	DeclareLink = "link.declare"
	RemoveLink  = "link.remove"
)

// Les liens « dépend de » (C1, R-OBJ-8) : un service partagé vit dans son
// projet, les autres le montrent par un lien, jamais par un second
// rangement. Un lien ne fait rien sur une machine : niveau 1, l'un défait
// l'autre. Les deux visent le service qui dépend : celui du champ
// from_service_id pour la déclaration, celui de l'extrémité from du lien
// pour le retrait (ThroughLink). Un jeton peut donc déclarer un lien vers
// un service hors de sa portée, jamais depuis un service hors de sa portée.
func init() {
	Default.MustRegister(Verb{
		ID: DeclareLink, Route: "POST /api/directory/links", Params: []string{},
		Body:   []string{"from_service_id", "from_unit_id", "to_service_id", "to_unit_id", "port"},
		Target: TargetService, TargetField: "from_service_id",
		Label: "api_token.verb_link_declare", Summary: "api_token.verb_link_declare_text", Reverse: RemoveLink,
		Level: 1, Token: true, Audit: audit.LinkCreate,
	})
	Default.MustRegister(Verb{
		ID: RemoveLink, Route: "DELETE /api/directory/links/{id}", Params: []string{"id"}, Body: []string{},
		Target: TargetService, ThroughLink: true,
		Label: "api_token.verb_link_remove", Summary: "api_token.verb_link_remove_text", Reverse: DeclareLink,
		Level: 1, Token: true, Audit: audit.LinkDelete,
	})
}
