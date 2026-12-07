package verb

import "github.com/ldesfontaine/kagu/internal/kit/audit"

// Les verbes du catalogue (D5, D6).
const (
	// InstallCatalog déclare un modèle du catalogue dans un environnement ;
	// borné au modèle du proxy tant que D6 ne l'ouvre pas aux autres.
	InstallCatalog = "catalog.install"
	// ImportCatalog range les modèles d'une archive qu'une personne apporte
	// (R-D6-4) : fermé à tout jeton, un modèle importé fait tourner les images
	// qu'il nomme.
	ImportCatalog = "catalog.import"
	// DiscardService retire la déclaration d'un service qui n'a jamais été
	// déployé : l'inverse d'une installation.
	DiscardService = "service.discard"
)

// « Installer le proxy sur cette machine » : catalog.install déclare le modèle
// du proxy dans un environnement de « socle », sans le déployer. Aucun jeton
// n'a « socle » dans sa portée (R-GESTE-6) : le geste est celui d'une
// personne connectée, fermé à tout jeton, et se défait par service.discard.
// service.discard est la route DELETE de la déclaration, que l'écran appelait
// déjà ; D6 la complète et décide si un jeton la reçoit.
func init() {
	Default.MustRegister(Verb{
		ID: InstallCatalog, Route: "POST /api/catalog/install", Params: []string{},
		Body:   []string{"model", "machine_id", "environment_id"},
		Target: TargetEnvironment, TargetField: "environment_id",
		Label: "api_token.verb_catalog_install", Summary: "api_token.verb_catalog_install_text", Reverse: DiscardService,
		Level: 1, Audit: audit.ServiceInstall,
	})
	// Importer un catalogue est de niveau 3 (A4) : la personne confirme
	// l'archive qu'elle a vue, par son empreinte. Sans objet que le catalogue.
	Default.MustRegister(Verb{
		ID: ImportCatalog, Route: "POST /api/catalog/import", Params: []string{}, Body: []string{"archive", "confirm_hash"},
		Label: "api_token.verb_catalog_import", Summary: "api_token.verb_catalog_import_text",
		Level: 3, Reason: "api_token.verb_catalog_import_reason", Audit: audit.CatalogImport,
	})
	Default.MustRegister(Verb{
		ID: DiscardService, Route: "DELETE /api/directory/services/{id}", Params: []string{"id"},
		Body: []string{}, Target: TargetService,
		Label: "api_token.verb_service_discard", Summary: "api_token.verb_service_discard_text",
		Level: 2, Audit: audit.ServiceDelete,
	})
}
