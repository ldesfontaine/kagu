package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// La déclaration d'un service, créée ou remplacée entière, sans être
// déployée. Elle est bornée (R-A4-13) : un jeton n'y change au niveau 1 que
// la version d'une image du même dépôt ; une création, ou tout ce qui change
// ce que le service exécute, dépose une demande. Son inverse est lui-même,
// avec la déclaration d'avant ; celui d'une création, service.discard, vient
// avec D6. Un service qui tient la porte (« socle », proxy, SSO) n'est visé
// par aucun jeton (R-A4-14).
func init() {
	Default.MustRegister(Verb{
		ID: DeclareService, Route: "POST /api/directory/services", Params: []string{},
		Body: []string{
			"machine_id", "name", "title", "nature", "category", "origin", "compose_project", "public_url",
			"provides", "units", "environment_id",
		},
		Target: TargetEnvironment, TargetField: "environment_id",
		Label: "api_token.verb_service_declare", Summary: "api_token.verb_service_declare_text", Reverse: DeclareService,
		Level: 1, Token: true, Bounded: true, Audit: audit.ServiceCreate,
		Also: []Form{{
			Route: "PUT /api/directory/services/{id}", Params: []string{"id"}, Target: TargetService, Audit: audit.ServiceUpdate,
		}},
	})
}
