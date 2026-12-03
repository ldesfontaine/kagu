package verb

import (
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les gestes d'une destination externe (E3) sont de niveau 3 : on y saisit un
// secret (les identifiants du fournisseur), ou l'on y règle ce qui sera
// sauvegardé et ce qui ne le sera plus. Aucun jeton n'y va : un agent IA lit
// l'état des sauvegardes, lance une sauvegarde (restic.backup.run), jamais ne
// crée de destination ni ne la retire. La purge n'a aucun
// verbe : seule la nuit du serveur l'envoie, à la source (Q-T09-06-2).
func init() {
	const reason = "api_token.verb_restic_destination_reason"
	Default.MustRegister(Verb{
		ID: "restic.destination.create", Route: "POST /api/backups/external-destinations", Params: []string{},
		Body:  []string{"name", "endpoint", "bucket", "region", "prefix", "sources"},
		Label: "api_token.verb_restic_destination_create", Summary: "api_token.verb_restic_destination_create_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationCreate,
	})
	// « Tester » envoie à chaque source l'ordre de mettre son dépôt à
	// disposition (restic init puis relecture, avec ses identifiants), puis
	// l'objet témoin et le voisin (restic.external.witness, .neighbour) : il
	// écrit chez le fournisseur un objet sous le dépôt de chaque source.
	Default.MustRegister(Verb{
		ID: "restic.destination.test", Route: "POST /api/backups/external-destinations/{id}/actions/test", Params: []string{"id"}, Body: []string{},
		Label: "api_token.verb_restic_destination_test", Summary: "api_token.verb_restic_destination_test_text",
		Level: 3, Reason: reason, Order: agentwire.KindResticExternalProvision, Right: agentpolicy.CapabilityResticDatabase, Audit: audit.ResticDestinationTest,
	})
	// Une machine de plus, avec SES identifiants (R-E3-14) ; refusée par une
	// destination qui ne sert qu'une machine (R-SAUV-9).
	Default.MustRegister(Verb{
		ID: "restic.destination.source.add", Route: "POST /api/backups/external-destinations/{id}/sources", Params: []string{"id"},
		Body:  []string{"machine_id", "access_key", "secret_key"},
		Label: "api_token.verb_restic_destination_source_add", Summary: "api_token.verb_restic_destination_source_add_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationSourceAdd,
	})
	Default.MustRegister(Verb{
		ID: "restic.destination.delete", Route: "DELETE /api/backups/external-destinations/{id}", Params: []string{"id"}, Body: []string{"confirm_name"},
		Label: "api_token.verb_restic_destination_delete", Summary: "api_token.verb_restic_destination_delete_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationDelete,
	})
	Default.MustRegister(Verb{
		ID: "restic.plan.exclude", Route: "PUT /api/backups/external-destinations/{id}/exclusions/{service}", Params: []string{"id", "service"}, Body: []string{},
		Label: "api_token.verb_restic_plan_exclude", Summary: "api_token.verb_restic_plan_exclude_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationExclude,
	})
	Default.MustRegister(Verb{
		ID: "restic.plan.include", Route: "DELETE /api/backups/external-destinations/{id}/exclusions/{service}", Params: []string{"id", "service"}, Body: []string{},
		Label: "api_token.verb_restic_plan_include", Summary: "api_token.verb_restic_plan_include_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationInclude,
	})
	// La case « base » d'une destination : décochée, la base de Kagu n'y part plus.
	// Un choix de l'opérateur, sans alerte (R-E3-18).
	Default.MustRegister(Verb{
		ID: "restic.destination.database.set", Route: "PUT /api/backups/external-destinations/{id}/database", Params: []string{"id"}, Body: []string{"included"},
		Label: "api_token.verb_restic_destination_database_set", Summary: "api_token.verb_restic_destination_database_set_text",
		Level: 3, Reason: reason, Audit: audit.ResticDestinationDatabase,
	})
	// La case d'un environnement (R-E3-18) : décochée, ses services sortent du
	// plan de chaque destination.
	Default.MustRegister(Verb{
		ID: "environment.backup.set", Route: "PUT /api/environments/{id}/backup", Params: []string{"id"}, Body: []string{"backup"},
		Label: "api_token.verb_environment_backup_set", Summary: "api_token.verb_environment_backup_set_text",
		Level: 3, Reason: reason, Audit: audit.EnvironmentBackupSet,
	})
}
