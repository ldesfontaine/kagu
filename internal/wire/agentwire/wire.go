package agentwire

import (
	"strconv"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/role"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/fact/systemdunits"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

// Ce que l'agent et le serveur échangent en JSON pour l'enrôlement ; les
// clés et octets voyagent en base64 standard. Les en-têtes portent la
// preuve signée qui ouvre le flux : l'aléa que l'agent a tiré, l'horodatage
// et la signature des deux (machine.SignedPayload).
const (
	// La version du protocole, posée par l'agent sur chaque requête. Le
	// serveur refuse un agent qui ne la pose pas, ou une autre :
	// 426 protocol_unsupported.
	HeaderProtocol     = brand.HeaderPrefix + "Agent-Protocol"
	HeaderMachine      = brand.HeaderPrefix + "Machine"
	HeaderNonce        = brand.HeaderPrefix + "Nonce"
	HeaderTimestamp    = brand.HeaderPrefix + "Timestamp"
	HeaderSignature    = brand.HeaderPrefix + "Signature"
	HeaderAgentVersion = brand.HeaderPrefix + "Agent-Version"
	// Le système de la machine, redit à chaque ouverture du flux :
	// l'enrôlement le fige, une montée de version le change. Absent chez un
	// agent plus vieux.
	HeaderAgentOS = brand.HeaderPrefix + "Agent-OS"
	// Posé par un agent qui sait lire un refus par section ; sans lui, le
	// serveur répond comme avant, par un 400 global.
	HeaderSignalSections = brand.HeaderPrefix + "Signal-Sections"
	// Les droits que l'agent lit dans son fichier, redits à chaque ouverture
	// du flux, sous leur forme texte (agentpolicy.FormatCapabilities). Absent
	// chez un agent plus vieux : rien n'est rapporté.
	HeaderAgentRights = brand.HeaderPrefix + "Agent-Rights"
	// L'échéance de chacun des droits rapportés qui en a une
	// (agentpolicy.FormatRightsUntil), redite avec eux. Absent quand aucun
	// n'échoit, et chez un agent plus vieux.
	HeaderAgentRightsUntil = brand.HeaderPrefix + "Agent-Rights-Until"
	// Ce que vaut le compte de l'agent sur sa machine (R-A3-12) : « true »
	// quand il est root, dans le groupe docker, ou porte terminal.host ;
	// « false » sinon. Absent chez un agent plus vieux.
	HeaderAgentRootEquivalent = brand.HeaderPrefix + "Agent-Root-Equivalent"
	// L'empreinte de la clé du serveur que l'agent a épinglée à son
	// enrôlement (KeyFingerprint), redite à chaque ouverture du flux : le
	// serveur la garde pour montrer qu'un agent ne vérifierait pas ses ordres.
	HeaderServerKey = brand.HeaderPrefix + "Server-Key"
	// La racine des services que l'agent lit dans son fichier, redite à
	// l'ouverture du flux. Absente chez un agent plus vieux.
	HeaderAgentRoot = brand.HeaderPrefix + "Agent-Root"
	// Le compte sous lequel l'agent tourne, redit à chaque ouverture du flux,
	// « <uid>:<nom> » (machine.FormatAccount). Absent chez un agent plus
	// vieux : la fiche dit « pas encore rapporté ».
	HeaderAgentAccount = brand.HeaderPrefix + "Agent-Account"
	// Les droits cochés que le compte de l'agent ne peut pas exercer sur sa
	// machine, « <droit>=<raison> » séparés par « , » (machine.FormatUnavailable),
	// jugés avant chaque ouverture du flux. Absent quand tout est réalisable,
	// et chez un agent plus vieux.
	HeaderAgentUnavailable = brand.HeaderPrefix + "Agent-Unavailable"
	// Les ancres de confiance locales que l'agent lit dans son fichier
	// (anchor.State.Format), redites à chaque ouverture du flux : « none » quand
	// aucune n'est posée. Absent chez un agent plus vieux, qui n'applique pas
	// d'ancres : le serveur ne juge alors rien.
	HeaderAgentAnchors = brand.HeaderPrefix + "Agent-Anchors"
	// D'où l'agent tient ses droits (agentpolicy.SourcePolicy, SourceIdentity,
	// SourceRefused) et l'empreinte du fichier de sa politique
	// (agentpolicy.Digest), redites à chaque ouverture du flux.
	HeaderAgentPolicySource = brand.HeaderPrefix + "Agent-Policy-Source"
	HeaderAgentPolicyDigest = brand.HeaderPrefix + "Agent-Policy-Digest"
	// Pourquoi la politique est refusée (agentpolicy.Refusal.Format), sous la
	// source refused seulement. Absent chez un agent plus vieux : la fiche
	// garde sa phrase générale.
	HeaderAgentPolicyRefusal = brand.HeaderPrefix + "Agent-Policy-Refusal"
	// Les genres d'ordres que l'agent sait exécuter, chacun avec son numéro
	// (AnnouncedKinds, machine.OrderKinds.Format), redits à chaque ouverture
	// du flux : le serveur ne lui signe que ceux-là (R-B2-8). C'est le seul
	// champ qui dit ce qu'un agent sait faire. Absent chez un agent du
	// protocole 2, qui ne reçoit qu'agent.update.
	HeaderAgentOrderKinds = brand.HeaderPrefix + "Agent-Order-Kinds"
	// La version du retour arrière que l'agent sait faire, un entier : posée
	// seulement s'il tourne sous le lanceur stable (brand.AgentGuardEnv). Absent
	// chez un agent plus vieux ou qui n'est pas migré : le serveur refuse
	// alors agent.update, jamais sans retour arrière.
	HeaderAgentRollback = brand.HeaderPrefix + "Agent-Rollback"
	// La version du retour arrière d'un service que l'agent sait faire
	// (docker.update avec filet) ; absent chez un agent plus vieux : le
	// serveur refuse alors la montée de version, jamais sans retour.
	HeaderAgentServiceRollback = brand.HeaderPrefix + "Agent-Service-Rollback"
)

// RollbackVersion est la version du retour arrière que ce binaire sait faire
// avec le lanceur stable (le marqueur, le délai, le lien previous).
const RollbackVersion = 1

// ServiceRollbackVersion est celle du retour arrière d'un service.
const ServiceRollbackVersion = 2

// ProtocolVersion est celle que cet agent parle. Le 1 avait un défi émis par
// le serveur (/agent/challenge) ; le 2 le retire ; le 3 lit l'enveloppe v2 des
// ordres (OrderVersion).
const ProtocolVersion = "3"

// LegacyProtocolVersion est celle d'avant, que le serveur admet encore : un
// agent qui la parle ne lit que l'enveloppe v1 et ne reçoit qu'agent.update,
// pour se mettre à jour. Elle disparaît à la version suivante.
const LegacyProtocolVersion = "2"

// ProtocolBehind dit si un agent qui a annoncé ce protocole est plus ancien
// que ce serveur ; un protocole inconnu (vide, illisible) l'est aussi : on ne
// sait pas, donc on le compte en retard.
func ProtocolBehind(protocol string) bool {
	announced, err := protocolNumber(protocol)
	return err != nil || announced < currentProtocolNumber()
}

// protocolNumber lit le numéro d'un en-tête de protocole : la seule lecture,
// pour l'agent et pour le serveur.
func protocolNumber(protocol string) (int, error) {
	return strconv.Atoi(protocol)
}

func currentProtocolNumber() int {
	current, _ := protocolNumber(ProtocolVersion)
	return current
}

// ServerProtocolBehind dit si le serveur qui a répondu parle un protocole plus
// ancien que cet agent, et lequel. Seul l'en-tête de protocole de sa réponse
// le dit, jamais un corps non vérifié ; un en-tête absent ou illisible ne dit
// rien : on n'en tire pas de numéro.
func ServerProtocolBehind(header string) (announced int, behind bool) {
	announced, err := protocolNumber(header)
	return announced, err == nil && announced < currentProtocolNumber()
}

const (
	// CodeProtocolUnsupported : l'agent ne parle pas la version du serveur.
	// Il s'arrête : seul un binaire de la même version le ramène.
	CodeProtocolUnsupported = "protocol_unsupported"
	// CodeReplayed : cette preuve a déjà ouvert un flux. L'agent en signe
	// une autre, avec un aléa neuf.
	CodeReplayed = "replayed"
	// CodeRevoked : l'agent a prouvé sa clé, mais il est révoqué. Il
	// s'arrête.
	CodeRevoked = "revoked"
	// CodeLocalAgentActive : l'agent s'enrôle depuis la machine du serveur
	// par un jeton de machine neuve, et la machine Kagu a déjà un agent
	// actif. Le jeton n'est pas consommé.
	CodeLocalAgentActive = "local_agent_active"
)

type EnrollRequest struct {
	MachineID    string `json:"machine_id"`
	PublicKey    string `json:"public_key"`
	Token        string `json:"token"`
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
	// L'empreinte de la machine : celle du serveur fait de l'agent celui de
	// la machine Kagu. Absente chez un agent plus vieux ou sur une
	// machine sans identifiant : pas de rapprochement.
	HostFingerprint string `json:"host_fingerprint,omitempty"`
	// La moitié publique X25519 que l'agent vient de tirer (base64), que le
	// serveur garde pour sceller le champ secret des ordres (R-B1-18).
	SealPublicKey string `json:"seal_public_key,omitempty"`
}

// ServerKeyRoute rend la clé publique qui signe les ordres, sans
// authentification : join la compare à l'empreinte de la ligne collée avant
// d'envoyer le jeton (R-B1-13).
const ServerKeyRoute = "/agent/server-key"

// ServerKeyResponse est la réponse de ServerKeyRoute : la même clé que
// EnrollResponse.ServerKey, en base64.
type ServerKeyResponse struct {
	ServerKey string `json:"server_key"`
}

// JoinProgressRoute reçoit le parcours de join (B1 §5, R-B1-11), le jeton
// dans HeaderEnrollmentToken : le serveur le compare par empreinte et ne le
// consomme pas.
const JoinProgressRoute = "/agent/join/progress"

// HeaderEnrollmentToken porte le jeton de join : en en-tête, jamais dans
// l'adresse, qu'un journal de proxy garderait.
const HeaderEnrollmentToken = brand.HeaderPrefix + "Enrollment-Token" // #nosec G101 -- un nom d'en-tête.

// JoinProgress est le corps de JoinProgressRoute, et celui que setup envoie
// par la socket de contrôle : toutes les étapes cochées depuis la première,
// qui remplacent le parcours précédent.
type JoinProgress struct {
	Steps []step.Step `json:"steps"`
}

// La réponse à l'enrôlement : l'identifiant retenu pour la machine, son nom,
// l'agent inscrit, et la clé publique du serveur (base64), que l'agent
// épingle : le jeton, consommé par cette même requête, prouve que
// l'opérateur voulait cet enrôlement avec ce serveur.
type EnrollResponse struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"`
	AgentID   string `json:"agent_id"`
	ServerKey string `json:"server_key"`
}

