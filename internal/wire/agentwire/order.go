package agentwire

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

// OrderVersion est la forme de l'enveloppe que ce binaire écrit et lit (R-A1-9).
// Un agent refuse tout corps d'une autre version, ou sans version.
const OrderVersion = 2

// LegacyOrderVersion est la forme d'avant, la seule que lit un agent du
// protocole 2 : le serveur ne l'écrit plus que pour agent.update vers lui. Elle
// disparaît à la version suivante.
const LegacyOrderVersion = 1

// OrderBody est ce que la clé du serveur signe : quel ordre, pour quelle
// machine et quel agent, jusqu'à quand, à quel rang, de qui et à quel niveau.
// L'agent refuse un ordre qui n'est pas pour lui, périmé, ou dont le rang ne
// dépasse pas le dernier qu'il a exécuté.
type OrderBody struct {
	// Toujours OrderVersion.
	V         int             `json:"v"`
	RunID     string          `json:"run_id"`
	MachineID string          `json:"machine_id"`
	AgentID   string          `json:"agent_id"`
	Kind      Kind            `json:"kind"`
	Params    json.RawMessage `json:"params,omitempty"`
	// Une chaîne JSON : la boîte scellée pour l'agent (SealSecret), que la clé
	// du serveur signe avec l'ordre. Jamais écrit dans un run, un journal ou
	// l'audit : en clair, il ne vit que le temps de l'exécution (le .env d'un
	// déploiement), chez l'agent qui l'ouvre.
	Secret json.RawMessage `json:"secret,omitempty"` // #nosec G117 -- le champ existe pour porter un secret, le temps d'un ordre.
	// Secondes Unix : au-delà, l'agent refuse l'ordre.
	NotAfter int64 `json:"not_after"`
	// Croissant par agent : l'anti-rejeu de l'agent.
	Seq int64 `json:"seq"`
	// Qui a demandé l'ordre, et le niveau du geste : signés et lus une fois
	// ici, leur contenu est celui des gestes (A4).
	Actor string `json:"actor"`
	Level int    `json:"level"`
}

// OrderBodyV1 est l'enveloppe d'avant la version, que le serveur signe encore
// pour agent.update vers un agent du protocole 2, et pour rien d'autre.
type OrderBodyV1 struct {
	RunID     string          `json:"run_id"`
	MachineID string          `json:"machine_id"`
	AgentID   string          `json:"agent_id"`
	Kind      Kind            `json:"kind"`
	Params    json.RawMessage `json:"params,omitempty"`
	Secret    json.RawMessage `json:"secret,omitempty"` // #nosec G117 -- comme OrderBody.Secret.
	NotAfter  int64           `json:"not_after"`
	Seq       int64           `json:"seq"`
}

// MaxSecretBytes borne le champ secret d'un ordre : l'enveloppe entière doit
// tenir dans un événement (MaxEventBytes).
const MaxSecretBytes = 64 << 10

// ErrSecretTooLarge : le secret d'un ordre dépasse MaxSecretBytes ; refusé
// avant d'être scellé.
var ErrSecretTooLarge = errors.New("order secret larger than an agent reads")

// SignedOrder est l'enveloppe qui voyage : le corps tel qu'il a été signé,
// octet pour octet, sa signature Ed25519 et l'empreinte de la clé qui l'a
// faite. L'agent vérifie ces octets-là avant d'en lire un seul champ :
// aucune forme canonique à recalculer.
type SignedOrder struct {
	Body      []byte `json:"body"`
	Signature []byte `json:"signature"`
	Key       string `json:"key"`
}

// OrderSigningBytes rend ce que la clé du serveur signe pour un corps de
// cette version : l'étiquette de domaine de la version, puis le corps. Une
// signature v1 ne vaut donc pas pour un corps v2, ni l'inverse.
func OrderSigningBytes(version int, body []byte) []byte {
	domain := brand.OrderSignatureDomain
	if version == LegacyOrderVersion {
		domain = brand.LegacyOrderSignatureDomain
	}
	signed := make([]byte, 0, len(domain)+len(body))
	signed = append(signed, domain...)
	return append(signed, body...)
}

