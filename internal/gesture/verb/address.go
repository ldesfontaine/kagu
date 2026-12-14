package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Les adresses d'un service (D5, R-D5-16) : un hôte et un chemin, écrits en
// base seule ; la route du proxy part avec le déploiement (T07-07). L'ajout est de niveau 2
// pour un jeton tant que la machine n'a pas de domaine de base (T07-06 l'ouvre
// au niveau 1 sous ce domaine) ; le retrait, de niveau 1, se défait par
// l'ajout. Tous deux sont bornés : sur un service dont une adresse est protégée
// (R-D5-21), un jeton ne fait que déposer une demande (ARB-ETAPE-T07). L'hôte de l'interface et celui d'un autre service sont refusés à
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
		Level: 1, Token: true, Bounded: true, Audit: audit.ServiceAddressRemove,
	})
	// « Ne pas indexer » d'une adresse (R-D5-20) : niveau 1, il s'inverse
	// lui-même avec l'ancienne valeur, que l'audit garde ; rien d'autre ne
	// change par ce verbe.
	Default.MustRegister(Verb{
		ID: "service.address.update", Route: "PUT /api/directory/services/{id}/addresses/{address}", Params: []string{"id", "address"},
		Body: []string{"noindex"}, Target: TargetService,
		Label: "api_token.verb_service_address_update", Summary: "api_token.verb_service_address_update_text",
		Reverse: "service.address.update",
		Level:   1, Token: true, Audit: audit.ServiceAddressUpdate,
	})
	// Le SSO ou le mot de passe devant une adresse (R-D5-21) : niveau 3, la
	// personne connectée seule ; le mot de passe saisi part dans le secret de
	// l'ordre, jamais en base ni dans l'audit.
	Default.MustRegister(Verb{
		ID: "service.address.protect", Route: "PUT /api/directory/services/{id}/addresses/{address}/protection", Params: []string{"id", "address"},
		Body: []string{"sso", "basic_user", "password"}, Target: TargetService,
		Label: "api_token.verb_service_address_protect", Summary: "api_token.verb_service_address_protect_text",
		Level: 3, Reason: "api_token.verb_service_address_protect_reason", Audit: audit.ServiceAddressProtect,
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
