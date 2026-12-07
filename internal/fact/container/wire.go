package container

import (
	"slices"
	"time"
)

// Report est ce que l'agent met dans son signal, à côté des lectures de la
// machine. Complete dit que Inventory est la liste entière, même vide ;
// NetworksComplete dit la même chose de Networks.
type Report struct {
	Engine           *EngineReport   `json:"engine,omitempty"`
	Complete         bool            `json:"complete,omitempty"`
	Inventory        []Observed      `json:"inventory,omitempty"`
	NetworksComplete bool            `json:"networks_complete,omitempty"`
	Networks         []NetworkReport `json:"networks,omitempty"`
	// VolumesComplete dit que Volumes est la liste entière, même vide. Un
	// agent plus vieux ne l'envoie pas : le serveur garde alors ce qu'il avait.
	VolumesComplete bool           `json:"volumes_complete,omitempty"`
	Volumes         []VolumeReport `json:"volumes,omitempty"`
	Events          []Event        `json:"events,omitempty"`
	Stats           []Stat         `json:"stats,omitempty"`
}

// IsEmpty dit si le signal ne porte rien sur les conteneurs.
func (r Report) IsEmpty() bool {
	return r.Engine == nil && !r.Complete && !r.NetworksComplete && !r.VolumesComplete && len(r.Events) == 0 && len(r.Stats) == 0
}

// HasEnvironment dit si le rapport porte des instances désignées par
// l'environnement d'un conteneur.
func (r Report) HasEnvironment() bool {
	if slices.ContainsFunc(r.Inventory, func(item Observed) bool { return len(item.EnvTargets) > 0 }) {
		return true
	}
	return slices.ContainsFunc(r.Events, func(event Event) bool { return event.Container != nil && len(event.Container.EnvTargets) > 0 })
}

// WithoutEnvironment rend le rapport sans rien de l'environnement : le serveur
// l'applique à un agent qui n'a pas le droit observe.env, parce qu'un agent
// n'est pas une preuve. Le rapport reçu n'est pas modifié.
func (r Report) WithoutEnvironment() Report {
	r.Inventory = slices.Clone(r.Inventory)
	for index := range r.Inventory {
		r.Inventory[index].EnvTargets = nil
	}
	r.Events = slices.Clone(r.Events)
	for index := range r.Events {
		if r.Events[index].Container != nil {
			observed := *r.Events[index].Container
			observed.EnvTargets = nil
			r.Events[index].Container = &observed
		}
	}
	return r
}

// VolumeReport est un volume nommé de la machine tel que l'agent l'a listé.
type VolumeReport struct {
	Name   string   `json:"name"`
	Driver string   `json:"driver"`
	UsedBy []string `json:"used_by,omitempty"`
}

// NetworkReport est un réseau de la machine tel que l'agent l'a listé.
type NetworkReport struct {
	NetworkID string `json:"network_id"`
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	Internal  bool   `json:"internal,omitempty"`
	Group     string `json:"group,omitempty"`
}

type EngineReport struct {
	Present    bool         `json:"present"`
	Reason     EngineReason `json:"reason,omitempty"`
	Version    string       `json:"version,omitempty"`
	APIVersion string       `json:"api_version,omitempty"`
}

// Observed est un conteneur tel que l'agent l'a observé, avant qu'il devienne
// une fiche (Container).
type Observed struct {
	ContainerID string `json:"container_id"`
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Image       string `json:"image"`
	ImageID     string `json:"image_id,omitempty"`
	// Ce que Compose pose en labels : le nom du service, le dossier et le
	// fichier du projet.
	ComposeService string `json:"compose_service,omitempty"`
	ComposeDir     string `json:"compose_dir,omitempty"`
	ComposeFile    string `json:"compose_file,omitempty"`
	State          State  `json:"state"`
	ExitCode       int    `json:"exit_code"`
	// Tué par le noyau faute de mémoire ; un agent plus vieux ne le dit pas.
	OOMKilled    bool   `json:"oom_killed,omitempty"`
	Health       Health `json:"health,omitempty"`
	RestartCount int    `json:"restart_count"`
	Ports        []Port `json:"ports,omitempty"`
	NetworkMode  string `json:"network_mode,omitempty"`
	Privileged   bool   `json:"privileged,omitempty"`
	// Ce que la prise en main lit (R-MODE-5) : chaque montage, sa source sur
	// la machine et son chemin dans le conteneur ; les capacités ajoutées et
	// les périphériques de l'hôte ; une image construite sur la machine (sans
	// empreinte tirée). Absents chez un agent plus vieux.
	Mounts         []Mount      `json:"mounts,omitempty"`
	CapAdd         []string     `json:"cap_add,omitempty"`
	Devices        []string     `json:"devices,omitempty"`
	ImageBuiltHere bool         `json:"image_built_here,omitempty"`
	Networks       []Attachment `json:"networks,omitempty"`
	DependsOn      []Dependency `json:"depends_on,omitempty"`
	// Les instances que l'environnement du conteneur désigne ; absent sans le
	// droit observe.env, et le serveur le retire d'un agent qui ne l'a pas.
	EnvTargets []EnvTarget `json:"env_targets,omitempty"`
	// Les labels <préfixe>.* du conteneur, préfixe retiré : aucun autre label
	// ne quitte la machine. Absent chez un agent plus vieux ; un serveur plus
	// vieux l'ignore (décodeur du signal tolérant).
	Labels     map[string]string `json:"labels,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	StartedAt  *time.Time        `json:"started_at,omitempty"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
}