// DecodeSignedOrder lit l'enveloppe reçue par le flux, sans rien vérifier.
func DecodeSignedOrder(data []byte) (SignedOrder, error) {
	var order SignedOrder
	if err := json.Unmarshal(data, &order); err != nil {
		return SignedOrder{}, fmt.Errorf("decode order: %w", err)
	}
	return order, nil
}

// L'état qu'un agent rapporte d'un ordre, dans la section actions de son
// signal. Le serveur tient les autres (queued, sent, expired).
type ActionState string

const (
	ActionAccepted  ActionState = "accepted"
	ActionRefused   ActionState = "refused"
	ActionSucceeded ActionState = "succeeded"
	ActionFailed    ActionState = "failed"
)

// Les raisons d'un refus, une liste fermée que l'interface traduit.
const (
	ReasonServerKeyMissing = "server_key_missing"
	ReasonBadSignature     = "bad_signature"
	// ReasonServerOlder : l'ordre n'a pas la forme que cet agent lit parce que
	// le serveur parle un protocole plus ancien (lu dans son en-tête, jamais
	// dans le corps) ; remède : mettre le serveur à jour.
	ReasonServerOlder  = "server_older"
	ReasonBadOrder     = "bad_order"
	ReasonWrongMachine = "wrong_machine"
	ReasonWrongAgent   = "wrong_agent"
	ReasonExpired      = "expired"
	ReasonReplayed     = "replayed"
	ReasonUnknownKind  = "unknown_kind"
	// Suivi de « : » et du droit qui manque : right_missing:agent.update.
	ReasonRightMissing    = "right_missing"
	ReasonStateUnwritable = "state_unwritable"
	ReasonNotImplemented  = "not_implemented"
	// Les raisons des ordres qui écrivent : le chemin n'est pas couvert par le
	// droit de l'agent, ou son unité ne l'autorise pas ; le colis n'a pas pu
	// être téléchargé, ne correspond pas à la somme signée, ou n'est pas ce
	// qu'il prétend être.
	ReasonPathOutsideRight = "path_outside_right"
	ReasonPathUnwritable   = "path_unwritable"
	ReasonDownloadFailed   = "download_failed"
	ReasonDigestMismatch   = "digest_mismatch"
	ReasonNotAgeFile       = "not_an_age_file"
	// backup.receive : la taille annoncée d'une archive de la base ou du
	// pare-feu dépasse le plafond de l'agent.
	ReasonArchiveTooLarge = "archive_too_large"
	// Le compte sous lequel tourne l'agent ne possède pas le dossier (il n'y a
	// pas accès en écriture), ou n'a pas accès à la socket de Docker : refusé
	// avant d'écrire quoi que ce soit.
	ReasonPathDenied   = "path_denied"
	ReasonDockerDenied = "docker_denied"
	// Les raisons du droit backup.produce : la porte root n'est pas posée,
	// elle refuse le compte de l'agent, ou vzdump lui-même manque.
	ReasonGateMissing = "gate_missing"
	ReasonGateDenied  = "gate_denied"
	// La porte vzdump provisoire d'avant la porte root tient encore : un geste
	// de root la retire (R-A5-9).
	ReasonLegacyGatePresent = "legacy_gate_present"
	ReasonProducerMissing   = "producer_missing"
	// Les raisons de l'ordre backup.produce : le producteur n'est pas de ceux
	// que l'agent sait lancer, il a échoué (sa sortie d'erreur est dans le
	// résultat), ou l'archive n'a pas pu être téléversée au serveur.
	ReasonProducerUnknown = "producer_unknown"
	ReasonProducerFailed  = "producer_failed"
	ReasonUploadFailed    = "upload_failed"
	// Les raisons des droits proxmox.* : le jeton local de l'agent manque ou
	// n'est pas lisible du seul compte de l'agent, ou l'empreinte du
	// certificat n'y est pas.
	ReasonProxmoxTokenMissing = "proxmox_token_missing" // #nosec G101 -- une raison de refus, pas un secret.
	ReasonProxmoxTokenUnsafe  = "proxmox_token_unsafe"  // #nosec G101 -- une raison de refus, pas un secret.
	ReasonProxmoxPinMissing   = "proxmox_pin_missing"
	// Les raisons des ordres proxmox.vm.* : l'API locale ne répond pas, son
	// certificat n'est pas celui de l'empreinte, elle refuse le jeton ou répond
	// autre chose que prévu ; l'invité n'existe pas ou est un modèle ; son état
	// ne permet pas le geste ; l'instantané n'est pas de ce produit ou
	// n'existe pas ; la tâche de Proxmox a échoué ou n'a pas fini à temps.
	ReasonProxmoxUnreachable     = "proxmox_unreachable"
	ReasonProxmoxCertificate     = "proxmox_certificate"
	ReasonProxmoxUnauthorized    = "proxmox_unauthorized"
	ReasonProxmoxBadResponse     = "proxmox_bad_response"
	ReasonProxmoxGuestMissing    = "proxmox_guest_missing"
	ReasonProxmoxTemplate        = "proxmox_template"
	ReasonProxmoxStateMismatch   = "proxmox_state_mismatch"
	ReasonProxmoxSnapshotNotOurs = "proxmox_snapshot_not_ours"
	ReasonProxmoxSnapshotMissing = "proxmox_snapshot_missing"
	ReasonProxmoxTaskFailed      = "proxmox_task_failed"
	ReasonProxmoxTaskTimeout     = "proxmox_task_timeout"
	// L'agent est occupé : la file des ordres longs est pleine, ou une montée
	// de version est jugée et agent.update attend son verdict.
	ReasonBusy = "busy"
	// Une montée de ce projet est jugée : l'ordre qui le vise attend le verdict.
	ReasonServiceBusy = "service_busy"
	// Les raisons de agent.update : l'agent ne tourne pas depuis son dossier
	// bin/ ; son binaire n'embarque pas de clé de version ; la signature n'est
	// pas de cette clé ; la version signée n'est pas celle demandée ; elle
	// n'est pas plus récente que la sienne ; la nouvelle ne s'est pas lancée.
	ReasonNotSelfUpdatable  = "not_self_updatable"
	ReasonReleaseKeyMissing = "release_key_missing"
	ReasonSignatureInvalid  = "signature_invalid"
	ReasonVersionMismatch   = "version_mismatch"
	ReasonDowngrade         = "downgrade"
	ReasonSelfCheckFailed   = "self_check_failed"
	// Les raisons de agent.rollback : rien d'installé avant la version qui
	// tourne, ou le précédent est la version qui tourne ; l'agent ne tourne
	// pas sous le lanceur stable, sans lequel aucun retour arrière ne tient.
	ReasonNoPrevious        = "no_previous"
	ReasonPreviousIdentical = "previous_identical"
	ReasonGuardMissing      = "guard_missing"
	// agent.update et agent.rollback vers une version sous le plancher de
	// sécurité de celle qui tourne (R-B2-11). Rien à voir avec le plancher de
	// rétention de restic (ReasonRetentionBelowFloor).
	ReasonBelowFloor = "below_floor"
	// Les fins d'une mise à jour que l'agent revenu en arrière rapporte, au
	// retour de l'ancienne version : le délai de confirmation est passé, ou
	// la nouvelle version a planté ; et la remise en état qui échoue à son
	// tour (une seule est tentée, jamais de boucle).
	ReasonRolledBackTimeout = "rolled_back_timeout"
	ReasonRolledBackCrash   = "rolled_back_crash"
	ReasonRollbackFailed    = "rollback_failed"
	// Les raisons d'un déploiement : le dossier du service existe déjà ou
	// manque ; la racine existe sans être à Kagu ; Docker ou Compose
	// manque ou est trop ancien ; le disque est plein ; Compose a échoué.
	ReasonServiceDirExists  = "service_dir_exists"
	ReasonServiceDirMissing = "service_dir_missing"
	ReasonRootNotOurs       = "root_not_ours"
	ReasonDockerMissing     = "docker_missing"
	ReasonComposeTooOld     = "compose_too_old"
	ReasonDiskFull          = "disk_full"
	ReasonComposeFailed     = "compose_failed"
	// docker.env_names n'a pas lu le .env d'un conteneur : pas de Compose, un
	// dossier hors de la forme d'un chemin simple, un .env absent, qui n'est
	// pas un fichier ordinaire, trop grand ou que dotenv refuse. Le même refus
	// pour docker.deploy|update qui ne peut pas fusionner le .env de la machine.
	ReasonEnvUnread = "env_unread"
	// Tirer ou remplacer un secret sur une machine dont un dossier de data/
	// n'est pas vide : la base garde l'ancien mot de passe (R-D3-5). L'agent
	// refuse avant d'écrire.
	ReasonSecretWouldOrphanData = "secret_would_orphan_data"
	// Un fichier déclaré cite {{produit:NOM}} et le .env fusionné de la machine
	// n'a pas NOM : l'agent refuse avant d'écrire, le nom est dans sa sortie
	// (D4 §5). Ce n'est pas le genre « variable_missing » de la liste « à
	// traiter » : une autre liste fermée.
	ReasonVariableMissing = "variable_missing"
	// Un fichier déclaré rempli de ses valeurs dépasse la borne de R-D4-3 :
	// l'agent refuse avant d'écrire, la clé <unité>/<nom> est dans sa sortie.
	ReasonFileFilledTooLarge = "file_filled_too_large"
	// Une montée de version qui n'a pas tenu : l'agent est revenu à la
	// version d'avant et elle va bien (rolled_back_version) ; docker.rollback
	// demandé hors d'une fenêtre de santé ouverte (no_pending_update). Quand
	// la version d'avant ne va pas non plus : rollback_failed.
	ReasonRolledBackVersion = "rolled_back_version"
	ReasonNoPendingUpdate   = "no_pending_update"
	// Les commandes d'un déploiement (D2 §5) : une commande d'avant a échoué,
	// up n'a pas été lancé (pre_deploy_failed) ; la santé est mauvaise après
	// des commandes d'avant ou avec une unité qui migre au démarrage, et
	// l'agent n'est pas revenu (unhealthy_kept) ; la commande de premier
	// démarrage a échoué sur un service sain (first_start_failed) ; un
	// premier déploiement jugé sans commande d'avant ni migration n'est pas
	// devenu sain, il n'a rien où revenir (first_deploy_unhealthy).
	ReasonPreDeployFailed      = "pre_deploy_failed"
	ReasonUnhealthyKept        = "unhealthy_kept"
	ReasonFirstStartFailed     = "first_start_failed"
	ReasonFirstDeployUnhealthy = "first_deploy_unhealthy"
	// docker.health : un service relancé qui n'est pas devenu sain dans la
	// fenêtre. Rien n'est touché : le service reste tel quel.
	ReasonServiceUnhealthy = "service_unhealthy"
	// Une adresse de l'ordre porte l'hôte de la route fixe de l'interface
	// (R-D5-16) : l'agent refuse avant toute écriture, quoi que dise l'ordre.
	ReasonRouteHostReserved = "route_host_reserved"
	// Les raisons des droits et des ordres restic : rest-server ou restic
	// manque sur la machine (ni dans le PATH, ni au chemin déclaré) ; restic
	// a échoué, rejeu compris (sa sortie d'erreur filtrée est dans le
	// résultat). Une cible injoignable n'est pas un échec : la source passe
	// par le relais.
	ReasonRestServerMissing = "rest_server_missing"
	ReasonResticMissing     = "restic_missing"
	ReasonResticFailed      = "restic_failed"
	// La source n'a pas reçu les mots de passe du lien (restic.provision) :
	// elle ne sauvegarde pas. La cible refuse une rétention hors bornes, ou
	// sous son plancher, et un plancher plus bas que celui posé.
	ReasonResticNotProvisioned = "restic_not_provisioned"
	ReasonRetentionInvalid     = "retention_invalid"
	ReasonRetentionBelowFloor  = "retention_below_floor"
	// Les raisons d'une partie d'un service (restic.docker) : le conteneur ou
	// le volume n'est plus sur la machine ; le volume n'est monté par aucun
	// conteneur (rien d'où le lire sans root) ; l'image n'est pas une base prise
	// en charge ; l'outil de dump a échoué dans le conteneur.
	ReasonContainerMissing  = "container_missing"
	ReasonVolumeUnmounted   = "volume_unmounted"
	ReasonEngineUnsupported = "engine_unsupported"
	ReasonDumpFailed        = "dump_failed"
	// Les raisons de restic.verify : restic check a trouvé le dépôt abîmé ; la
	// relecture d'un fichier a échoué ; le dépôt n'a encore aucun instantané.
	ReasonCheckFailed   = "check_failed"
	ReasonRestoreFailed = "restore_failed"
	ReasonRepoEmpty     = "repo_empty"
	// Les raisons de restic.restore : la destination existe déjà (rien n'est
	// écrasé ni numéroté en silence) ; le chemin demandé n'est pas dans l'instantané.
	ReasonPathExists        = "path_exists"
	ReasonPathNotInSnapshot = "path_not_in_snapshot"
	// Restaurer en place refuse un dossier de service qui est, ou contient, un
	// point de montage : l'effacer le viderait, et le montage recouvrirait la
	// copie au démarrage suivant.
	ReasonPathMounted = "path_mounted"
	// Les raisons d'une destination SFTP : l'hôte présente une autre clé que
	// celle épinglée ; il n'accepte pas la clé que la source a tirée (elle est
	// à poser chez le fournisseur).
	ReasonSFTPHostKeyChanged = "sftp_host_key_changed"
	ReasonSFTPKeyRefused     = "sftp_key_refused"
)

