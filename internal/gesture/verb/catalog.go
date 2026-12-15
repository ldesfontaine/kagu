package verb

import (
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les verbes du catalogue (D5, D6).
const (
	// InstallCatalog déclare un modèle du catalogue dans un environnement :
	// niveau 1 pour une personne, une demande pour tout jeton (R-D6-11). Le
	// serveur calcule le niveau de chaque requête d'un jeton (Bounded) :
	// jamais le niveau 1.
	InstallCatalog = "catalog.install"
	// ImportCatalog range les modèles d'une archive qu'une personne apporte
	// (R-D6-4) : fermé à tout jeton, un modèle importé fait tourner les images
	// qu'il nomme.
	ImportCatalog = "catalog.import"
	// UpdateServiceModel déploie les images d'une version plus récente du modèle
	// d'un service (R-D6-8) : geste de la personne connectée, fermé aux jetons
	// tant qu'aucune fiche ne l'ouvre ; le chemin d'un jeton pour ces images est
	// service.deploy avec units (D8, T11-11).
	UpdateServiceModel = "service.model.update"
	// DiscardService retire la déclaration d'un service qui n'a jamais été
	// déployé : l'inverse d'une installation.
	DiscardService = "service.discard"
)

// catalog.install déclare un modèle du catalogue, sans le déployer, et se défait
// par service.discard (D6 « Verbes »). Pour une personne, le projet et
// l'environnement se nomment dans le corps : le projet neuf n'a pas encore
// d'identifiant ; environment_id ne sert qu'à « Installer le proxy sur cette
// machine », dans « socle ». Un jeton dépose toujours une demande qui montre
// « Ce que ça ajoute » ; il n'a jamais « socle » dans sa portée (R-GESTE-6).
func init() {
	Default.MustRegister(Verb{
		ID: InstallCatalog, Route: "POST /api/catalog/install", Params: []string{},
		Body:   []string{"model", "model_digest", "machine_id", "environment_id", "project", "environment", "address", "name", "secrets"},
		Target: TargetEnvironment, TargetField: "environment_id",
		Label: "api_token.verb_catalog_install", Summary: "api_token.verb_catalog_install_text", Reverse: DiscardService,
		Level: 1, Token: true, Bounded: true, Audit: audit.ServiceInstall,
	})
	// Importer un catalogue est de niveau 3 (A4) : la personne confirme
	// l'archive qu'elle a vue, par son empreinte. Sans objet que le catalogue.
	Default.MustRegister(Verb{
		ID: ImportCatalog, Route: "POST /api/catalog/import", Params: []string{}, Body: []string{"archive", "confirm_hash"},
		Label: "api_token.verb_catalog_import", Summary: "api_token.verb_catalog_import_text",
		Level: 3, Reason: "api_token.verb_catalog_import_reason", Audit: audit.CatalogImport,
	})
	Default.MustRegister(Verb{
		ID: UpdateServiceModel, Route: "POST /api/directory/services/{id}/actions/update-model", Params: []string{"id"}, Body: []string{"version"},
		Target: TargetService, Label: "api_token.verb_service_model_update", Summary: "api_token.verb_service_model_update_text",
		Level: 3, Reason: "api_token.verb_service_model_update_reason",
		Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	Default.MustRegister(Verb{
		ID: DiscardService, Route: "DELETE /api/directory/services/{id}", Params: []string{"id"},
		Body: []string{}, Target: TargetService,
		Label: "api_token.verb_service_discard", Summary: "api_token.verb_service_discard_text",
		Level: 2, Audit: audit.ServiceDelete,
	})
}
