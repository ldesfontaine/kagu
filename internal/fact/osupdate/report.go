package osupdate

// Les bornes d'un rapport : l'agent les applique en lisant, le serveur les
// vérifie en recevant (un pair peut mentir). Les formes d'un nom de paquet et
// d'une version sont celles de internal/kit/shape.
const MaxPackages = 200

// PackageManagerApt est le seul gestionnaire de paquets relevé.
const PackageManagerApt = "apt"

// Reason dit pourquoi apt n'a rien rendu : une liste fermée, jamais le texte
// d'apt.
type Reason string

const (
	// ReasonTimeout : la simulation a dépassé sa borne.
	ReasonTimeout Reason = "timeout"
	// ReasonAptFailed : apt a répondu par une erreur (cache illisible…).
	ReasonAptFailed Reason = "apt_failed"
	// ReasonUnreadable : apt n'a pas pu être lancé, ou sa sortie n'est pas une
	// sortie d'apt.
	ReasonUnreadable Reason = "unreadable"
)

// Package est une mise à jour en attente. From est vide pour un paquet que la
// simulation installerait en plus (une dépendance neuve).
type Package struct {
	Name     string `json:"name"`
	From     string `json:"from,omitempty"`
	To       string `json:"to"`
	Security bool   `json:"security"`
}

// Report est le relevé d'une machine. PackageManager est vide sans apt : rien
// d'autre n'est alors lu. Failed dit que les comptes sont inconnus ; les
// faits du noyau ne dépendent pas d'apt et restent lus.
type Report struct {
	PackageManager  string `json:"package_manager"`
	Failed          bool   `json:"failed,omitempty"`
	Reason          Reason `json:"reason,omitempty"`
	Pending         int    `json:"pending"`
	Security        int    `json:"security"`
	KernelRunning   string `json:"kernel_running,omitempty"`
	KernelInstalled string `json:"kernel_installed,omitempty"`
	RebootHint      bool   `json:"reboot_hint"`
	// Zéro : aucune liste de paquets sur la machine.
	ListsRefreshedAt int64     `json:"lists_refreshed_at"`
	Packages         []Package `json:"packages"`
}

// RebootExpected : un noyau plus récent que celui qui tourne est installé
// (R-E1-4). Le fichier reboot-required n'est qu'un indice de plus.
func (r Report) RebootExpected() bool {
	return r.RebootHint || (r.KernelRunning != "" && r.KernelInstalled != "" && CompareVersions(r.KernelInstalled, r.KernelRunning) > 0)
}