// Les raisons d'un refus par ancre de confiance locale (internal/fact/anchor) :
// aucune ancre posée, ancres illisibles, ou valeur de l'ordre hors des ancres.
// Elles portent après « : » le type d'ancre, comme right_missing porte le droit.
const (
	ReasonAnchorMissing    = "anchor_missing"
	ReasonAnchorUnreadable = "anchor_unreadable"
	ReasonAnchorOutside    = "anchor_outside"
)

// AnchorRefusal rend la raison d'un ordre refusé par une ancre.
func AnchorRefusal(finding anchor.Finding) string {
	reason := ReasonAnchorOutside
	switch finding.Why {
	case anchor.WhyMissing:
		reason = ReasonAnchorMissing
	case anchor.WhyUnreadable:
		reason = ReasonAnchorUnreadable
	}
	return reason + ":" + finding.Kind.Name
}

// RightMissing rend la raison d'un ordre refusé faute du droit nommé.
func RightMissing(right string) string {
	return ReasonRightMissing + ":" + right
}

// RightOfReason rend le droit qu'une raison « right_missing:<droit> » nomme ;
// ok est faux pour une autre raison ou un droit que la politique ne connaît
// pas (agentpolicy.IsKnown).
func RightOfReason(reason string) (right string, ok bool) {
	right, found := strings.CutPrefix(reason, ReasonRightMissing+":")
	return right, found && agentpolicy.IsKnown(right)
}