// Mount est un montage d'un conteneur : un volume nommé (MountVolume, Name
// porte son nom) ou un chemin de l'hôte (MountBind). Source est le chemin
// sur la machine, Destination celui dans le conteneur. Nature dit, pour un
// MountBind, si la source est un dossier ou un fichier (relevée par l'agent,
// sans lire le contenu) ; vide quand l'agent n'a pas pu la lire, ou chez un
// agent plus vieux.
type Mount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Nature      string `json:"nature,omitempty"`
}

// Les montages que le relevé garde : ceux qui portent des données. Un tmpfs
// n'en porte pas.
const (
	MountBind   = "bind"
	MountVolume = "volume"
)

// La nature de la source d'un MountBind. Tout ce qui n'est pas un dossier
// (fichier, lien, socket) est un fichier : rien ne s'y copie comme un dossier.
const (
	MountDir  = "dir"
	MountFile = "file"
)

// Event est un événement Docker traduit par l'agent : l'action, l'état et
// la santé qu'elle implique (vides si elle n'en change pas), et le
// conteneur réinspecté, absent quand il est détruit. Replayed marque ce
// qui a attendu une reconnexion : écrit, mais pas de quoi alerter.
type Event struct {
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	ContainerID string    `json:"container_id"`
	State       State     `json:"state,omitempty"`
	Health      Health    `json:"health,omitempty"`
	ExitCode    *int      `json:"exit_code,omitempty"`
	// Tué en SIGKILL sans arrêt demandé juste avant ; un agent plus vieux
	// ne le dit pas, et 137 reste alors un arrêt propre.
	Killed bool `json:"killed,omitempty"`
	// Un arrêt a été demandé juste avant (signal d'arrêt, docker stop) : quel
	// que soit le code de sortie, ce n'est pas un plantage. Un agent plus
	// vieux ne le dit pas, et le code décide seul.
	StopRequested bool      `json:"stop_requested,omitempty"`
	Replayed      bool      `json:"replayed,omitempty"`
	Snippet       string    `json:"snippet,omitempty"`
	Container     *Observed `json:"container,omitempty"`
}

// ActionDestroy est la seule action qui ferme une fiche. Les actions de
// réseau ne changent ni l'état ni la santé : elles portent le conteneur
// réinspecté, avec ses réseaux du moment.
const (
	ActionDestroy           = "destroy"
	ActionNetworkConnect    = "network_connect"
	ActionNetworkDisconnect = "network_disconnect"
)

type Stat struct {
	ContainerID string    `json:"container_id"`
	SampledAt   time.Time `json:"sampled_at"`
	CPUPercent  float64   `json:"cpu_percent"`
	MemUsed     int64     `json:"mem_used"`
	MemLimit    int64     `json:"mem_limit"`
}

// Les journaux : le serveur demande, l'agent livre par lots.
type LogRequest struct {
	ID          string `json:"id"`
	ContainerID string `json:"container_id"`
	Tail        int    `json:"tail"`
	Follow      bool   `json:"follow"`
}

type LogLine struct {
	At     time.Time `json:"at"`
	Stream string    `json:"stream"`
	Text   string    `json:"text"`
}

// LogBatch est un lot de lignes ; Done clôt la requête, Error dit pourquoi
// elle n'a pas abouti, par un code que le front traduit.
type LogBatch struct {
	Lines []LogLine `json:"lines"`
	Done  bool      `json:"done,omitempty"`
	Error string    `json:"error,omitempty"`
}

const (
	DefaultLogTail = 100
	MaxLogTail     = 500
	// Un lot part toutes les secondes ou dès qu'il atteint ce nombre.
	MaxLinesPerBatch = 64
	// Une ligne plus longue est coupée par le serveur à la réception : la
	// borne que vise le lecteur de journaux de Docker, côté agent.
	MaxLogLineBytes = 64 << 10
	// Le flux d'une ligne est « stdout » ou « stderr » : rien de plus long.
	maxLogStreamBytes = 16
	// Ce qu'un tirage unique accepte de recevoir en tout avant de couper la
	// demande. Une machine honnête envoie au plus la fin demandée (500 lignes,
	// des centaines d'octets chacune) ; au-delà, c'est une machine qui déborde.
	MaxFetchLogBytes = 4 << 20
	// Combien de suivis une machine sert à la fois ; au-delà, refusé.
	MaxFollowsPerMachine = 4
	// Ce que le serveur attend d'un tirage unique avant de renoncer.
	LogFetchTimeout = 15 * time.Second
)
