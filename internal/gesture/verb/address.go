package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Les adresses d'un service (D5, R-D5-16) : un hôte et un chemin, écrits en
// base seule ; la route du proxy vient avec T07-07. L'ajout est de niveau 2
// pour un jeton tant que la machine n'a pas de domaine de base (T07-06 l'ouvre
// au niveau 1 sous ce domaine) ; le retrait, de niveau 1, se défait par
// l'ajout. L'hôte de l'interface et celui d'un autre service sont refusés à
// tous, avant le niveau : aucune demande n'est déposée pour un refus.
func init() {
	Default.MustRegister(Verb{
		ID: AddServiceAddress, Route: "POST /api/directory/services/{id}/addresses", Params: []string{"id"},
		Body: []string{"host", "path"}, Target: TargetService,
		Label: "api_token.verb_service_address_add", Summary: "api_token.verb_service_address_add_text",
		Reverse: "service.address.remove",
		Level:   1, Token: true, Bounded: true, Audit: audit.ServiceAddressAdd,
	})
	Default.MustRegister(Verb{
		ID: "service.address.remove", Route: "DELETE /api/directory/services/{id}/addresses/{address}", Params: []string{"id", "address"},
		Body: []string{}, Target: TargetService,
		Label: "api_token.verb_service_address_remove", Summary: "api_token.verb_service_address_remove_text", Reverse: AddServiceAddress,
		Level: 1, Token: true, Audit: audit.ServiceAddressRemove,
	})
	// La public_url héritée d'un service que la liste « à traiter » cite : la
	// personne connectée l'efface, ou la reprend en adresse quand elle se lit
	// (ARB-84). Niveau 3 : il efface une valeur que rien ne garde, aucun jeton.
	Default.MustRegister(Verb{
		ID: "service.public_url.settle", Route: "POST /api/directory/services/{id}/actions/settle-public-url", Params: []string{"id"},
		Body: []string{}, Target: TargetService,
		Label: "api_token.verb_service_public_url_settle", Summary: "api_token.verb_service_public_url_settle_text",
		Level: 3, Reason: "api_token.verb_service_public_url_settle_reason", Audit: audit.ServicePublicURLSettle,
	})
}