// AnchorOfReason rend le type d'ancre qu'une raison « anchor_*:<type> » nomme.
func AnchorOfReason(reason string) (string, bool) {
	for _, prefix := range []string{ReasonAnchorMissing, ReasonAnchorUnreadable, ReasonAnchorOutside} {
		if name, found := strings.CutPrefix(reason, prefix+":"); found {
			_, known := anchor.Lookup(name)
			return name, known
		}
	}
	return "", false
}

// IsReportedReason dit si une raison que l'agent rapporte est de la liste
// fermée : une raison nue, ou « right_missing:<droit> » et
// « anchor_*:<ancre> » avec un droit ou un type d'ancre connu.
func IsReportedReason(reason string) bool {
	if strings.HasPrefix(reason, ReasonRightMissing+":") {
		_, known := RightOfReason(reason)
		return known
	}
	if _, found := AnchorOfReason(reason); found {
		return true
	}
	if strings.Contains(reason, ":") && strings.HasPrefix(reason, "anchor_") {
		return false
	}
	return slices.Contains(RefusalReasons(), reason)
}

// RefusalReasons rend la liste, dans l'ordre où l'agent juge.
func RefusalReasons() []string {
	return []string{
		ReasonServerKeyMissing, ReasonBadSignature, ReasonServerOlder, ReasonBadOrder, ReasonWrongMachine,
		ReasonWrongAgent, ReasonExpired, ReasonReplayed, ReasonUnknownKind, ReasonRightMissing,
		ReasonAnchorMissing, ReasonAnchorUnreadable, ReasonAnchorOutside,
		ReasonStateUnwritable, ReasonNotImplemented, ReasonPathOutsideRight, ReasonPathUnwritable,
		ReasonDownloadFailed, ReasonDigestMismatch, ReasonNotAgeFile, ReasonArchiveTooLarge, ReasonBusy, ReasonServiceBusy,
		ReasonNotSelfUpdatable, ReasonReleaseKeyMissing, ReasonSignatureInvalid, ReasonVersionMismatch,
		ReasonDowngrade, ReasonSelfCheckFailed,
		ReasonNoPrevious, ReasonPreviousIdentical, ReasonGuardMissing, ReasonBelowFloor,
		ReasonRolledBackTimeout, ReasonRolledBackCrash, ReasonRollbackFailed,
		ReasonServiceDirExists, ReasonServiceDirMissing, ReasonRootNotOurs, ReasonDockerMissing,
		ReasonComposeTooOld, ReasonDiskFull, ReasonComposeFailed, ReasonEnvUnread, ReasonSecretWouldOrphanData, ReasonVariableMissing, ReasonFileFilledTooLarge, ReasonRolledBackVersion, ReasonNoPendingUpdate,
		ReasonPreDeployFailed, ReasonUnhealthyKept, ReasonFirstStartFailed, ReasonFirstDeployUnhealthy, ReasonServiceUnhealthy,
		ReasonRouteHostReserved,
		ReasonPathDenied, ReasonDockerDenied,
		ReasonGateMissing, ReasonProducerMissing, ReasonGateDenied, ReasonLegacyGatePresent,
		ReasonProducerUnknown, ReasonProducerFailed, ReasonUploadFailed,
		ReasonProxmoxTokenMissing, ReasonProxmoxTokenUnsafe, ReasonProxmoxPinMissing,
		ReasonProxmoxUnreachable, ReasonProxmoxCertificate, ReasonProxmoxUnauthorized, ReasonProxmoxBadResponse,
		ReasonProxmoxGuestMissing, ReasonProxmoxTemplate, ReasonProxmoxStateMismatch,
		ReasonProxmoxSnapshotNotOurs, ReasonProxmoxSnapshotMissing, ReasonProxmoxTaskFailed, ReasonProxmoxTaskTimeout,
		ReasonRestServerMissing, ReasonResticMissing, ReasonResticFailed,
		ReasonResticNotProvisioned, ReasonRetentionInvalid, ReasonRetentionBelowFloor,
		ReasonContainerMissing, ReasonVolumeUnmounted, ReasonEngineUnsupported, ReasonDumpFailed,
		ReasonCheckFailed, ReasonRestoreFailed, ReasonRepoEmpty, ReasonPathExists, ReasonPathNotInSnapshot, ReasonPathMounted,
		ReasonSFTPHostKeyChanged, ReasonSFTPKeyRefused,
	}
}

