package verb

import (
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La déclaration d'un service, créée ou remplacée entière, sans être
// déployée. Elle est bornée (R-A4-13, R-D1-15) : le serveur calcule le
// niveau de chaque requête d'un jeton par directory.Classify, liste blanche
// que ce paquet ne peut pas lire ; une création, ou tout ce qui change ce que
// le service exécute (un fichier déclaré, ajouté, changé ou retiré, compris),
// dépose une demande. Une image d'un registre local est
// refusée à tout jeton (R-D1-16). Son inverse est lui-même, avec la
// déclaration d'avant ; celui d'une création, service.discard, vient avec
// D6. Un service qui tient la porte (« socle », proxy, SSO) n'est visé par
// aucun jeton (R-A4-14).
func init() {
	Default.MustRegister(Verb{
		ID: DeclareService, Route: "POST /api/directory/services", Params: []string{},
		Body: []string{
			"machine_id", "name", "title", "nature", "category", "origin", "compose_project", "public_url",
			"provides", "units", "environment_id", "secret_variables",
		},
		Target: TargetEnvironment, TargetField: "environment_id",
		Label: "api_token.verb_service_declare", Summary: "api_token.verb_service_declare_text", Reverse: DeclareService,
		Level: 1, Token: true, Bounded: true, Audit: audit.ServiceCreate,
		Also: []Form{{
			Route: "PUT /api/directory/services/{id}", Params: []string{"id"}, Target: TargetService, Audit: audit.ServiceUpdate,
		}},
	})
}

// Le rangement (C1). service.move range un service ailleurs : un
// environnement qui existe (environment_id), le principal d'un projet créé du
// même geste (project_name), ou nulle part ; il n'écrit que dans la base
// (R-C1-4) et se défait par lui-même. Il se juge au départ et à l'arrivée
// (Into) : un jeton limité par environnement juge l'arrivée sur ses
// environnements, un jeton limité aux machines est refusé (QA-26). Un projet neuf n'est dans aucune portée : project.create est
// refusé à tout jeton limité, et son inverse est project.delete, à
// confirmer : ses services observés deviennent non rangés, ce qu'aucun geste
// ne rend à l'identique.
func init() {
	Default.MustRegister(Verb{
		ID: MoveService, Route: "POST /api/directory/services/{id}/actions/move", Params: []string{"id"},
		Body: []string{"environment_id", "project_name"}, Target: TargetService, Into: TargetEnvironment,
		Label: "api_token.verb_service_move", Summary: "api_token.verb_service_move_text", Reverse: MoveService,
		Level: 1, Token: true, Audit: audit.ServiceMove,
	})
	Default.MustRegister(Verb{
		ID: CreateProject, Route: "POST /api/directory/projects", Params: []string{},
		Body: []string{"name", "title", "environment", "publication"}, Target: TargetNone,
		Label: "api_token.verb_project_create", Summary: "api_token.verb_project_create_text", Reverse: DeleteProject,
		Level: 1, Token: true, Audit: audit.ProjectCreate,
	})
	Default.MustRegister(Verb{
		ID: UpdateProject, Route: "PUT /api/directory/projects/{id}", Params: []string{"id"},
		Body: []string{"name", "title", "environment", "publication"}, Target: TargetProject,
		Label: "api_token.verb_project_update", Summary: "api_token.verb_project_update_text", Reverse: UpdateProject,
		Level: 1, Token: true, Audit: audit.ProjectUpdate,
	})
	Default.MustRegister(Verb{
		ID: DeleteProject, Route: "DELETE /api/directory/projects/{id}", Params: []string{"id"},
		Body: []string{}, Target: TargetProject,
		Label: "api_token.verb_project_delete", Summary: "api_token.verb_project_delete_text",
		Level: 2, Token: true, Erases: true, Audit: audit.ProjectDelete,
	})
}

// Les environnements d'un projet (C2). environment.create ajoute un
// environnement vide, jamais le principal, que seul project.create pose ; son
// inverse, environment.delete, est à confirmer : ses déclarations partent
// avec lui et le recréer ne les rend pas (R-A4-4). Il ne se retire que tant
// qu'aucun de ses services n'a quitté « declared » (R-C2-10), et jamais le
// principal (R-C1-1). Un jeton limité par environnement les juge sur ses
// environnements (R-A4-5) ; un environnement n'est porté par aucune machine,
// un jeton limité aux seules machines est refusé (QA-26).
func init() {
	Default.MustRegister(Verb{
		ID: CreateEnvironment, Route: "POST /api/directory/projects/{id}/environments", Params: []string{"id"},
		Body: []string{"name"}, Target: TargetProject,
		Label: "api_token.verb_environment_create", Summary: "api_token.verb_environment_create_text", Reverse: DeleteEnvironment,
		Level: 1, Token: true, Audit: audit.EnvironmentCreate,
	})
	// La copie ne fait entrer aucune image, commande, fichier ni dossier que la
	// source ne déclare déjà et ne part vers aucune machine : niveau 1 (R-C2-11).
	// Elle ne vise jamais un environnement du socle, ni un qui contient un
	// service qui fournit le proxy ou le SSO (R-A4-14). Un jeton limité par
	// environnement est jugé sur la source (R-A4-5) et ne gagne rien sur la
	// copie ; un jeton limité aux seules machines est refusé (QA-26) : même
	// porte qu'environment.delete.
	Default.MustRegister(Verb{
		ID: CopyEnvironment, Route: "POST /api/environments/{id}/actions/copy", Params: []string{"id"},
		Body: []string{"name", "machine_id", "plan_hash"}, Target: TargetEnvironment,
		Label: "api_token.verb_environment_copy", Summary: "api_token.verb_environment_copy_text", Reverse: DeleteEnvironment,
		Level: 1, Token: true, Audit: audit.EnvironmentCopy,
	})
	Default.MustRegister(Verb{
		ID: DeleteEnvironment, Route: "DELETE /api/environments/{id}", Params: []string{"id"},
		Body: []string{}, Target: TargetEnvironment,
		Label: "api_token.verb_environment_delete", Summary: "api_token.verb_environment_delete_text",
		Level: 2, Token: true, Erases: true, Audit: audit.EnvironmentDelete,
	})
}

// La prise en main d'un service lancé à la main (D1 §3, T06-14). Ouvrir la
// page fait lire à l'agent les noms du .env (docker.env_names, sous le droit
// de docker.deploy, ARB-77 P1) : un geste, pas une lecture de l'écran, qui
// n'écrit rien et se défait par lui-même. « Confirmer » range le service
// (comme service.move, jugé au départ et à l'arrivée), le prend en main et
// prépare son dossier sans rien lancer ; « Rendre la main » le défait tant
// qu'il n'a pas démarré, et n'écrit que dans la base.
func init() {
	Default.MustRegister(Verb{
		ID: ProposeAdoption, Route: "POST /api/directory/services/{id}/actions/propose-adoption", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_adopt_propose", Summary: "api_token.verb_service_adopt_propose_text", Reverse: ProposeAdoption,
		Level: 1, Token: true, Order: agentwire.KindDockerEnvNames, Right: agentpolicy.CapabilityDockerDeploy, Audit: audit.ActionOrder,
	})
	Default.MustRegister(Verb{
		ID: AdoptService, Route: "POST /api/directory/services/{id}/actions/adopt", Params: []string{"id"},
		Body: []string{"environment_id", "project_name"}, Target: TargetService, Into: TargetEnvironment,
		Label: "api_token.verb_service_adopt", Summary: "api_token.verb_service_adopt_text", Reverse: UnadoptService,
		Level: 1, Token: true, Order: agentwire.KindDockerDeploy, Right: agentpolicy.CapabilityDockerDeploy, Audit: audit.ServiceManage,
	})
	Default.MustRegister(Verb{
		ID: UnadoptService, Route: "POST /api/directory/services/{id}/actions/unadopt", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_unadopt", Summary: "api_token.verb_service_unadopt_text", Reverse: AdoptService,
		Level: 1, Token: true, Audit: audit.ServiceUnadopt,
	})
}

// Le nom d'une version (D2, R-D2-12). service.release.label renomme la
// version d'un service visée par son rang, jamais par son nom : deux versions
// peuvent le porter. Il n'écrit que dans la base et se défait par lui-même,
// avec l'ancien nom. Fermé aux jetons jusqu'à ce qu'un nom écrit par un jeton
// sorte marqué comme texte de tiers (R-GESTE-7, D8) : niveau 1 à l'écran.
func init() {
	Default.MustRegister(Verb{
		ID: "service.release.label", Route: "PUT /api/directory/services/{id}/releases/{number}/label",
		Params: []string{"id", "number"}, Body: []string{"label"}, Target: TargetService,
		Label: "api_token.verb_service_release_label", Summary: "api_token.verb_service_release_label_text",
		Reverse: "service.release.label", Level: 1, Audit: audit.ServiceReleaseLabel,
	})
}

// Les gestes sur un service déployé (R-VIE-6). Arrêter et relancer se
// défont l'un l'autre ; retirer garde les données mais pas les conteneurs :
// un jeton dépose une demande. Purger efface le dossier du service puis sa
// déclaration (R-D1-8) : niveau 3, interface seulement.
func init() {
	Default.MustRegister(Verb{
		ID: StopService, Route: "POST /api/directory/services/{id}/actions/stop", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_stop", Summary: "api_token.verb_service_stop_text", Reverse: StartService,
		Level: 1, Token: true, Order: agentwire.KindDockerStop, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	Default.MustRegister(Verb{
		ID: StartService, Route: "POST /api/directory/services/{id}/actions/start", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_start", Summary: "api_token.verb_service_start_text", Reverse: StopService,
		Level: 1, Token: true, Order: agentwire.KindDockerStart, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	// Revenir à une version (D2, R-D2-3) : redéployer l'instantané d'une
	// ancienne version, visée par son seul rang. Il se défait en redéployant
	// (service.deploy, D2 : les deux se nomment l'un l'autre). Borné comme service.declare (R-D2-13, R-GESTE-5) :
	// le serveur compare la version visée à l'active (deploy.RevertChangesOf)
	// à chaque requête d'un jeton ; au-delà des versions et empreintes
	// d'images, une demande. Niveau 1 à l'écran.
	Default.MustRegister(Verb{
		ID: RevertService, Route: "POST /api/directory/services/{id}/actions/revert", Params: []string{"id"}, Body: []string{"number"},
		Target: TargetService, Label: "api_token.verb_service_revert", Summary: "api_token.verb_service_revert_text", Reverse: DeployService,
		Level: 1, Token: true, Bounded: true, Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	// Déployer (D8, R-D8-1) : la déclaration telle quelle, ou après avoir changé
	// la version et l'empreinte d'unités déjà déclarées (units). Un jeton envoie
	// toujours l'empreinte (R-D8-3) et jamais une image ni une commande
	// (R-D8-12). label nomme la version (R-D8-10). Le premier déploiement
	// envoie docker.deploy, les suivants docker.update ; le registre nomme le
	// genre d'un redéploiement, le plus courant. Il se défait par
	// service.revert.
	Default.MustRegister(Verb{
		ID: DeployService, Route: "POST /api/directory/services/{id}/actions/deploy", Params: []string{"id"}, Body: []string{"units", "label"},
		Target: TargetService, Label: "api_token.verb_service_deploy", Summary: "api_token.verb_service_deploy_text", Reverse: RevertService,
		Level: 1, Token: true, VersionsOnly: true, Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	// Revenir aussi aux données d'avant (R-VIE-10, R-D2-14) : le service
	// s'arrête, l'état présent est gardé, la dernière sauvegarde d'avant le
	// déploiement qui a remplacé la version revient par-dessus, puis la version
	// repart. Tout ce qui a été écrit depuis est perdu : niveau 3, interface
	// seule, en tapant le nom du service. Verbe à part, sur sa route : sa
	// fermeture aux jetons se lit ici (ARB-79).
	Default.MustRegister(Verb{
		ID: "service.revert_with_data", Route: "POST /api/directory/services/{id}/actions/revert-with-data", Params: []string{"id"}, Body: []string{"number", "name"},
		Target: TargetService, Label: "api_token.verb_service_revert_with_data", Summary: "api_token.verb_service_revert_with_data_text",
		Level: 3, Reason: "api_token.verb_service_revert_with_data_reason",
		Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	// Garder une version qui attend une décision (R-VIE-4, R-A4-12) : elle
	// devient l'active ; rien ne part, elle tourne déjà. Un agent IA ne
	// tranche pas seul entre garder une migration ratée et la défaire : un
	// jeton dépose une demande. Pas d'inverse : revenir est l'autre choix.
	Default.MustRegister(Verb{
		ID: "service.keep", Route: "POST /api/directory/services/{id}/actions/keep", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_keep", Summary: "api_token.verb_service_keep_text",
		Level: 2, Token: true, Audit: audit.ServiceKeep,
	})
	Default.MustRegister(Verb{
		ID: "service.remove", Route: "POST /api/directory/services/{id}/actions/remove", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_remove", Summary: "api_token.verb_service_remove_text",
		Level: 2, Token: true, Erases: true, Order: agentwire.KindDockerRemove, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
	})
	Default.MustRegister(Verb{
		ID: "service.purge", Route: "POST /api/directory/services/{id}/actions/purge", Params: []string{"id"}, Body: []string{},
		Target: TargetService, Label: "api_token.verb_service_purge", Summary: "api_token.verb_service_purge_text",
		Level: 3, Reason: "api_token.verb_service_purge_reason",
		Order: agentwire.KindDockerPurge, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ServicePurge,
	})
}
