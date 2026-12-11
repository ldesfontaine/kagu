package agentwire

import (
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/secretdraw"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// DockerDeployRevision : le numéro unique de docker.deploy et de docker.update.
// @2 : le dossier à part du projet (QA-33, ARB-40) ; @3 : `files` (T06-31,
// ARB-97) ; @4 : `prepare` (T06-14, ARB-77), annoncé seul par docker.deploy ;
// @5 : `pre_deploy`, `migrates_on_start`, `first_start`, et le filet sur
// docker.deploy (T06-20, ARB-104) ; @6 : `addresses` et `route` (T07-07) ;
// @7 : `proxy_subnet` (T07-08) ; @8 : `env_change` et le secret `{"set": …}`
// à la place du .env entier (T06-25) ; @9 : `noindex`, `sso`, `basic_user`
// d'une adresse, `passwords_sent` et les mots de passe du secret (T07-09).
// docker.update n'a jamais eu @4. Un agent qui annonce moins ne reçoit aucun
// déploiement, commande ou non.
const DockerDeployRevision = 9

// MinFreeDiskBytes est la place libre sous la racine des services en dessous de
// laquelle l'agent n'écrit rien (disk_full) : une image qui se tire et se
// décompresse prend de la place. Le serveur la lit aussi, pour bloquer avant
// ce que l'agent refuserait (R-D6-9).
const MinFreeDiskBytes = 2 << 30

// AnnouncesCurrentDockerOrders dit si l'agent a annoncé docker.deploy et
// docker.update à DockerDeployRevision.
func AnnouncesCurrentDockerOrders(announced machine.OrderKinds) bool {
	return announced.Announces(string(KindDockerDeploy), DockerDeployRevision) &&
		announced.Announces(string(KindDockerUpdate), DockerDeployRevision)
}

// DockerParams sont les paramètres de docker.deploy et de docker.update.
// L'ordre porte le projet Compose et, à part, le dossier relatif à la racine
// (R-D1-7) : l'agent juge chaque étage du dossier sous sa racine, il n'écrit
// jamais ailleurs. Le compose.yml est celui que le serveur a généré de
// l'annuaire ; l'agent le rejuge (CheckCompose) puis l'écrit tel quel.
type DockerParams struct {
	ServiceID string `json:"service_id"`
	Project   string `json:"project"`
	// Folder : <projet>/<service>-<environnement> pour un service neuf, le
	// projet Compose seul pour un service déployé avant (R-OBJ-7).
	Folder  string `json:"folder"`
	Compose string `json:"compose"`
	// Les dossiers de données, sous data/ : l'agent crée data/<dir> pour
	// chacun ; CheckCompose vérifie que ce sont ceux du fichier.
	DataDirs []string `json:"data_dirs,omitempty"`
	// Les fichiers déclarés, que l'agent écrit sous conf/<unité>/ ;
	// CheckCompose vérifie que ce sont ceux que le fichier monte.
	Files []OrderFile `json:"files,omitempty"`
	// Les noms que l'ordre pose dans l'.env de la machine ; les valeurs sont
	// dans le secret (DockerSecret), jamais ici : le run et le journal les
	// gardent 90 jours. Absent : l'.env de la machine reste tel quel.
	EnvChange *EnvChange `json:"env_change,omitempty"`
	// Vrai sur le docker.deploy de « Confirmer » (prise en main, D1 §3) :
	// l'agent écrit le dossier, y pose son témoin, et ne lance rien. Faux,
	// absent : l'ordre d'aujourd'hui, aux mêmes octets.
	Prepare bool `json:"prepare,omitempty"`
	// Sur docker.update qui a une version d'avant : l'agent juge la santé du
	// service et revient seul à la version d'avant si elle ne vient pas. Sur
	// docker.deploy, seulement avec FirstStart : la santé se juge, sans
	// version d'avant où revenir. Absent : rien ne juge la santé.
	Rollback *ServiceRollback `json:"rollback,omitempty"`
	// Les commandes d'avant, dans l'ordre des unités puis de chaque unité,
	// lancées avant up dans le conteneur de la nouvelle image (R-D2-6) ; les
	// unités qui migrent leur base au démarrage (R-D1-12) ; la commande de
	// premier démarrage, tant qu'elle n'a pas réussi (R-D2-15). Un agent qui
	// ne les connaît pas refuse l'ordre (StrictDecode) : il ne reviendrait
	// pas seul sur une base migrée sans le savoir.
	PreDeploy       []UnitCommand `json:"pre_deploy,omitempty"`
	MigratesOnStart []string      `json:"migrates_on_start,omitempty"`
	FirstStart      *UnitCommand  `json:"first_start,omitempty"`
	// Les adresses routed du service, et la route que le serveur en a
	// rendue (RenderRoute) : l'agent la rend à nouveau, compare les octets
	// (CheckOrderRoute) et l'écrit après la santé bonne (R-D5-4, R-D5-5).
	// Absentes : la route du service est retirée après la santé.
	Addresses []RouteAddress `json:"addresses,omitempty"`
	Route     string         `json:"route,omitempty"`
	// Vrai quand des mots de passe d'adresse partent dans le secret de
	// l'ordre (R-D5-21) : l'agent n'en écrit que l'empreinte, dans le
	// fichier d'utilisateurs du service (UsersFileName). Absent : le
	// fichier qui est là reste, pour les utilisateurs que l'ordre garde.
	PasswordsSent bool `json:"passwords_sent,omitempty"`
	// La /28 du réseau du service avec le proxy, tirée par le serveur
	// (R-D5-15) : l'agent crée ProxyNetworkOf(ServiceID), interne, sur elle,
	// avant up. Présente si et seulement si une unité rejoint ce réseau
	// (CheckOrderProxySubnet).
	ProxySubnet string `json:"proxy_subnet,omitempty"`
}

// ServiceRollback règle le filet d'une montée de version, en secondes.
// L'agent rejuge les bornes : un serveur compromis ne le fait pas attendre
// des heures ni juger sain un service à peine lancé.
type ServiceRollback struct {
	HealthWindowSeconds int `json:"health_window_seconds"`
	StableSeconds       int `json:"stable_seconds"`
}

// Les bornes et les défauts du filet (décisions du 06/11/2026) : cinq minutes
// pour devenir sain, deux minutes de marche sans redémarrage quand le
// conteneur n'a pas de HEALTHCHECK.
const (
	MinHealthWindowSeconds     = 2 * 60
	MaxHealthWindowSeconds     = 30 * 60
	DefaultHealthWindowSeconds = 5 * 60
	MinStableSeconds           = 60
	MaxStableSeconds           = 10 * 60
	DefaultStableSeconds       = 2 * 60
)

// DefaultServiceRollback est le filet que le serveur pose tant que la
// politique n'est pas réglable.
func DefaultServiceRollback() ServiceRollback {
	return ServiceRollback{HealthWindowSeconds: DefaultHealthWindowSeconds, StableSeconds: DefaultStableSeconds}
}

// IsValid : la fenêtre et la stabilité dans leurs bornes, la stabilité
// tenant dans la fenêtre.
func (r ServiceRollback) IsValid() bool {
	return r.HealthWindowSeconds >= MinHealthWindowSeconds && r.HealthWindowSeconds <= MaxHealthWindowSeconds &&
		r.StableSeconds >= MinStableSeconds && r.StableSeconds <= MaxStableSeconds &&
		r.StableSeconds < r.HealthWindowSeconds
}

// DockerEnvNamesParams sont les paramètres de docker.env_names : le
// conteneur, rien d'autre. L'agent relit lui-même chez Docker le dossier de
// son Compose et le juge (S-2) ; l'ordre ne nomme aucun chemin.
type DockerEnvNamesParams struct {
	ContainerID string `json:"container_id"`
}

// IsContainerID : l'identifiant complet d'un conteneur, 64 caractères
// hexadécimaux.
func IsContainerID(id string) bool {
	return shape.Hex64(id)
}

// DockerRollbackParams sont les paramètres de docker.rollback : le projet,
// rien d'autre. L'agent remet la version d'avant qu'il a lui-même gardée ;
// l'ordre ne nomme ni image ni fichier.
type DockerRollbackParams struct {
	Project string `json:"project"`
}

// ServiceParams sont les paramètres de docker.stop, docker.start,
// docker.remove et docker.purge : le service, son projet Compose et son
// dossier (R-D1-7), rien d'autre. Ni fichier, ni option de Compose : l'agent
// choisit seul ses arguments.
type ServiceParams struct {
	ServiceID string `json:"service_id"`
	Project   string `json:"project"`
	Folder    string `json:"folder"`
}

// EnvChange dit quelles variables l'ordre pose dans l'.env : des noms, sans
// valeur. Les clés du secret sont exactement Set (CheckEnvChange) ; Generate
// ne porte aucune valeur : l'agent tire sur la machine ce qui manque.
type EnvChange struct {
	Set      []string            `json:"set,omitempty"`
	Generate []GeneratedVariable `json:"generate,omitempty"`
}

// Les tireurs d'un secret et leurs bornes : celles du tireur (secretdraw),
// que l'annuaire reprend (directory.Variable).
const (
	GeneratorPassword   = secretdraw.Password
	GeneratorHex        = secretdraw.Hex
	GeneratorBase64URL  = secretdraw.Base64URL
	MinGeneratedLength  = secretdraw.MinLength
	MaxGeneratedLength  = secretdraw.MaxLength
	MaxGeneratedAliases = 4
)

// GeneratedVariable est un secret que l'agent tire sur la machine (R-D3-3) :
// son nom, les alias sous lesquels la même valeur s'écrit (DB_PASSWORD et
// POSTGRES_PASSWORD), le tireur et la longueur en caractères.
type GeneratedVariable struct {
	Name      string   `json:"name"`
	Aliases   []string `json:"aliases,omitempty"`
	Generator string   `json:"generator"`
	Length    int      `json:"length"`
}

// Names rend le nom puis les alias.
func (g GeneratedVariable) Names() []string {
	return append([]string{g.Name}, g.Aliases...)
}

// DockerSecret est le secret de docker.deploy et de docker.update, signé avec
// l'ordre et jamais gardé : la valeur de chaque nom de EnvChange.Set, et les
// mots de passe des adresses par utilisateur (CheckPasswords).
type DockerSecret struct {
	Set       map[string]string `json:"set,omitempty"`
	Passwords []AddressPassword `json:"passwords,omitempty"`
}

// MaxSettableValueBytes borne une valeur saisie : D3 §5.
const MaxSettableValueBytes = 4 << 10

// IsSettableValue : une valeur que l'agent écrit NOM='valeur' dans l'.env :
// du texte UTF-8 de 4 Kio au plus, sans retour à la ligne, sans « ' » (elle
// fermerait le guillemet) ni caractère nul, sans suite finale impaire
// d'antislashs (la dotenv de Compose l'y lit comme échappant le guillemet
// fermant). La seule définition : le serveur refuse à la saisie, l'agent
// rejuge.
func IsSettableValue(value string) bool {
	return len(value) <= MaxSettableValueBytes && IsTextWithoutNul(value) &&
		!strings.ContainsAny(value, "\n\r'") && !endsWithOddBackslashes(value)
}

// endsWithOddBackslashes : un antislash impair devant le guillemet fermant
// l'échappe ; une paire s'annule.
func endsWithOddBackslashes(value string) bool {
	trailing := len(value) - len(strings.TrimRight(value, `\`))
	return trailing%2 == 1
}

// CheckEnvChange juge le changement d'.env d'un ordre avec son secret : un
// changement porte des noms à poser et/ou des secrets à tirer. Les noms posés
// suivent le motif d'une clé d'env, sans doublon ; le secret en a exactement
// les clés, chacune d'une valeur posable. Un changement qui ne pose rien n'a
// pas de secret. Sans changement, pas de secret (R-SEC-2).
func CheckEnvChange(change *EnvChange, secret *DockerSecret) bool {
	if change == nil {
		return secret == nil
	}
	if len(change.Set) == 0 && len(change.Generate) == 0 {
		return false
	}
	if !checkGenerated(change.Generate) {
		return false
	}
	if len(change.Set) == 0 {
		return secret == nil
	}
	if secret == nil || len(change.Set) != len(secret.Set) {
		return false
	}
	seen := map[string]bool{}
	for _, name := range change.Set {
		value, found := secret.Set[name]
		if !found || seen[name] || !IsComposeEnvKey(name) || !IsSettableValue(value) {
			return false
		}
		seen[name] = true
	}
	return true
}

// checkGenerated juge les secrets à tirer : un tireur et une longueur connus,
// quatre alias au plus, et aucun nom (ni alias) deux fois dans l'ordre, sinon
// deux secrets se disputeraient une ligne de l'.env. Un tableau présent et
// vide est refusé.
func checkGenerated(generate []GeneratedVariable) bool {
	if generate != nil && len(generate) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, variable := range generate {
		if !secretdraw.IsGenerator(variable.Generator) || !secretdraw.IsLength(variable.Length) ||
			len(variable.Aliases) > MaxGeneratedAliases {
			return false
		}
		for _, name := range variable.Names() {
			if !IsComposeEnvKey(name) || seen[name] {
				return false
			}
			seen[name] = true
		}
	}
	return true
}

// MaxComposeBytes borne le compose.yml généré : il tient dans un ordre.
// MaxDataDirs borne les dossiers de données d'un ordre : huit par unité, et
// un service n'a pas plus de 32 unités (directory.MaxUnits).
const (
	MaxComposeBytes = 64 << 10
	MaxDataDirs     = MaxComposeUnits * MaxDataMounts
)

// IsComposeProject : un nom de projet Compose. Il ne dit rien du dossier : le
// dossier se juge par IsServiceFolder.
func IsComposeProject(name string) bool {
	return shape.FolderName(name)
}

// FolderSeparator sépare le projet du reste dans le dossier d'un service ;
// le projet Compose le remplace par composeSeparator.
const (
	FolderSeparator  = "/"
	composeSeparator = "_"
	environmentDash  = "-"
)

// ServiceFolder rend le dossier d'un service neuf, relatif à la racine
// (R-D1-7) : <projet>/<service>-<environnement>, toujours ainsi.
func ServiceFolder(project, service, environment string) string {
	return project + FolderSeparator + service + environmentDash + environment
}

// ComposeProjectOf rend le projet Compose qui se déduit d'un dossier : la
// barre remplacée par « _ ». Un dossier à un étage est son propre projet.
func ComposeProjectOf(folder string) string {
	return strings.ReplaceAll(folder, FolderSeparator, composeSeparator)
}

// ProjectFolderOf rend le premier étage d'un dossier à deux étages, le
// dossier du projet ; faux pour un dossier à un étage.
func ProjectFolderOf(folder string) (string, bool) {
	project, _, nested := strings.Cut(folder, FolderSeparator)
	return project, nested
}

// IsServiceFolder juge le dossier d'un ordre : un étage, le projet Compose
// d'un service déployé avant R-D1-7 ; deux, <projet>/<service>-<environnement>,
// chaque nom jugé par R-C1-13 (sans « _ », sans tiret dans l'environnement :
// le dernier tiret sépare le service de l'environnement).
func IsServiceFolder(folder string) bool {
	project, rest, nested := strings.Cut(folder, FolderSeparator)
	if !nested {
		return IsComposeProject(folder)
	}
	cut := strings.LastIndex(rest, environmentDash)
	if cut < 0 {
		return false
	}
	return shape.ProjectName(project) == nil && shape.ServiceName(rest[:cut]) == nil &&
		shape.EnvironmentName(rest[cut+1:]) == nil
}

// IsDataDirName : un nom de dossier sous data/, de la forme d'un nom
// d'unité (<unité> ou <unité>.<nom>).
func IsDataDirName(name string) bool {
	return shape.UnitName(name)
}