// Les bornes d'un rapport : ce qu'un signal porte au plus, et ce que le
// serveur garde d'une sortie.
const (
	MaxActionResults   = 32
	MaxActionSteps     = 32
	MaxOutputLines     = 64
	MaxOutputLineBytes = 4 << 10
)

// ActionReport est la section actions du signal : ce que l'agent a fait des
// ordres reçus depuis le signal précédent.
type ActionReport struct {
	Results []ActionResult `json:"results,omitempty"`
}

func (r ActionReport) IsEmpty() bool {
	return len(r.Results) == 0
}

type ActionResult struct {
	RunID  string       `json:"run_id"`
	State  ActionState  `json:"state"`
	Reason string       `json:"reason,omitempty"`
	Output []OutputLine `json:"output,omitempty"`
	// Les étapes cochées du run, toutes depuis la première : chaque rapport
	// rend le parcours entier, qui remplace le précédent.
	Steps []step.Step `json:"steps,omitempty"`
	// Le chemin et le bilan d'une sauvegarde restic.backup, réussie ou non ;
	// absent pour les autres ordres.
	Restic *ResticRunReport `json:"restic,omitempty"`
	// Les comptes d'une vérification restic.verify réussie ; absent pour les
	// autres ordres.
	Verify *ResticVerifyReport `json:"verify,omitempty"`
	// Ce qu'un parcours restic.browse a lu : des noms, jamais un contenu ;
	// absent pour les autres ordres.
	Browse *ResticBrowseReport `json:"browse,omitempty"`
	// L'issue de l'objet témoin (restic.external.witness) et celle du voisin
	// (restic.external.neighbour) ; absentes pour les autres ordres.
	Witness   *ExternalWitnessReport   `json:"witness,omitempty"`
	Neighbour *ExternalNeighbourReport `json:"neighbour,omitempty"`
	// La clé publique tirée et l'empreinte de l'hôte vue par
	// restic.external.provision chez un serveur SFTP, réussi ou non ; absentes
	// pour les autres ordres.
	SFTP *ExternalSFTPReport `json:"sftp,omitempty"`
	// Les captures de journal des unités en défaut d'un ordre qui a échoué
	// (déploiement, montée revenue en arrière, santé), valeurs de l'.env
	// masquées par l'agent ; absentes pour les autres ordres.
	LogCaptures []LogCapture `json:"log_captures,omitempty"`
	// Ce que la version d'un docker.deploy ou d'un docker.update garde de ce
	// qui a tourné ; absent pour les autres ordres, et pour un ordre refusé
	// avant toute écriture.
	Deploy *DeployReport `json:"deploy,omitempty"`
	// Les noms des variables du .env lus par docker.env_names, triés, la forme
	// de DeployReport.EnvNames ; jamais une valeur. Absent pour les autres
	// ordres.
	EnvNames []string `json:"env_names,omitempty"`
}

