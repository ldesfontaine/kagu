package deploy

import (
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les refus d'un déploiement. Les premiers disent ce que le service doit
// porter dans l'annuaire, le reste l'état de la machine et du dossier.
var (
	ErrOriginNotCompose = refusal.Invalid("deploy.origin_not_compose", "only a service of compose origin can be deployed")
	ErrProjectMissing   = refusal.Invalid("deploy.project_missing", "the service has no compose project: it names its folder")
	ErrNoUnits          = refusal.Invalid("deploy.no_units", "the service has no unit to deploy")
	ErrUnitNotContainer = refusal.Invalid("deploy.unit_not_container", "a binary unit is not deployed through Docker")
	// Le dossier d'un service neuf est <projet>/<service>-<environnement>
	// (R-D1-7) : sans projet, il n'en a pas.
	ErrUnplaced        = refusal.Invalid("deploy.unplaced", "the service is in no project: place it in an environment before deploying, its folder depends on it")
	ErrVersionUnpinned = refusal.Invalid("deploy.version_unpinned", "every unit must carry a pinned version")
	// ${address} n'a pas de valeur tant que le service n'a pas d'adresse, et
	// ${proxy_subnet} tant qu'aucune de ses unités ne rejoint son réseau avec
	// le proxy (D5).
	// Le fichier ne s'écrit pas avec un marqueur laissé ou effacé.
	ErrEnvMarkerUnknown = refusal.Conflict("deploy.env_marker_unknown", "a unit env value uses ${address} and the service has no address, or ${proxy_subnet} and no unit of it joins its network with the proxy")
	ErrComposeTooLarge  = refusal.Invalid("deploy.compose_too_large", "the generated compose file is larger than an order carries")
	// Une valeur saisie ou un nom de variable que l'agent ne peut pas écrire
	// dans l'.env (agentwire.CheckEnvChange) ; des valeurs qui ne tiennent pas
	// ensemble dans le secret d'un ordre. Aucun message ne répète une valeur.
	ErrVariableInvalid   = refusal.Invalid("deploy.variable_invalid", "a variable name must be an env key and its value at most 4 KiB of UTF-8 without line break, single quote, null character or an odd number of trailing backslashes")
	ErrVariablesTooLarge = refusal.Invalid("deploy.variables_too_large", "the values to set do not fit in the secret of an order")

	// L'agent n'annonce pas docker.deploy@9 et docker.update@9 (R-B2-13,
	// R-D1-5, ARB-97, ARB-104) : il refuserait l'ordre en lecture stricte
	// (bad_order) après que le dossier s'est figé. Rien n'est envoyé,
	// commande ou non.
	ErrAgentTooOld = refusal.Conflict("deploy.agent_too_old", fmt.Sprintf("the agent of this machine does not announce docker.deploy@%d and docker.update@%d: update the agent before deploying", agentwire.DockerDeployRevision, agentwire.DockerDeployRevision))
	// Docker n'est pas utilisable sur la machine (absent, ou sa socket est
	// fermée à l'agent) : l'agent rapporte la raison, le déploiement la dira.
	ErrDockerUnavailable = refusal.Conflict("deploy.docker_unavailable", "Docker cannot be used by the agent of this machine")
	ErrRightMissing      = refusal.Conflict("deploy.right_missing", "the agent of this machine lacks the right to deploy: grant it on the machine")
	ErrAlreadyDeployed   = refusal.Conflict("deploy.already_deployed", "the service is already deployed: redeploy it")
	// Un conteneur rattaché au service tourne sous un autre projet Compose
	// (R-D1-1, ARB-18) : il tient les ports, ses données changeraient après
	// la copie. Il s'arrête d'abord.
	ErrForeignProjectRunning = refusal.Conflict("deploy.foreign_project_running", "a container of this service runs under another compose project: stop it before the first start")
	// Préparer ne vaut que pour un service pris en main et pas encore démarré.
	ErrPrepareRefused = refusal.Conflict("deploy.prepare_refused", "only a service taken in hand and not yet started has its folder prepared")
	ErrNotDeployed    = refusal.Conflict("deploy.not_deployed", "the service has never been deployed: deploy it first")
	// Les gestes sur un service déployé, hors de la vie qu'ils exigent
	// (lifeGestures).
	ErrNotRunning     = refusal.Conflict("deploy.not_running", "the service is not running: there is nothing to stop")
	ErrNotStopped     = refusal.Conflict("deploy.not_stopped", "the service is not stopped: there is nothing to start")
	ErrAlreadyRemoved = refusal.Conflict("deploy.already_removed", "the service is already removed: redeploy it or purge it")
	ErrNotRemoved     = refusal.Conflict("deploy.not_removed", "a service is purged from the removed state only: remove it first")
	// Un autre geste tient le service (R-D1-6) : l'index de la base le dit à
	// l'écriture du run, rien n'est envoyé.
	ErrServiceBusy = refusal.Conflict("deploy.service_busy", "a gesture is in progress on this service")

	// Passer à une version : la demande n'est pas celle que l'agent propose,
	// ou l'unité garde une empreinte qui appartient à l'ancien tag.
	// Le corps d'un déploiement par jeton (D8) : l'empreinte de chaque unité
	// (R-D8-3), des unités déjà déclarées, et rien d'autre que des versions
	// (R-D8-12).
	ErrDigestRequired  = refusal.Invalid("deploy.digest_required", "a token gives the digest of each unit it changes")
	ErrUnitUnknown     = refusal.Invalid("deploy.unit_unknown", "a unit of the body is not declared in the service")
	ErrBodyNotVersions = refusal.Invalid("deploy.body_versions_only", "the body carries versions and digests by unit, never an image or a command")

	ErrVersionNotOffered = refusal.Conflict("deploy.version_not_offered", "the version is not the newer tag the agent found for this unit")
	ErrUnitPinnedDigest  = refusal.Conflict("deploy.unit_pinned_digest", "the unit pins an image digest and the agent read none for the offered tag")

	// Revenir à une version (R-D2-9, R-D2-3) : seule une ancienne se vise, et
	// chacune de ses images part épinglée à l'empreinte qu'elle a tirée.
	ErrReleaseFailed        = refusal.Conflict("deploy.release_failed", "the release failed or was refused: it never ran, there is nothing to go back to")
	ErrReleaseNotSuperseded = refusal.Conflict("deploy.release_not_superseded", "only a superseded release can be reverted to: this one is running or in progress")
	ErrReleaseUnpinned      = refusal.Conflict("deploy.release_unpinned", "a unit of the release has no image digest: its tag may now name another image")
	// Une variable que la version attend et que l'.env n'a plus (D2 §5) : le
	// nom part avec le refus (MissingVariablesError).
	ErrVariableMissing = refusal.Conflict("deploy.variable_missing", "a required variable has no value in the machine .env and is not drawn: set it first")
	// Garder (R-VIE-4) : seule la dernière version, quand elle attend une
	// décision, se garde.
	ErrNoDecisionAwaits = refusal.Conflict("deploy.no_decision_awaits", "no release of this service awaits a decision: there is nothing to keep")
)

// ReasonAbandoned : une version qui attendait une décision et qu'un nouveau
// déploiement a close (D2 §5). Elle s'écrit sur la version, pas sur un run.
const ReasonAbandoned = "abandoned"

// Plan est ce que l'opérateur lit avant de déployer : où le service ira, ce
// qu'il y aura, et où il en est.
type Plan struct {
	Service     directory.Service
	MachineName string
	// L'hôte de la première adresse du service, la valeur de ${address} ;
	// vide s'il n'a pas d'adresse.
	Address string
	// L'unité que vise cette adresse : l'unité principale, dont l'étiquette
	// nomme une version (MainUnitTag) ; vide sans adresse ou sans cible.
	AddressUnit string
	// La racine que l'agent a dite, le dossier du service relatif à elle
	// (directory.Service.PlannedFolder) et son chemin ; ces deux-là sont vides
	// pour un service non rangé : sans projet, pas de dossier.
	RootDir string
	Folder  string
	Path    string
	// Vrai quand un déploiement a écrit le dossier sur la machine : le geste
	// est alors « redéployer ». Il se lit dans le mode et la vie du service.
	Deployed bool
	// Vrai quand la machine est en ligne : un ordre ne part que par son flux.
	MachineOnline bool
	// Le droit du prochain geste : docker.deploy, puis docker.update. Avec
	// « unavailable », la raison que l'agent a rapportée (agentwire). Le
	// serveur l'affiche sans refuser le geste : le rapport date de
	// l'ouverture du flux, et l'agent refuse, avec la raison, au moment de
	// l'ordre.
	NeededRight string
	Right       agentpolicy.FitState
	RightReason string
	// Le compose.yml que le prochain geste écrira, et les unités dont il
	// monte un dossier de données.
	Compose  string
	DataDirs []string
	// Les autres services déclarés de la machine qui ont le même projet
	// Compose : tant qu'il y en a, aucun geste ne part (directory.ErrProjectShared).
	SharedWith []string
	// Le dernier ordre du service (ServiceKinds), quel que soit son état :
	// une purge en échec y dit sa raison. nil s'il n'y en a jamais eu (ou
	// plus : la purge des runs l'a emporté).
	LastRun *action.Run
	// Vrai quand l'agent annonce docker.deploy et docker.update au numéro
	// courant (agentwire.DockerDeployRevision) : dossier, fichiers, prepare,
	// commandes d'avant. Sans cela, aucun déploiement ne part, préparation
	// comprise (ErrAgentTooOld, ARB-104).
	KnowsDockerOrders bool
	// Vrai quand l'agent sait revenir seul à la version d'avant d'un service :
	// sans cela, la montée de version est refusée.
	CanRollBack bool
	// La version active du service et la dernière, quel que soit son état ;
	// nil sans version (R-D2-8 : jamais lues dans les runs). LatestChange est
	// la montée que porte la dernière (VersionChangeOf), nil si elle n'en est
	// pas une.
	ActiveRelease *Release
	LatestRelease *Release
	LatestChange  *VersionChange
	// La dernière version attend « Garder » ou « Revenir » (DecisionAwaits) :
	// l'active redevient alors la cible du retour, la version qui attend n'en
	// est pas une (CheckRevertTarget, R-VIE-4).
	DecisionAwaits bool
	// Les gestes que la vie du service permet (lifeGestures).
	Gestures []Gesture
	// Les noms des variables saisies, obligatoires, que la machine n'a pas :
	// le déploiement est refusé tant qu'il n'en pose pas la valeur
	// (MissingVariablesOf, la même règle que le refus).
	MissingVariables []string
	// Ce que la sauvegarde d'avant fera (R-SAUV-7, restic.BeforeDeploy) ;
	// zéro sans sauvegarde branchée.
	BackupBefore restic.BeforeDeploy
	// La dernière sauvegarde d'avant, ratée, quand aucun ordre du dossier
	// n'est parti depuis ; nil sinon.
	BackupBeforeFailed *action.Run
}
