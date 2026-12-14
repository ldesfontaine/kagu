package directory

import (
	"errors"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Nature dit si le service est ce que l'on déploie pour ses utilisateurs ou
// ce qui sert les autres services.
type Nature string

const (
	NatureApplication Nature = "application"
	NatureInfra       Nature = "infra"
)

func Natures() []Nature {
	return []Nature{NatureApplication, NatureInfra}
}

// Origin dit comment le service tourne, donc comment on le retrouvera dans
// ce que la machine montre : un projet Compose, un conteneur seul, un
// binaire sous systemd. « deployed » (déployé depuis l'application) est réservé à
// l'étape qui saura le faire : il est refusé d'ici là.
type Origin string

const (
	OriginCompose   Origin = "compose"
	OriginContainer Origin = "container"
	OriginBinary    Origin = "binary"
)

func Origins() []Origin {
	return []Origin{OriginCompose, OriginContainer, OriginBinary}
}

// Mode dit qui écrit le Compose d'un service (R-D1-1) : personne
// (observed, on le regarde), le serveur (managed), l'opérateur (free). Seuls
// managed et free ont un dossier à eux sur la machine.
type Mode string

const (
	ModeObserved Mode = "observed"
	ModeManaged  Mode = "managed"
	ModeFree     Mode = "free"
)

// Life est où en est un service géré ou libre (D1 §5) ; un service observé
// reste declared, son état se lit dans ses conteneurs.
type Life string

const (
	LifeDeclared         Life = "declared"
	LifeRunning          Life = "running"
	LifeRolledBack       Life = "rolled_back"
	LifeFailed           Life = "failed"
	LifeAwaitingDecision Life = "awaiting_decision"
	LifeStopped          Life = "stopped"
	LifeRemoved          Life = "removed"
)

// UnitKind est le genre d'une unité ; il se déduit de l'origine du service.
type UnitKind string

const (
	UnitContainer UnitKind = "container"
	UnitBinary    UnitKind = "binary"
)

// Capability est ce qu'un service d'infrastructure fournit aux autres.
type Capability string

const (
	CapabilitySSO          Capability = "sso"
	CapabilityProxy        Capability = "proxy"
	CapabilityTLS          Capability = "tls"
	CapabilityBackupTarget Capability = "backup-target"
)

func Capabilities() []Capability {
	return []Capability{CapabilitySSO, CapabilityProxy, CapabilityTLS, CapabilityBackupTarget}
}

// DeclaredBy dit qui a écrit la déclaration : l'opérateur (la découverte
// automatique, plus tard).
type DeclaredBy string

const ByOperator DeclaredBy = "operator"

func Provenances() []DeclaredBy {
	return []DeclaredBy{ByOperator}
}

const (
	ServicePrefix     = "svc_"
	UnitPrefix        = "unit_"
	ProjectPrefix     = "prj_"
	EnvironmentPrefix = "env_"
	FilePrefix        = "file_"

	// MainEnvironmentName : le nom du principal quand personne n'en a tapé
	// d'autre (R-C1-1).
	MainEnvironmentName = "production"
	// BaseProjectName : le projet de ce qui tient la porte, le proxy et le
	// SSO (R-C1-6). Un projet ordinaire, sans drapeau.
	BaseProjectName = "socle"

	MaxTitleLength     = 80
	MaxPublicURLLength = 2048
	MaxImageLength     = 512
	MaxUnits           = 32
	MaxPorts           = 64
)

var (
	ErrNotFound = errors.New("declared service not found")

	ErrNameInvalid           = refusal.Invalid("directory.name_invalid", "declared service name must be a short name: lowercase letters, digits and dashes, starting and ending with a letter or a digit, 21 characters at most")
	ErrTitleInvalid          = refusal.Invalid("directory.title_invalid", "declared service title must be at most 80 characters")
	ErrNatureInvalid         = refusal.Invalid("directory.nature_invalid", "declared service nature must be application or infra")
	ErrCategoryInvalid       = refusal.Invalid("directory.category_invalid", "declared service category must be web, sso, database, security, monitoring, application, files or tools, or empty")
	ErrOriginInvalid         = refusal.Invalid("directory.origin_invalid", "declared service origin must be compose, container or binary")
	ErrComposeProjectInvalid = refusal.Invalid("directory.compose_project_invalid", "compose project is required for a compose service, and only for it")
	ErrProvidesInvalid       = refusal.Invalid("directory.provides_invalid", "a service can only provide sso, proxy, tls or backup-target")
	ErrProvidesNeedInfra     = refusal.Invalid("directory.provides_need_infra", "only an infrastructure service provides a capability")
	ErrUnitsInvalid          = refusal.Invalid("directory.units_invalid", "a service has from 1 to 32 units")
	ErrUnitNameInvalid       = refusal.Invalid("directory.unit_name_invalid", "unit name is not valid")
	ErrUnitNameTaken         = refusal.Invalid("directory.unit_name_taken", "unit name already used in this service")
	ErrImageInvalid          = refusal.Invalid("directory.image_invalid", "unit image must be a reference without tag or digest, and only for a container")
	ErrVersionInvalid        = refusal.Invalid("directory.version_invalid", "unit version is not a valid tag")
	ErrVersionLatest         = refusal.Invalid("directory.version_latest", "unit version cannot be latest")
	ErrDigestInvalid         = refusal.Invalid("directory.digest_invalid", "unit digest must be sha256 followed by 64 hexadecimal digits, and only for an image")
	ErrContainerNameInvalid  = refusal.Invalid("directory.container_name_invalid", "container name is required for a container service, and only for it")
	ErrSystemdUnitInvalid    = refusal.Invalid("directory.systemd_unit_invalid", "systemd unit is required for a binary service, and only for it")
	ErrUnitKeyDuplicate      = refusal.Invalid("directory.unit_key_duplicate", "two units of the service declare the same container name or systemd unit")
	ErrPortsInvalid          = refusal.Invalid("directory.ports_invalid", "unit ports must be port, host:port or 127.0.0.1:host:port, with an optional /tcp or /udp")
	ErrDataPathInvalid       = refusal.Invalid("directory.data_path_invalid", "unit data path must be a clean absolute path inside the container, never /, and only for a container")
	ErrEnvInvalid            = refusal.Invalid("directory.env_invalid", "unit env holds at most 64 variables, each a name and a value of 256 bytes at most, without line break or $ other than ${address} and ${proxy_subnet}, and only for a container")
	ErrEnvHelpInvalid        = refusal.Invalid("directory.env_help_invalid", "unit env help must be a one-line text of 200 characters at most, without control character, for a name of the same unit env")
	ErrExposeInvalid         = refusal.Invalid("directory.expose_invalid", "unit expose must be ports without host, with an optional /tcp or /udp, and only for a container")
	ErrDependsOnInvalid      = refusal.Invalid("directory.depends_on_invalid", "unit depends_on must name other units of the service, each once, and only for a container")
	ErrVariablesInvalid      = refusal.Invalid("directory.variables_invalid", "a service holds at most 64 secret variables, each named like an env key, once, typed or generated by password, hex or base64url over 16 to 128 characters, with at most 4 aliases and a one-line help of 200 characters")
	// R-D3-6 : Compose ferait gagner l'une des deux valeurs en silence.
	ErrVariableNameClash = refusal.Invalid("directory.variable_name_clash", "a name is both a unit env key and a secret variable or alias: a value lives in one place")
	ErrHealthInvalid     = refusal.Invalid("directory.health_invalid", "unit health must be a CMD test with an interval of 5 to 300 s, a timeout of 1 to 60 s, 1 to 20 retries and a start period of 0 to 600 s, and only for a container")
	// R-D1-16 : une image d'un registre de la machine ou de son réseau ne se
	// déclare que par une personne qui le confirme ; jamais par un jeton.
	ErrRegistryLocal    = refusal.Invalid("directory.registry_local", "an image of the declaration comes from a registry on this machine or its network: only a person declares it, after confirming")
	ErrDataMountInvalid = refusal.Invalid("directory.data_mount_invalid", "a unit has at most 8 data folders, each named with lowercase letters, digits, _ and -, once, and only for a container")
	// R-D1-4 : un dossier de données ne tombe jamais sur celui d'une autre
	// unité du service, ni sur le dossier qu'aurait une unité de ce nom.
	ErrDataDirClash       = refusal.Invalid("directory.data_dir_clash", "this data folder would land on the folder of another unit of the service")
	ErrCommandInvalid     = refusal.Invalid("directory.command_invalid", "unit command and entrypoint hold at most 16 arguments of 256 bytes, without line break or $, and only for a container")
	ErrMemoryLimitInvalid = refusal.Invalid("directory.memory_limit_invalid", "unit memory limit must be from 16 MiB to the memory of the machine, 1 TiB at most, and only for a container")
	// R-D4-3 : les fichiers déclarés d'une unité Compose, leurs bornes.
	ErrFileInvalid  = refusal.Invalid("directory.file_invalid", "a declared file has a short name, a clean path inside the container (none under conf_dir), UTF-8 text without nul, once, never on a data folder, and only for a Compose service")
	ErrFileTooLarge = refusal.Invalid("directory.file_too_large", "a declared file holds 64 KiB at most")
	// Une remise à l'instantané relit chaque contenu par son empreinte ; un
	// contenu absent refuse la remise, jamais un fichier vide.
	ErrFileContentMissing = refusal.Conflict("directory.file_content_missing", "a declared file of the version put back has lost its text: the declaration is left as it is")
	// R-D4-7 : une modification part de l'empreinte du contenu qu'elle a lu ;
	// la déclaration en a un autre depuis.
	ErrFileChanged  = refusal.Conflict("directory.file_changed", "a declared file changed since the edit read it: read it again before saving")
	ErrFilesTooMany = refusal.Invalid("directory.files_too_many", "a service declares 16 files and 256 KiB at most")
	// R-D4-5 : un fichier ne cite qu'une variable secrète déclarée du service.
	ErrFileRefUnknown = refusal.Invalid("directory.file_ref_unknown", "a declared file cites a name that is not a secret variable of the service")
	ErrConfDirInvalid = refusal.Invalid("directory.conf_dir_invalid", "conf_dir is a clean absolute path inside the container, never /, never on a data folder, and only with declared files")
	// D2 §5, R-D2-15 : les commandes d'un service géré, bornées comme celles
	// que l'agent rejuge (agentwire.IsUnitCommand).
	ErrPreDeployInvalid  = refusal.Invalid("directory.pre_deploy_invalid", "pre_deploy holds 4 commands at most, each 1 to 16 non-empty arguments of 256 bytes at most; pre_deploy and migrates_on_start are only for a Compose service")
	ErrFirstStartInvalid = refusal.Invalid("directory.first_start_invalid", "first_start names a unit of the service and a command of 1 to 16 non-empty arguments of 256 bytes at most, only for a Compose service")
	// R-C1-2, R-D1-9 : un service géré ou libre ne redevient pas non rangé,
	// et ne le devient qu'une fois rangé.
	ErrManagedUnplaced     = refusal.Conflict("directory.managed_unplaced", "a deployed service cannot be left without environment")
	ErrProjectHasManaged   = refusal.Conflict("project.has_managed_services", "project has a deployed service: move it before removing the project")
	ErrNameTaken           = refusal.Conflict("directory.name_taken", "declared service name already used in this environment on this machine, or by a service without environment on this machine")
	ErrComposeServiceTaken = refusal.Conflict("directory.compose_service_taken", "compose service already declared on this machine")
	// Le projet Compose d'un service géré ou libre est à lui seul sur sa
	// machine : un autre qui le déclarerait se rattacherait à ses conteneurs.
	ErrComposeProjectTaken = refusal.Conflict("directory.compose_project_taken", "compose project already used by a service whose folder is on this machine")
	// R-OBJ-7 : deux services gérés ou libres n'ont pas le même dossier sur
	// une machine ; l'index declared_services_folder le tient.
	ErrFolderTaken = refusal.Conflict("directory.folder_taken", "another service already has this folder on this machine")
	// R-OBJ-12 : une édition (PUT, apply, retour à une version) ne change pas
	// la machine d'un service ; « Remplacer par cette machine » seul la change.
	ErrMachineFixed = refusal.Conflict("directory.machine_fixed", "a service does not change machine by an edit: only replacing its machine moves it")
	// R-D1-7, ARB-40 : le dossier d'un projet n'est jamais celui d'un
	// service ; un service d'avant la règle au dossier à un étage du nom du
	// projet ferme ce projet sur sa machine. Le remède : renommer le projet.
	ErrProjectFolderTaken     = refusal.Conflict("directory.project_folder_taken", "a service deployed before folders per project already has the folder of this project on this machine")
	ErrMatchKeyTaken          = refusal.Conflict("directory.match_key_taken", "container name or systemd unit already declared on this machine")
	ErrUnitInvalid            = refusal.Invalid("directory.unit_invalid", "unit does not belong to this service")
	ErrEnvironmentInvalid     = refusal.Invalid("directory.environment_invalid", "environment must exist")
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectNameInvalid     = refusal.Invalid("project.name_invalid", "project name must be a short name: lowercase letters, digits and dashes, starting and ending with a letter or a digit, 24 characters at most")
	ErrEnvironmentNameInvalid = refusal.Invalid("project.environment_name_invalid", "environment name must be lowercase letters and digits, 16 at most, without dash")
	// R-C2-10 : le principal d'un projet ne se retire pas (R-C1-1) ; un autre
	// environnement non plus dès qu'un de ses services a quitté « declared ».
	ErrMainEnvironment       = refusal.Conflict("environment.main_kept", "the main environment of a project is never removed")
	ErrEnvironmentHasStarted = refusal.Conflict("environment.has_started_services", "environment has a service that left declared: remove then purge its services first")
	ErrEnvironmentNameTaken  = refusal.Invalid("environment.name_taken", "environment name already used in this project")
	// R-C2-7 : une copie se refait quand son plan a changé ; un conflit (nom,
	// dossier, projet Compose, adresse) l'arrête avant d'écrire.
	ErrCopyPlanChanged     = refusal.Conflict("environment.copy_plan_changed", "the environment changed since the copy plan was read: read the plan again")
	ErrCopyNotApplicable   = refusal.Conflict("environment.copy_conflict", "a name, a folder, a Compose project or an address of the copy is already taken")
	ErrNothingToCopy       = refusal.Invalid("environment.nothing_to_copy", "the environment has no managed service to copy")
	ErrProjectTitleInvalid = refusal.Invalid("project.title_invalid", "project title must be at most 80 characters")
	ErrProjectNameTaken    = refusal.Invalid("project.name_taken", "project name already used")

	ErrIgnoreInvalid     = refusal.Invalid("directory.ignore_invalid", "ignored key needs an existing machine, a known kind and a value that fits it")
	ErrIgnoredNotFound   = errors.New("ignored key not found")
	ErrContainerNotFound = errors.New("container not found, or already gone")
	ErrContainerDeclared = refusal.Conflict("directory.container_declared", "container already belongs to a declared service")
	// L'opérateur a dit ce conteneur voulu : sa proposition ne se lit ni ne
	// s'accepte tant que la clé est ignorée. Un état, d'où un conflit : la
	// liste se relit.
	ErrContainerIgnored = refusal.Conflict("directory.container_ignored", "container is ignored: stop ignoring it before accepting it")
	// Le conteneur porte un label qui ne vise aucune unité de sa machine :
	// l'accepter créerait une unité que ce label empêcherait de rattacher.
	// Un état que l'opérateur corrige par le label, d'où un conflit.
	ErrContainerLabelled = refusal.Conflict("directory.container_labelled", "container carries a label that targets no unit of its machine")

	ErrUpdatePolicyInvalid = refusal.Invalid("directory.update_policy_invalid", "unit update policy must be watch, hold or ignore, and only watch for a binary")
	ErrUnitNotFound        = errors.New("unit not found")
	// Une unité binaire n'a pas d'image à faire passer à une autre version.
	ErrUnitNotContainer = refusal.Invalid("directory.unit_not_container", "only a container unit changes version through its image")
	// ErrServiceLinked : des sondes ou des composants de statut visent le
	// service. Le refus porte le plan (deletion.RefusedError), avec la liste.
	ErrServiceLinked = refusal.Conflict("directory.service_linked", "declared service is still watched or shown")
	// ErrServiceHasFolder : le service a son dossier sur la machine, que la
	// suppression de la déclaration laisserait sans maître. Retirer puis
	// Purger l'efface (R-D1-8).
	ErrServiceHasFolder = refusal.Conflict("directory.service_has_folder", "declared service has a folder on its machine: remove it, then purge it")
)

// Service est un service tel que l'opérateur l'a déclaré, avec ses unités.
type Service struct {
	ID          string
	MachineID   string
	MachineName string
	Name        string
	Title       string
	Nature      Nature
	// Category : la correction de l'opérateur ; vide, elle se déduit de
	// l'image (ShownCategory).
	Category Category
	Origin   Origin
	// Le projet Compose du service, seulement en origine compose.
	ComposeProject string
	PublicURL      string
	DeclaredBy     DeclaredBy
	Provides       []Capability
	Units          []Unit
	// Variables : les lignes de service_variables, déclarées puis vues sur
	// la machine et non déclarées, par nom.
	Variables []ServiceVariable
	// EnvironmentID : vide, le service n'est rangé nulle part (R-OBJ-3).
	// ProjectID et les deux noms se lisent de l'environnement, ils ne
	// s'écrivent pas.
	EnvironmentID   string
	ProjectID       string
	ProjectName     string
	EnvironmentName string
	// Mode, Life et Folder ne s'écrivent que par la prise en main
	// (Directory.ManageService) et la migration : pas par une déclaration.
	Mode Mode
	Life Life
	// Folder : le dossier relatif à la racine de l'agent, figé à la prise en
	// main (R-OBJ-7) ; vide pour un service observé.
	Folder string
	// La commande de premier démarrage (R-D2-15), nil s'il n'y en a pas ;
	// FirstStartDone : le premier démarrage sain a eu lieu, elle ne part
	// plus. Seule la fin d'un déploiement réussi le pose, jamais une
	// déclaration.
	FirstStart     *agentwire.UnitCommand
	FirstStartDone bool
	// Le projet Compose et le dossier d'avant la prise en main (ARB-77,
	// P10) : l'ancien conteneur s'y rattache tant que le service n'a pas
	// démarré dans son dossier. Vides hors de cet entre-deux.
	FormerComposeProject string
	FormerComposeDir     string
	// ProxySubnet : la /28 du réseau du service avec le proxy (R-D5-15),
	// tirée par le déploiement dans la plage réservée de la machine et gardée
	// ensuite ; vide tant qu'aucune unité ne rejoint ce réseau. Jamais par
	// une déclaration.
	ProxySubnet string
	// Model : le modèle du catalogue d'où le service vient (R-D6-2) ; vide
	// pour un service écrit à la main. Seule l'installation le pose.
	Model     ModelRef
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ModelRef dit d'où vient un service installé : « nextcloud@4 », avec
// l'empreinte du modèle vue à l'installation. Les trois valeurs vont ensemble.
type ModelRef struct {
	Name    string
	Version int
	Digest  string
}

// IsSet : le service vient d'un modèle.
func (m ModelRef) IsSet() bool {
	return m.Name != ""
}

// HasFolder : un service géré ou libre a son dossier sur la machine, et
// l'index declared_services_folder le tient unique (R-OBJ-7).
func (s Service) HasFolder() bool {
	return s.Mode == ModeManaged || s.Mode == ModeFree
}

// IsRemoved : un service géré ou libre dont les conteneurs sont retirés,
// son dossier gardé ; de là, il se redéploie ou se purge (R-D1-8).
func (s Service) IsRemoved() bool {
	return s.HasFolder() && s.Life == LifeRemoved
}

// Unit est une pièce du service : un conteneur ou un binaire. Pour un
// service Compose, son nom est celui du service dans le projet.
type Unit struct {
	ID            string
	ServiceID     string
	Name          string
	Kind          UnitKind
	Image         string
	Version       string
	Digest        string
	ContainerName string
	SystemdUnit   string
	Ports         []string
	// Les dossiers montés au déploiement, chacun avec le Dir figé à son
	// ajout (R-VIE-7).
	DataMounts []DataMount
	Command    []string
	Entrypoint []string
	// En Mio ; 0 : aucune limite.
	MemoryLimitMB int
	// Le vocabulaire Compose d'une unité gérée (D1 §5). Env peut porter
	// ${address} et ${proxy_subnet}, que le rendu remplace.
	Env map[string]string
	// L'aide de chaque réglage de Env qui en a une (D3 §3, R-D3-12).
	EnvHelp   map[string]string
	Expose    []string
	DependsOn []string
	Health    *agentwire.ComposeHealth
	// JoinProxy : l'unité rejoint le réseau de son service avec le proxy ;
	// posé par D5 sur l'unité qui porte une adresse.
	JoinProxy bool
	// Les fichiers déclarés, par position, et le dossier du conteneur où
	// monter conf/<unité> entier ; vide, chaque fichier se monte seul (D4).
	Files   []File
	ConfDir string
	// Ce que l'opérateur veut des mises à jour de l'image ; elle vaut pour
	// tous les conteneurs de l'unité, recréés compris.
	UpdatePolicy container.UpdatePolicy
	// Les commandes d'avant déploiement, chacune une liste d'arguments
	// (R-D2-6) ; MigratesOnStart : l'unité migre sa base au démarrage
	// (R-D1-12). L'un ou l'autre interdit le retour seul (R-D2-5).
	PreDeploy       [][]string
	MigratesOnStart bool
}

// File est un fichier déclaré lu de l'annuaire : sa définition, sa taille en
// octets, les noms qu'il cite (agentwire.FileRefs) et sa place dans l'unité.
type File struct {
	Name     string
	Path     string
	Content  string
	SHA256   string
	Size     int
	Refs     []string
	Position int
}

// FileDefinition est un fichier déclaré (R-D4-1) : un nom sous
// conf/<unité>/, le chemin du conteneur où il se monte seul (vide sous
// ConfDir) et son texte. SHA256 se pose par Complete ; une version ne garde
// que lui (R-D2-1), le contenu vit une fois dans file_contents.
type FileDefinition struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"-"`
	SHA256  string `json:"sha256"`
	// ReadSHA256 : l'empreinte du contenu que l'éditeur a lu (R-D4-7), vide
	// pour un fichier qu'il n'a pas lu (nouveau). Nul, la modification ne
	// juge rien : apply et les jetons ne la portent pas. Jamais gardé.
	ReadSHA256 *string `json:"-"`
}

// DataMount est un dossier de données : son nom, le chemin du conteneur où
// il se monte, et Dir, le dossier sous data/ que l'annuaire a figé à son
// ajout : <unité> pour le premier, <unité>.<nom> ensuite. Le rendu le lit
// et ne le recalcule jamais.
type DataMount struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  string `json:"dir"`
}

// DataPathMount : le nom du dossier que la migration 072 donne au
// data_path qu'elle recopie.
const DataPathMount = "data"

// Project regroupe des services par ses environnements ; il naît avec son
// principal (R-C1-1). Sa publication, si elle existe, est sa page publique.
type Project struct {
	ID    string
	Name  string
	Title string
	// Environments : le principal d'abord, puis les autres par nom.
	Environments []Environment
	Publication  Publication
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Environment est un état d'un projet (la production, la préproduction) ; un
// service y est rangé, sur sa machine (R-OBJ-2).
type Environment struct {
	ID        string
	ProjectID string
	Name      string
	Main      bool
	// CopiedFrom : l'environnement dont celui-ci est la copie (C2) ; vide
	// pour un environnement ajouté vide.
	CopiedFrom string
	// ServiceIDs : par nom de service, de machine, puis identifiant.
	ServiceIDs []string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Main rend l'environnement principal du projet ; faux s'il n'est pas lu.
func (p Project) Main() (Environment, bool) {
	for _, environment := range p.Environments {
		if environment.Main {
			return environment, true
		}
	}
	return Environment{}, false
}

// ServiceIDs rend les services de tous ses environnements, le principal
// d'abord.
func (p Project) ServiceIDs() []string {
	ids := []string{}
	for _, environment := range p.Environments {
		ids = append(ids, environment.ServiceIDs...)
	}
	return ids
}

// ServiceDefinition est ce que l'opérateur donne pour déclarer un service,
// ou pour remplacer sa définition entière.
type ServiceDefinition struct {
	MachineID      string           `json:"machine_id"`
	Name           string           `json:"name"`
	Title          string           `json:"title"`
	Nature         Nature           `json:"nature"`
	Category       Category         `json:"category"`
	Origin         Origin           `json:"origin"`
	ComposeProject string           `json:"compose_project"`
	Provides       []Capability     `json:"provides"`
	Units          []UnitDefinition `json:"units"`
	// EnvironmentID : vide, le service n'est rangé nulle part.
	EnvironmentID string `json:"environment_id"`
	// Variables : les variables secrètes, leurs noms seulement (D3 §5).
	// Absentes, l'instantané d'une version reste celui d'avant T06-24.
	Variables []Variable `json:"variables,omitempty"`
	// FirstStart : une unité, une commande en liste (R-D2-15).
	FirstStart *agentwire.UnitCommand `json:"first_start,omitempty"`
}

// UnitDefinition décrit une unité. Un ID vide est une unité nouvelle ; à
// l'édition, un ID gardé garde l'unité, et celles qui manquent sont
// supprimées. Les noms JSON sont ceux du corps de l'API : une version
// (deploy.SnapshotOf) fige la déclaration sous cette forme.
type UnitDefinition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind est déduit de l'origine par Complete : l'opérateur ne le dit pas.
	Kind          UnitKind `json:"kind"`
	Image         string   `json:"image"`
	Version       string   `json:"version"`
	Digest        string   `json:"digest"`
	ContainerName string   `json:"container_name"`
	SystemdUnit   string   `json:"systemd_unit"`
	Ports         []string `json:"ports"`
	// Le Dir d'un dossier n'est pas lu : l'annuaire le pose.
	DataMounts    []DataMount              `json:"data_mounts"`
	Command       []string                 `json:"command"`
	Entrypoint    []string                 `json:"entrypoint"`
	MemoryLimitMB int                      `json:"memory_limit_mb"`
	Env           map[string]string        `json:"env"`
	EnvHelp       map[string]string        `json:"env_help,omitempty"`
	Expose        []string                 `json:"expose"`
	DependsOn     []string                 `json:"depends_on"`
	Health        *agentwire.ComposeHealth `json:"health"`
	JoinProxy     bool                     `json:"join_proxy"`
	Files         []FileDefinition         `json:"files,omitempty"`
	ConfDir       string                   `json:"conf_dir,omitempty"`
	// Vide : Complete la pose à watch.
	UpdatePolicy    container.UpdatePolicy `json:"update_policy"`
	PreDeploy       [][]string             `json:"pre_deploy,omitempty"`
	MigratesOnStart bool                   `json:"migrates_on_start,omitempty"`
}

// ProjectDefinition est ce que l'opérateur règle d'un projet, sa publication
// comprise. Le fichier de l'annuaire ne la porte pas : il reprend celle que
// le projet a déjà. Environment est le nom du principal, lu à la création
// seulement : vide, « production ».
type ProjectDefinition struct {
	Name        string
	Title       string
	Environment string
	Publication PublicationDefinition
}

// Filter restreint la liste des services ; un champ vide ne restreint pas.
// Unplaced ne garde que les services rangés nulle part.
type Filter struct {
	MachineID     string
	ProjectID     string
	EnvironmentID string
	Unplaced      bool
}

// LinkedObject est un objet qui vise un service déclaré : une sonde ou un
// composant de statut.
type LinkedObject struct {
	ID   string
	Name string
}

// Links dit ce qui vise un service déclaré. Tant qu'il n'est pas vide, le
// service ne se supprime pas.
type Links struct {
	Probes     []LinkedObject
	Components []LinkedObject
}

// RefuseServiceDeletion rend le refus de supprimer un service que le plan
// retient, nil sinon : sondes et composants donnent le même refus. Le dossier
// est lu en premier dans le plan : sa clé passe avant les autres.
func RefuseServiceDeletion(plan deletion.Plan) error {
	return deletion.Refuse(plan, map[deletion.Kind]error{
		deletion.KindFolders:    ErrServiceHasFolder,
		deletion.KindProbes:     ErrServiceLinked,
		deletion.KindComponents: ErrServiceLinked,
	})
}

// RefuseProjectDeletion rend le refus de retirer un projet que le plan
// retient, nil sinon : un service déployé le retient (R-C1-7, R-OBJ-11), un
// service qui, non rangé, porterait le nom d'un autre de sa machine aussi
// (R-C1-3). Le refus porte le plan, avec la liste.
func RefuseProjectDeletion(plan deletion.Plan) error {
	return deletion.Refuse(plan, map[deletion.Kind]error{
		deletion.KindDeployedServices: ErrProjectHasManaged,
		deletion.KindNameClashes:      ErrNameTaken,
	})
}

// RefuseEnvironmentDeletion rend le refus de retirer un environnement que le
// plan retient, nil sinon (R-C2-10) : un service qui a quitté « declared »
// d'abord ; puis une sonde ou un composant de statut qui vise un service qui
// partirait (R-D1-8) ; un service observé qui, non rangé, porterait le nom
// d'un autre de sa machine (R-C1-3). Le refus porte le plan, avec la liste.
func RefuseEnvironmentDeletion(plan deletion.Plan) error {
	return deletion.Refuse(plan, map[deletion.Kind]error{
		deletion.KindStartedServices: ErrEnvironmentHasStarted,
		deletion.KindProbes:          ErrServiceLinked,
		deletion.KindComponents:      ErrServiceLinked,
		deletion.KindNameClashes:     ErrNameTaken,
	})
}

// NewID tire un identifiant du serveur : le préfixe de l'objet, puis
// 16 hexadécimaux. Jamais un identifiant Docker.
func NewID(prefix string) (string, error) {
	id, err := ident.New()
	if err != nil {
		return "", err
	}
	return prefix + id, nil
}

// unitKindOf : un binaire sous systemd est une unité binaire, tout le reste
// tourne en conteneur.
func unitKindOf(origin Origin) UnitKind {
	if origin == OriginBinary {
		return UnitBinary
	}
	return UnitContainer
}