// Les bornes du flux serveur → agent : une ligne SSE, un événement. Un
// contenu long part en plusieurs lignes « data: » d'au plus EventDataLine
// octets, que l'agent recolle sans séparateur : le JSON du serveur ne porte
// jamais de saut de ligne, la découpe ne change rien à ce qu'il dit.
const (
	EventDataLine     = 32 << 10
	MaxEventLineBytes = 64 << 10
	MaxEventBytes     = 1 << 20
)

// Ce que l'agent envoie avec son signal : les lectures de la machine faites
// depuis le signal précédent, ce que son Docker a montré, et ce que ses
// sondes ont donné, ce qu'il a constaté sur ses images, ce qu'il a fait des
// ordres reçus. Un signal sans
// corps reste un signal ; un agent plus vieux n'envoie pas toutes les
// sections, le serveur l'accepte.
type SignalRequest struct {
	Readings []sampler.Reading `json:"readings,omitempty"`
	// Clé figée : les agents installés l'envoient sous « services ».
	Services *container.Report `json:"services,omitempty"`
	Probes   *probe.Report     `json:"probes,omitempty"`
	Images   *update.Report    `json:"images,omitempty"`
	// Ce que l'agent a fait des ordres reçus : refusés, acceptés, faits.
	Actions *ActionReport `json:"actions,omitempty"`
	// Les clés SSH autorisées de la machine, relevées en lecture seule : le
	// dernier relevé, envoyé quand il change et à chaque ouverture du flux.
	SSHKeys *sshkeys.Report `json:"ssh_keys,omitempty"`
	// Ce que l'agent reconnaît sur sa machine (un hôte Proxmox VE) : le
	// dernier rapport, envoyé quand il change et à chaque ouverture du flux.
	Roles *role.Report `json:"roles,omitempty"`
	// Où tourne la machine et ce qu'elle a comme disques : le dernier rapport,
	// envoyé quand il change et à chaque ouverture du flux. Un agent plus vieux
	// ne l'envoie pas : le type de la machine reste inconnu.
	Host *hostinfo.Report `json:"host,omitempty"`
	// Les unités de service systemd de la machine, nom et états seulement : le
	// dernier relevé, envoyé quand il change et à chaque ouverture du flux. Un
	// agent plus vieux ne l'envoie pas : la machine n'a pas d'unités relevées.
	SystemdUnits *systemdunits.Report `json:"systemd_units,omitempty"`
	// Qui joint les ports de l'hôte, lu dans la table des connexions de la
	// machine (aucun droit élevé) : le dernier rapport, envoyé quand il change,
	// une fois par minute sinon, et à chaque ouverture du flux. Un agent plus
	// vieux ne l'envoie pas : aucun lien n'est observé.
	HostConnections *hostconn.Report `json:"host_connections,omitempty"`
	// La cible ou la source restic de la machine (ResticReport) : le dernier
	// rapport, envoyé quand il change et à chaque ouverture du flux, par un
	// agent qui porte restic.target ou restic.produce.
	Restic *ResticReport `json:"restic,omitempty"`
	// Les mises à jour du système en attente (apt, lecture seule : rien n'est
	// appliqué), le noyau et l'âge des listes : le dernier relevé, envoyé quand
	// il change et à chaque ouverture du flux. Un agent plus vieux ne l'envoie
	// pas : l'entretien de la machine n'est pas observé.
	OSUpdates *osupdate.Report `json:"os_updates,omitempty"`
	// Les captures de journal prises hors d'un ordre (une unité sortie,
	// relancée en boucle ou passée malsaine), masquées par l'agent : celles qui
	// n'ont pas encore été envoyées.
	LogCaptures []LogCaptureOf `json:"log_captures,omitempty"`
}

