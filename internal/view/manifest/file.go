package manifest

import (
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Version du format, celle que l'export écrit. Un format qui change
	// d'une façon incompatible prend le numéro suivant.
	Version = 2
	// VersionOne reste lue (R-C1-9) : projets et services à plat, le service
	// nomme ses projets.
	VersionOne = 1
	// MaxFileBytes borne ce qu'on lit : un annuaire de quelques centaines de
	// services tient dans une fraction de cela. Le corps JSON d'une requête
	// reste sous 1 Mio, échappement compris.
	MaxFileBytes = 256 << 10

	// SecretKept est la seule forme admise d'un secret : la valeur reste
	// celle que le serveur garde, le fichier ne la dit pas.
	SecretKept = "kept"
)

// File est le contenu d'un fichier, dans le vocabulaire du fichier : des
// noms et des références de service, jamais les identifiants internes
// d'une machine. Line vaut 0 pour ce que l'export construit ; la lecture y
// met la ligne de l'entrée, pour que les erreurs la citent.
type File struct {
	// Version est celle que la lecture a trouvée ; l'écriture écrit toujours
	// Version.
	Version  int
	Machines []Machine
	Projects []Project
	// Services : les non rangés en version 2 ; tous en version 1.
	Services   []Service
	Probes     []Probe
	Heartbeats []Heartbeat
	Ignored    []IgnoredKey
}

// Machine est lue, jamais créée ni supprimée : le fichier nomme celles
// auxquelles ses références ont droit.
type Machine struct {
	Name string
	Line int
}

// Project porte ses environnements, le principal en premier : le fichier
// les cite, il ne les crée pas, sauf le principal d'un projet neuf.
type Project struct {
	ID           string
	Name         string
	Title        string
	Environments []Environment
	Line         int
}

// Environment porte les services qui y sont rangés.
type Environment struct {
	ID       string
	Name     string
	Services []Service
	Line     int
}

// Service est le service déclaré. Proposed ne vient que de l'export, qui en
// fait un commentaire : la lecture ne le pose jamais, l'état n'est pas dans le
// fichier.
type Service struct {
	ID      string
	Machine string
	Name    string
	Title   string
	Nature  directory.Nature
	// Vide : la catégorie se déduit de l'image.
	Category       directory.Category
	Origin         directory.Origin
	ComposeProject string
	// PublicURL : lue pour un export d'avant les adresses, jamais écrite
	// (D5) ; une valeur que la base ne garde pas est refusée.
	PublicURL string
	// Addresses : les adresses du service, un nom et un chemin chacune.
	// AddressesGiven dit que le fichier porte la clé, même vide : il dit alors
	// toutes les adresses du service ; sans la clé, elles restent telles quelles.
	Addresses      []Address
	AddressesGiven bool
	Provides       []directory.Capability
	// Projects : les noms des projets du service, en version 1 seulement ;
	// en version 2, l'environnement qui porte le service le range.
	Projects []string
	// Variables : les variables secrètes, leurs noms seulement (D3 §5) ;
	// Source ne s'écrit pas et ne se lit pas.
	Variables []directory.Variable
	// FirstStart : la commande de premier démarrage, une unité du service
	// et ses arguments (R-D2-15).
	FirstStart *agentwire.UnitCommand
	Units      []Unit
	// Proposé par l'export depuis des conteneurs non déclarés, pas encore
	// déclaré.
	Proposed bool
	Line     int
}

// Address est une adresse du fichier : ce que la personne écrit, avant que
// directory.JudgeAddress la mette en forme canonique.
type Address struct {
	Host string
	Path string
	Line int
}

// Unit n'a pas d'identifiant dans le fichier : le modèle n'en écrit pas.
type Unit struct {
	Name          string
	Image         string
	Version       string
	Digest        string
	ContainerName string
	SystemdUnit   string
	Ports         []string
	// DataMounts : nom et chemin de chaque dossier de données ; le fichier
	// ne dit pas le Dir, que l'annuaire fige (frozenDataMounts).
	DataMounts []directory.DataMount
	// Le vocabulaire Compose d'une unité gérée (D1 §5). Health : secondes
	// entières, comme la forme JSON d'agentwire.ComposeHealth.
	Env           map[string]string
	EnvHelp       map[string]string
	Expose        []string
	DependsOn     []string
	Health        *agentwire.ComposeHealth
	Command       []string
	Entrypoint    []string
	MemoryLimitMB int
	// Les fichiers déclarés (D4), contenu compris : le fichier ne dit pas
	// l'empreinte, que l'annuaire pose (Complete). Sous ConfDir, un fichier
	// n'a pas de chemin.
	Files   []directory.FileDefinition
	ConfDir string
	// Les commandes d'avant déploiement, chacune une liste d'arguments
	// (R-D2-6), et l'unité qui migre sa base au démarrage (R-D1-12).
	PreDeploy       [][]string
	MigratesOnStart bool
	// Vide pour un binaire, qui n'a que « watch ».
	Updates container.UpdatePolicy
	Line    int
}

// Probe : Runner vide veut dire la machine Kagu. Service est une référence
// (voir referenceTexts), vide quand la sonde ne vise aucun service.
type Probe struct {
	ID                string
	Name              string
	Runner            string
	Service           string
	Kind              probe.Kind
	Target            string
	Interval          time.Duration
	Timeout           time.Duration
	FailureThreshold  int
	RecoveryThreshold int
	Method            string
	ExpectedStatus    string
	ExpectedBody      string
	FollowRedirects   bool
	TLS               bool
	Line              int
}

// Heartbeat est une tâche. Son jeton n'est pas ici : le fichier écrit
// « secret: kept » et le serveur garde le sien.
type Heartbeat struct {
	ID      string
	Name    string
	Machine string
	Every   time.Duration
	Grace   time.Duration
	Line    int
}

// IgnoredKey désigne un service Compose (« projet/service »), un projet
// Compose ou un conteneur que la machine
// montre sans qu'il y ait rien à déclarer.
type IgnoredKey struct {
	Machine string
	Kind    directory.IgnoreKind
	Value   string
	Line    int
}