// DeployReport est la section deploy d'un résultat (R-D2-1).
type DeployReport struct {
	ImageDigests ImageDigests `json:"image_digests,omitempty"`
	// Ce qui a jugé la santé : JudgedByHealthcheck, JudgedByStable, ou vide
	// quand l'ordre n'a pas jugé.
	JudgedBy string `json:"judged_by,omitempty"`
	// Les noms des variables de l'.env que Compose lit, triés ; jamais une
	// valeur ni une longueur (D3 §5).
	EnvNames []string `json:"env_names,omitempty"`
	// L'empreinte du contenu déclaré de chaque fichier écrit, par
	// « <unité>/<nom> » ; jamais le contenu (D4 §5).
	Files map[string]string `json:"files,omitempty"`
	// Les commandes d'avant ont été lancées, la dernière ratée comprise
	// (R-D2-5) ; jamais sur leur seule présence dans l'ordre.
	PreDeployRan bool `json:"pre_deploy_ran,omitempty"`
}

// ImageDigests : l'empreinte tirée de l'image de chaque unité,
// {"app":"sha256:…"} ; la version la garde telle quelle. Une image construite
// sur la machine n'en a pas : son unité est absente.
type ImageDigests map[string]string

// IsEmpty : rien à rapporter, la section ne part pas.
func (r DeployReport) IsEmpty() bool {
	return len(r.ImageDigests) == 0 && r.JudgedBy == "" && len(r.EnvNames) == 0 && len(r.Files) == 0 && !r.PreDeployRan
}

// Ce qui juge la santé chez l'agent : le HEALTHCHECK de chaque conteneur, ou
// la tenue en marche sans redémarrage. Les sondes du serveur (probes) ne
// viennent jamais d'un agent.
const (
	JudgedByHealthcheck = "healthcheck"
	JudgedByStable      = "stable"
)

// MaxEnvNames : les noms de l'.env qu'un rapport porte au plus.
const MaxEnvNames = 128

// OutputLine est une ligne de la sortie d'un ordre ; stream vaut « stdout »
// ou « stderr ».
type OutputLine struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}