// Les sections du signal, dans l'ordre où le serveur les écrit, et la clé
// rendue quand l'une est refusée. SectionServices garde son nom : clé
// figée, les agents installés l'envoient et lisent « bad_services ».
const (
	SectionReadings        = "readings"
	SectionServices        = "services"
	SectionProbes          = "probes"
	SectionImages          = "images"
	SectionActions         = "actions"
	SectionSSHKeys         = "ssh_keys"
	SectionRoles           = "roles"
	SectionHost            = "host"
	SectionSystemd         = "systemd_units"
	SectionHostConnections = "host_connections"
	SectionRestic          = "restic"
	SectionOSUpdates       = "os_updates"
	SectionLogCaptures     = "log_captures"
)

// SignalSections rend les sections dans l'ordre où le serveur les écrit.
func SignalSections() []string {
	return []string{SectionReadings, SectionServices, SectionProbes, SectionImages, SectionActions, SectionSSHKeys, SectionRoles, SectionHost, SectionSystemd, SectionHostConnections, SectionRestic, SectionOSUpdates, SectionLogCaptures}
}

// SectionRefusal rend la clé d'erreur d'une section refusée.
func SectionRefusal(section string) string {
	return "bad_" + section
}

// La réponse à un signal dont une section au moins a été refusée, pour un
// agent qui a posé HeaderSignalSections : les autres sont écrites.
type SignalResponse struct {
	Rejected map[string]string `json:"rejected"`
}
