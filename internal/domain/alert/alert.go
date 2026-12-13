package alert

import (
	"errors"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Severity : deux gravités, pas trois. Un ton de plus ne dirait rien de
// plus à qui doit agir.
type Severity string

const (
	SeverityAttention Severity = "attention"
	SeverityDanger    Severity = "danger"
)

// rank ordonne les gravités : une alerte ne s'aggrave que vers le haut.
func rank(severity Severity) int {
	if severity == SeverityDanger {
		return 2
	}
	return 1
}

func Severities() []Severity {
	return []Severity{SeverityAttention, SeverityDanger}
}

func isSeverity(severity Severity) bool {
	return slices.Contains(Severities(), severity)
}

// Kind est le catalogue fermé du premier lot : chaque type a sa source, sa
// condition d'ouverture et sa condition de reprise, écrites dans
// docs/projet/22-fonctionnement.md. La sauvegarde en échec attend les
// sauvegardes.
type Kind string

const (
	KindMachineLost      Kind = "machine_lost"
	KindServiceDown      Kind = "service_down"
	KindServiceUnhealthy Kind = "service_unhealthy"
	KindServiceRestart   Kind = "service_restart"
	KindJobLate          Kind = "job_late"
	KindJobFailed        Kind = "job_failed"
	KindProbeDown        Kind = "probe_down"
	// KindProbePasswordRemoved : la migration a retiré le mot de passe d'une
	// cible de sonde ; la sonde est en pause, à régler à nouveau.
	KindProbePasswordRemoved Kind = "probe_password_removed"
	KindCertExpiring         Kind = "cert_expiring"
	KindCertExpired          Kind = "cert_expired"
	KindCertUntrusted        Kind = "cert_untrusted"
	KindDiskFull             Kind = "disk_full"
	// La moyenne du processeur ou de la mémoire d'une machine dépasse son
	// seuil sur toute la fenêtre réglée.
	KindCPUHigh    Kind = "cpu_high"
	KindMemoryHigh Kind = "memory_high"
	// L'agent d'une machine est revenu à sa version d'avant : la mise à jour
	// n'a pas été confirmée à l'échéance. Danger si la remise en état a échoué.
	KindAgentRolledBack Kind = "agent_rolled_back"
	// La montée de version d'un service n'a pas tenu : l'agent est revenu à la
	// version d'avant. Danger si le retour a échoué aussi.
	KindServiceRolledBack Kind = "service_rolled_back"
	// La supervision des sauvegardes (module Sauvegardes) : aucune réussite
	// depuis trop longtemps, un échec (R-E3-7), test de restauration périmé,
	// source sans plan, cible pleine, cible injoignable.
	KindBackupStale       Kind = "backup_stale"
	KindBackupFailed      Kind = "backup_failed"
	KindRestoreTestStale  Kind = "restore_test_stale"
	KindSourceUnprotected Kind = "source_unprotected"
	KindTargetFull        Kind = "target_full"
	KindTargetUnreachable Kind = "target_unreachable"
	// Le code à six chiffres du compte est suspendu après trop de codes faux
	// d'affilée (R-A2-16) : tout code, le juste aussi, est refusé jusqu'à l'heure dite.
	KindTOTPLocked Kind = "totp_locked"
	// L'horloge de la machine Kagu n'est plus synchronisée depuis
	// ClockUnsyncedDelay : elle dérive, les codes à six chiffres et les
	// agents finiront refusés.
	KindClockUnsynced Kind = "clock_unsynced"
	// Une version de secours a retiré une clé de signature des versions
	// (R-B2-10) : l'opérateur doit savoir laquelle, et quand.
	KindReleaseKeyRetired Kind = "release_key_retired"
	// Un modèle officiel a pris le nom d'un modèle importé (R-D6-4, ARB-103) :
	// les versions importées de ce nom sont écartées, jamais effacées.
	KindCatalogImportSetAside Kind = "catalog_import_set_aside"
	// Un port écoute sans qu'aucun fait l'explique, deux relevés de suite
	// (R-E2-3) ; une clé SSH autorisée n'est pas dans la liste des clés
	// reconnues (R-E2-4). Une alerte par machine chacune.
	KindPortUnexplained Kind = "port_unexplained"
	KindSSHKeyUnknown   Kind = "ssh_key_unknown"
	// Une mise à jour de sécurité, ou un redémarrage, attend depuis
	// osupdate.AlertAfter (R-E1-9). Une alerte par machine chacune.
	KindOSSecurityPending Kind = "os_security_pending"
	KindOSRebootPending   Kind = "os_reboot_pending"
)

// Kinds liste le catalogue, dans l'ordre des écrans.
func Kinds() []Kind {
	return []Kind{
		KindMachineLost, KindServiceDown, KindServiceUnhealthy, KindServiceRestart,
		KindJobLate, KindJobFailed, KindProbeDown, KindProbePasswordRemoved,
		KindCertExpiring, KindCertExpired, KindCertUntrusted, KindDiskFull, KindCPUHigh, KindMemoryHigh, KindAgentRolledBack, KindServiceRolledBack,
		KindBackupStale, KindBackupFailed, KindRestoreTestStale, KindSourceUnprotected, KindTargetFull, KindTargetUnreachable,
		KindTOTPLocked, KindClockUnsynced, KindReleaseKeyRetired, KindCatalogImportSetAside,
		KindPortUnexplained, KindSSHKeyUnknown, KindOSSecurityPending, KindOSRebootPending,
	}
}

func isKind(kind Kind) bool {
	for _, known := range Kinds() {
		if known == kind {
			return true
		}
	}
	return false
}

type Status string

const (
	StatusOpen     Status = "open"
	StatusResolved Status = "resolved"
)

// ObjectKind est le genre de l'objet qu'une alerte concerne. Un volume est
// un point de montage d'une machine ; le certificat n'est pas un objet, il
// est un fait de sa sonde. Le service déclaré n'est pas l'objet d'une
// alerte de conteneur : chaque conteneur a son état, l'alerte dit à quel
// service il appartient (Fact.ServiceID).
type ObjectKind string

const (
	ObjectMachine   ObjectKind = "machine"
	ObjectContainer ObjectKind = "container"
	ObjectHeartbeat ObjectKind = "heartbeat"
	ObjectProbe     ObjectKind = "probe"
	ObjectVolume    ObjectKind = "volume"
	// Une sauvegarde, une source ou une cible de sauvegardes : comme un
	// volume, il ne porte que sa machine (la source, ou la cible).
	ObjectBackup ObjectKind = "backup"
	// Un service déclaré : l'objet de l'alerte d'une montée de version, qui
	// n'appartient à aucun conteneur en particulier.
	ObjectService ObjectKind = "service"
	// Le compte de l'opérateur : l'objet de l'alerte d'un code suspendu. Il
	// n'a pas de clé étrangère, l'alerte ne devient jamais orpheline.
	ObjectAccount ObjectKind = "account"
	// La machine Kagu elle-même : l'objet de l'alerte de son horloge, de celle
	// d'une clé de version retirée et de celle d'un modèle importé écarté. Comme le
	// compte, elle n'a pas de clé étrangère.
	ObjectServer ObjectKind = "server"
)

func ObjectKinds() []ObjectKind {
	return []ObjectKind{ObjectMachine, ObjectContainer, ObjectHeartbeat, ObjectProbe, ObjectVolume, ObjectBackup, ObjectService, ObjectAccount, ObjectServer}
}

func isObjectKind(kind ObjectKind) bool {
	return slices.Contains(ObjectKinds(), kind)
}

// Object désigne ce dont l'alerte parle. Le nom est gardé avec l'alerte :
// un objet supprimé reste lisible dans l'historique.
type Object struct {
	Kind ObjectKind
	ID   string
	Name string
}

// VolumeID dérive l'identifiant d'un volume : la même machine et le même
// point de montage tombent sur la même alerte.
func VolumeID(machineID, mountPoint string) string {
	return machineID + ":" + mountPoint
}

// Details sont les chiffres que le fait porte ; le navigateur et le canal
// en font une phrase dans leur langue. Des valeurs, jamais des pointeurs :
// deux détails se comparent, et un détail inchangé ne réveille personne.
type Details struct {
	// Redémarrages comptés dans la fenêtre.
	Count int `json:"count,omitempty"`
	// Remplissage d'un volume, ou moyenne du processeur ou de la mémoire sur
	// la fenêtre, en pourcentage entier.
	Percent int `json:"percent,omitempty"`
	// La fenêtre de cette moyenne, en minutes ; zéro pour un volume.
	WindowMinutes int `json:"window_minutes,omitempty"`
	// Le point de montage d'un volume.
	MountPoint string `json:"mount_point,omitempty"`
	// Le seuil d'attention en vigueur quand la ressource a été jugée : la
	// phrase cite celui-là, celui qui a fait ouvrir ou tenir l'alerte.
	Threshold int `json:"threshold,omitempty"`
	// Le code de sortie d'un service ou d'une tâche ; 0 vaut « aucun »,
	// une fin à 0 n'alerte jamais.
	ExitCode int `json:"exit_code,omitempty"`
	// Un mot d'une liste fermée : le motif d'échec d'une sonde, ce qui rend
	// un certificat non vérifié (chain, hostname, revoked), oom pour un
	// service tué faute de mémoire, killed pour un service tué sans arrêt
	// demandé.
	Reason string `json:"reason,omitempty"`
	// La cible d'une sonde, ou l'hôte d'un certificat.
	Target string `json:"target,omitempty"`
	// L'échéance d'un certificat.
	NotAfter time.Time `json:"not_after,omitzero"`
	// Depuis quand une machine ne donne plus signe de vie, ou une sauvegarde
	// n'a plus réussi.
	Since time.Time `json:"since,omitzero"`
	// La place libre d'une cible, en octets.
	Bytes int64 `json:"bytes,omitempty"`
	// La version d'avant, celle où un service est revenu (Target est celle
	// qui n'a pas tenu).
	Version string `json:"version,omitempty"`
	// Les dernières lignes de journal des conteneurs en défaut, les valeurs
	// de l'.env masquées par l'agent ; un canal les retire à l'envoi si sa
	// case « joindre les journaux » est éteinte.
	Log []string `json:"log,omitempty"`
	// La fin d'une suspension (le code du compte).
	Until time.Time `json:"until,omitzero"`
	// Le rapport de l'agent est arrivé après l'expiration du run : l'annuaire
	// n'a pas été remis à la version d'avant, l'alerte le dit.
	Late bool `json:"late,omitempty"`
}

func (d Details) Equal(other Details) bool {
	return d.Count == other.Count && d.Percent == other.Percent && d.WindowMinutes == other.WindowMinutes && d.MountPoint == other.MountPoint && d.Threshold == other.Threshold &&
		d.ExitCode == other.ExitCode && d.Reason == other.Reason && d.Target == other.Target &&
		d.Bytes == other.Bytes && d.Version == other.Version && slices.Equal(d.Log, other.Log) && d.Late == other.Late && d.NotAfter.Equal(other.NotAfter) && d.Since.Equal(other.Since) && d.Until.Equal(other.Until)
}

// Fact est ce qu'une source émet : de quoi ouvrir une alerte, ou en
// aggraver une. La clé de dédup est (type, objet).
type Fact struct {
	Kind      Kind
	Severity  Severity
	Object    Object
	MachineID string
	// ServiceID : le service déclaré auquel l'objet appartient, l'unité d'un
	// conteneur ou le service qu'une sonde surveille ; vide sinon.
	ServiceID string
	Details   Details
	// ClearSince : depuis quand l'état est redevenu bon ; zéro tant que le
	// problème dure. Seuls les services s'en servent.
	ClearSince time.Time
}

// isCrash dit si le type est l'un des deux visages d'un service qui
// plante : arrêté, ou relancé après un arrêt. Un service n'a qu'une
// alerte vivante de cette nature, dont le type suit l'état du moment.
func isCrash(kind Kind) bool {
	return kind == KindServiceDown || kind == KindServiceRestart
}

// isLoop dit qu'un plantage est devenu une boucle : le seuil de
// redémarrages est atteint dans la fenêtre.
func isLoop(kind Kind, details Details) bool {
	return isCrash(kind) && details.Count >= RestartLoopThreshold
}

// Alert est une alerte telle que la base la connaît. Les dates zéro
// disent « jamais ».
type Alert struct {
	ID       int64
	Kind     Kind
	Severity Severity
	Status   Status
	Object   Object
	// La machine concernée, celle de l'objet ; vide pour une tâche sans
	// machine. Le nom se lit à la lecture, la machine retirée n'en a plus.
	MachineID   string
	MachineName string
	// Le service déclaré de l'objet ; vide pour un conteneur non déclaré.
	ServiceID string
	Details   Details
	OpenedAt  time.Time
	// UpdatedAt bouge à chaque aggravation ou détail nouveau.
	UpdatedAt      time.Time
	ResolvedAt     time.Time
	AcknowledgedAt time.Time
	// NotifiedAt : la dernière annonce d'ouverture ou d'aggravation, d'où
	// part le délai du rappel ; RemindedAt : le rappel parti, un seul.
	NotifiedAt time.Time
	RemindedAt time.Time
	// ClearSince : depuis quand l'état d'un service est redevenu bon. Zéro
	// tant que le problème dure ; l'alerte se résout passé ServiceClearDelay.
	ClearSince time.Time
	// Muted : une fenêtre pour taire la couvre en ce moment. Jamais en base :
	// le moteur le calcule à la lecture.
	Muted bool
}

func (a Alert) IsOpen() bool {
	return a.Status == StatusOpen
}

func (a Alert) IsLoop() bool {
	return isLoop(a.Kind, a.Details)
}

func (a Alert) IsAcknowledged() bool {
	return !a.AcknowledgedAt.IsZero()
}

// Filter dit quelles alertes lire ; un champ vide ne filtre pas.
type Filter struct {
	Status     Status
	Kind       Kind
	ObjectKind ObjectKind
	ObjectID   string
	MachineID  string
	// UpdatedBefore ne garde que ce qui n'a pas bougé depuis.
	UpdatedBefore time.Time
	// ClearBefore ne garde que ce qui est redevenu bon depuis au moins cet
	// instant.
	ClearBefore time.Time
	Limit       int
}

// Counts est ce que la barre latérale et la vue d'ensemble comptent.
type Counts struct {
	Open int
	// Unacknowledged : les ouvertes que personne n'a encore lues ;
	// c'est le compteur rouge.
	Unacknowledged int
}

const (
	// Les redémarrages non demandés se comptent sur cette fenêtre ; au
	// troisième, c'est une boucle. Le même délai de calme résout l'alerte.
	RestartWindow        = 10 * time.Minute
	RestartLoopThreshold = 3
	// Un service arrêté ou défaillant ne se résout qu'après être resté bon
	// ce temps-là : un conteneur qui repart pour retomber garde la même
	// alerte, au lieu d'en ouvrir et d'en résoudre une à chaque tour.
	ServiceClearDelay = 2 * time.Minute
	// Un canal reçoit au plus ChannelRateLimit envois sur ChannelRateWindow ;
	// le surplus est retenu et résumé en un seul message. Chaque machine y
	// a sa part, MachineRateLimit : une machine bruyante, ou qui ment,
	// n'épuise que la sienne. ChannelReserve est ce qui reste de place, au-delà
	// de ChannelRateLimit, à la première alerte de chaque machine silencieuse
	// sur la fenêtre : même si d'autres ont rempli le canal, elle passe.
	ChannelRateLimit  = 10
	ChannelRateWindow = 5 * time.Minute
	MachineRateLimit  = 5
	ChannelReserve    = 5
	// Un résumé nomme au plus ces machines, puis compte les autres.
	MaxSummaryMachines = 3
	// Combien de temps une alerte résolue reste lisible.
	ResolvedRetention = 90 * 24 * time.Hour
	// Ce que la page liste d'un coup.
	MaxListed = 200
	// Une lecture groupée couvre au plus ce que la page affiche.
	MaxAcknowledgedAtOnce = MaxListed
)

var (
	ErrNotFound      = errors.New("alert: not found")
	ErrAlreadyClosed = refusal.Conflict("alert.already_resolved", "alert: already resolved")
	ErrFactInvalid   = errors.New("alert: fact invalid")
	// Une lecture groupée sans alerte, ou au-delà de ce que la page
	// affiche.
	ErrSelectionEmpty    = refusal.Invalid("alert.selection_empty", "alert: selection empty")
	ErrSelectionTooLarge = refusal.Invalid("alert.selection_too_large", "alert: selection too large")
)

// Validate refuse un fait sans objet : la clé de dédup serait vide et deux
// objets se partageraient une alerte. C'est le garde-fou de collision.
func (f Fact) Validate() error {
	if !isKind(f.Kind) || !isSeverity(f.Severity) || !isObjectKind(f.Object.Kind) || f.Object.ID == "" {
		return ErrFactInvalid
	}
	return nil
}
