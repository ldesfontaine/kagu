package machine

import (
	"errors"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// L'identifiant stable de la machine Kagu : la ligne qu'elle a toujours
// eue, et celle que prend l'agent qui s'enrôle depuis la même machine que le
// serveur (local.go). C'est une machine comme les autres : rien d'autre ne la
// distingue.
const LocalID = "local"

// Machine est l'hôte : son nom, son système, son historique. Elle survit à
// ses agents : ré-enrôler, réinstaller ou révoquer la garde.
type Machine struct {
	ID       string
	Name     string
	Hostname string
	Address  string
	OS       string
	Arch     string
	// Le dernier signe de vie de son agent ; zéro tant qu'il n'en a donné
	// aucun.
	LastSeenAt time.Time
	CreatedAt  time.Time
	// À mettre à jour en dernier : la machine porte le chemin des ordres. Réglé
	// par l'opérateur seul.
	UpdateLast bool
	// Ce que l'opérateur en fait : choisi à l'ajout, il fixe les modules que
	// la machine porte (Role).
	Role Role
	// Son domaine de base (apps.example.org) : chaque service y reçoit son
	// adresse proposée ; un domaine n'appartient qu'à une machine. Et son nom
	// public (vps-1.example.org) : la cible des CNAME. Vides sans valeur.
	BaseDomain string
	PublicName string
	// Où elle tourne : le type que l'agent a rapporté, la correction de
	// l'opérateur, et l'hôte qu'il lui a désigné (l'identifiant d'une autre
	// machine). Vides sans rapport, sans correction.
	Kind         Kind
	KindOverride Kind
	HostOverride string
	// Les adresses MAC des cartes que l'agent a rapportées, en minuscules.
	MACs []string
	// Les champs que son agent a dits et que le serveur a refusés
	// (ReportField…, par nom) : la valeur refusée n'est jamais gardée.
	// Un champ redit valable, ou un ré-enrôlement, efface son refus.
	ReportRejected []string
	// L'agent courant : l'actif, sinon le dernier révoqué ; vide sans agent.
	Agent Agent
}

// Status est ce que l'opérateur voit : la machine et si elle est en ligne.
type Status struct {
	Machine
	Online bool
}

// PresenceState est l'état d'une machine tel que l'opérateur le lit : une seule
// définition, calculée ici, que l'API rend et que l'écran affiche sans la
// recalculer.
type PresenceState string

const (
	// L'agent est actif et son flux est ouvert.
	PresenceOnline PresenceState = "online"
	// L'agent est actif et son flux n'est pas ouvert : la machine est attendue
	// et elle manque.
	PresenceOffline PresenceState = "offline"
	// Aucun agent ne s'est enrôlé : personne n'attend cette machine.
	PresenceUnexpected PresenceState = "unexpected"
	// L'agent est révoqué : la machine garde son historique, elle n'est ni
	// attendue ni en défaut.
	PresenceArchived PresenceState = "archived"
)

// PresenceState juge la machine : l'agent d'abord, puis le flux.
func (s Status) PresenceState() PresenceState {
	switch {
	case !s.Agent.Exists():
		return PresenceUnexpected
	case s.Agent.IsRevoked():
		return PresenceArchived
	case s.Online:
		return PresenceOnline
	default:
		return PresenceOffline
	}
}

// Token est un jeton d'enrôlement tel que la base le connaît : sans son clair.
type Token struct {
	ID        string
	Hash      string
	Prefix    string
	Name      string
	MachineID string
	// Le rôle de la machine que ce jeton crée ; un ré-enrôlement garde celui
	// de la machine.
	Role Role
	// Les droits demandés à l'émission ; vide pour un jeton d'avant les
	// droits.
	Capabilities []agentpolicy.Capability
	CreatedAt    time.Time
	ExpiresAt    time.Time
	// Zéro tant que le jeton n'a pas servi.
	ConsumedAt time.Time
	// L'agent qui l'a consommé.
	AgentID string
}

// Ce que l'agent envoie pour s'enrôler.
type Enrollment struct {
	MachineID string
	PublicKey []byte
	// La moitié publique X25519 de l'agent (R-B1-18) ; vide chez un agent
	// d'avant, 32 octets sinon.
	SealPublicKey []byte
	Token         string
	Hostname      string
	Address       string
	OS            string
	Arch          string
	AgentVersion  string
	// Empreinte de l'identifiant de machine de l'agent ; vide, pas de
	// contrôle.
	HostFingerprint string
	// L'enrôlement arrive par la socket des agents locaux. Seul le montage
	// de cette socket le pose, jamais la requête : c'est la seule preuve que
	// l'agent tourne sur la machine du serveur (R-B1-7).
	ViaLocalSocket bool
}

// SealKeySize est la taille d'une moitié publique X25519.
const SealKeySize = 32

var (
	ErrNotFound      = errors.New("machine not found")
	ErrNameInvalid   = refusal.Invalid("machine.name_invalid", "machine name must be a lowercase label: letters, digits, dashes")
	ErrNameTaken     = errors.New("machine name already used")
	ErrTokenNotFound = errors.New("enrollment token not found")
	ErrTokenConsumed = errors.New("enrollment token already consumed")
	ErrTokenExpired  = errors.New("enrollment token expired")
	ErrBadKey        = errors.New("public key must be 32 bytes")
	ErrBadID         = errors.New("machine id must be a uuid")
	// ErrBadField : un champ de l'enrôlement est refusé (nom d'hôte, système,
	// architecture, version) ; le jeton reste valable.
	ErrBadField = errors.New("enrollment field refused")
	// ErrBadProof : la preuve n'a pas sa forme (aléa de la mauvaise taille).
	ErrBadProof = errors.New("proof malformed")
	// ErrReplayed : cette preuve a déjà ouvert un flux.
	ErrReplayed     = errors.New("proof already used")
	ErrClockSkew    = errors.New("clock skew exceeds the tolerance")
	ErrBadSignature = errors.New("invalid signature")
	ErrNotConnected = errors.New("machine not connected")
	ErrBusy         = errors.New("machine command queue full")
	// L'agent de la machine est révoqué : il est refusé jusqu'au
	// ré-enrôlement, qui en installe un nouveau.
	ErrAgentRevoked = errors.New("agent revoked")
	ErrNoAgent      = refusal.Conflict("machine.no_agent", "the machine has no active agent")
	// ErrJoinNeedsDomain : sans adresse publique en https, il n'y a pas de
	// ligne d'ajout ; le jeton passerait en clair (R-B1-13).
	ErrJoinNeedsDomain = refusal.Conflict("machine.join_needs_domain", "adding a machine needs an https public address")
	// ErrLocalReenrollBySetup : l'agent de la machine Kagu ne s'enrôle que par
	// sa socket (R-B1-7) ; setup le refait, pas une ligne d'ajout.
	ErrLocalReenrollBySetup = refusal.Conflict("machine.local_reenroll_by_setup", "the agent of the server machine is enrolled again by setup")
	// ErrOffline : un ordre ne part que par le flux ouvert de l'agent. Un seul
	// refus pour tous les domaines, jugé après l'agent actif, le droit et l'ancre.
	ErrOffline = refusal.Conflict("machine.offline", "the machine is offline: an order only leaves through its open stream")
	// ErrUnknown : la machine visée n'existe pas.
	ErrUnknown = refusal.Invalid("machine.unknown", "the machine does not exist")
	// Un agent s'enrôle depuis la machine du serveur, par un jeton de
	// machine neuve, alors que la machine Kagu a déjà un agent actif :
	// c'est un ré-enrôlement, qui se demande sur sa fiche.
	ErrLocalAgentActive = errors.New("the server machine already has an active agent")
	// La machine Kagu a, ou a eu, un agent : sa ligne d'installation ne
	// s'offre plus d'elle-même.
	ErrLocalEnrolled = refusal.Conflict("machine.local_enrolled", "the server machine already has, or had, an agent")
	// setup --restore ne remplace pas un agent de la machine Kagu qui répond
	// encore : ce n'est pas une machine perdue.
	ErrLocalStillOnline = refusal.Conflict("machine.local_still_online", "the agent of the server machine still answers: setup --restore only replaces an agent that no longer answers")
)

// Ce qui retient le retrait d'une machine : ce qui y est déclaré ou la vise
// serait orphelin, et le supprimer ou le détacher revient à l'opérateur
// (restrict, migrations/001_schema.sql).
var (
	ErrHasDeclaredServices = refusal.Conflict("machine.has_declared_services", "the machine carries declared services")
	ErrHasProbes           = refusal.Conflict("machine.has_probes", "the machine runs probes")
	ErrHasHeartbeats       = refusal.Conflict("machine.has_heartbeats", "heartbeats are attached to the machine")
	ErrShownOnStatus       = refusal.Conflict("machine.shown_on_status", "a status component shows the machine")
	// Le plan de sauvegarde la nomme comme destination : la retirer, c'est
	// le plan qui n'a plus où envoyer.
	ErrHasBackupDestinations = refusal.Conflict("machine.has_backup_destinations", "the machine receives backups")
	// Un plan de sauvegarde la nomme comme source : la retirer, c'est le
	// plan qui n'a plus rien à produire.
	ErrHasBackupPlans = refusal.Conflict("machine.has_backup_plans", "the machine produces backups")
)

// RefuseDeletion rend le refus du retrait que le plan retient, nil sinon.
func RefuseDeletion(plan deletion.Plan) error {
	return deletion.Refuse(plan, map[deletion.Kind]error{
		deletion.KindDeclaredServices:   ErrHasDeclaredServices,
		deletion.KindProbes:             ErrHasProbes,
		deletion.KindHeartbeats:         ErrHasHeartbeats,
		deletion.KindComponents:         ErrShownOnStatus,
		deletion.KindBackupDestinations: ErrHasBackupDestinations,
		deletion.KindBackupPlans:        ErrHasBackupPlans,
	})
}

// Un nom de machine se lit comme une étiquette DNS : il servira dans des
// noms d'hôte (whoami.vps-paris-1…).
func ValidateName(name string) error {
	if shape.MachineName(name) != nil {
		return ErrNameInvalid
	}
	return nil
}
