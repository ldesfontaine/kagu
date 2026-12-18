package audit

import (
	"strings"
	"time"
)

// Event est une ligne du journal : qui, quoi, quand, sur quel objet. L'objet
// n'a pas de clé étrangère : son nom est recopié, la ligne lui survit.
type Event struct {
	ID         int64
	At         time.Time
	Actor      Actor
	Action     Action
	ObjectKind ObjectKind
	ObjectID   string
	ObjectName string
	Details    Details
	// ApplyID est le passage d'apply qui a écrit l'objet, vide sinon.
	ApplyID string
}

// Details porte les champs utiles du geste, en texte et à plat : jamais un
// mot de passe, un jeton, un secret ni l'URL d'un webhook (voir
// isForbiddenDetail).
type Details map[string]string

// ObjectKind est la sorte d'objet visé.
type ObjectKind string

const (
	ObjectMachine         ObjectKind = "machine"
	ObjectAgent           ObjectKind = "agent"
	ObjectEnrollmentToken ObjectKind = "enrollment_token" // #nosec G101 -- un nom, pas un secret.
	ObjectProject         ObjectKind = "project"
	ObjectService         ObjectKind = "service"
	ObjectUnit            ObjectKind = "unit"
	ObjectIgnoredKey      ObjectKind = "ignored_key"
	// Un lien entre deux instances, écrit par l'opérateur.
	ObjectLink            ObjectKind = "link"
	ObjectProbe           ObjectKind = "probe"
	ObjectHeartbeat       ObjectKind = "heartbeat"
	ObjectStatusComponent ObjectKind = "status_component"
	ObjectIncident        ObjectKind = "incident"
	ObjectChannel         ObjectKind = "channel"
	ObjectMute            ObjectKind = "mute"
	ObjectAlert           ObjectKind = "alert"
	ObjectSettings        ObjectKind = "settings"
	ObjectAuth            ObjectKind = "auth"
	ObjectAPIToken        ObjectKind = "api_token" // #nosec G101 -- un nom, pas un secret.
	ObjectSecrets         ObjectKind = "secrets"   // #nosec G101 -- un nom, pas un secret.
	// Un ordre envoyé à un agent : l'objet est son run, nommé par sa machine.
	ObjectAction ObjectKind = "action"
	// La sauvegarde de la base : sa paire de clés, ses destinations, son plan.
	ObjectBackupKeyring     ObjectKind = "backup_keyring"
	ObjectBackupDestination ObjectKind = "backup_destination"
	ObjectBackupPlan        ObjectKind = "backup_plan"
	// Un pare-feu déclaré, lu en lecture seule.
	ObjectFirewall ObjectKind = "firewall"
	// Une cible restic (une machine qui lance rest-server en ajout seul), et
	// une sauvegarde restic d'une source vers elle.
	ObjectResticTarget ObjectKind = "restic_target"
	ObjectResticBackup ObjectKind = "restic_backup"
	// Une destination externe (un stockage S3 loué), et un environnement dont
	// la sauvegarde se coche.
	ObjectResticDestination ObjectKind = "restic_destination"
	ObjectEnvironment       ObjectKind = "environment"
	// La demande qu'un jeton dépose pour un verbe à confirmation.
	ObjectVerb ObjectKind = "verb"
	// Un passage d'apply : le fichier de l'annuaire confirmé, nommé par son
	// nom de fichier.
	ObjectManifest ObjectKind = "manifest"
	// Des modèles importés au catalogue.
	ObjectCatalog ObjectKind = "catalog"
	// Le journal lui-même : sa purge.
	ObjectAudit ObjectKind = "audit"
	// Un port que l'opérateur dit attendre sur une machine, une clé SSH qu'il
	// reconnaît : deux gestes qui font taire une alerte de sécurité (E2).
	ObjectExpectedPort ObjectKind = "expected_port"
	ObjectKnownSSHKey  ObjectKind = "known_ssh_key"
)

func ObjectKinds() []ObjectKind {
	return []ObjectKind{
		ObjectMachine, ObjectAgent, ObjectEnrollmentToken, ObjectProject, ObjectService, ObjectUnit, ObjectIgnoredKey, ObjectLink,
		ObjectProbe, ObjectHeartbeat, ObjectStatusComponent, ObjectIncident,
		ObjectChannel, ObjectMute, ObjectAlert, ObjectSettings, ObjectAuth,
		ObjectAPIToken, ObjectSecrets, ObjectAction,
		ObjectBackupKeyring, ObjectBackupDestination, ObjectBackupPlan,
		ObjectFirewall, ObjectVerb, ObjectResticTarget, ObjectResticBackup, ObjectResticDestination, ObjectEnvironment, ObjectManifest, ObjectCatalog, ObjectAudit,
		ObjectExpectedPort, ObjectKnownSSHKey,
	}
}

// LegacyObjectKinds sont les sortes d'objet que le MCP écrivait jusqu'au
// 21 octobre 2026, et la page de statut, devenue la publication d'un projet :
// lues, plus jamais écrites. Le journal est en ajout seul,
// on ne réécrit pas l'histoire, on la lit.
func LegacyObjectKinds() []ObjectKind {
	return []ObjectKind{"mcp", "mcp_token", "mcp_session", "status_page"}
}

// Action est « sorte d'objet.verbe » : la sorte se lit dans l'action, le
// verbe se traduit seul.
type Action string

const (
	MachineReenroll Action = "machine.reenroll"
	MachineDelete   Action = "machine.delete"
	// « Remplacer par cette machine » (R-E3-11) : la machine perdue, celle qui
	// prend sa place, les services passés de l'une à l'autre.
	MachineReplace Action = "machine.replace"
	// L'hôte Proxmox déclaré sur une machine, ou retiré d'elle. Le secret du
	// jeton n'y figure pas : seulement son identifiant.
	MachineProxmoxSet   Action = "machine.proxmox_set"
	MachineProxmoxUnset Action = "machine.proxmox_unset"
	// Un geste demandé sur un invité de l'hôte (démarrer, arrêter, instantané) :
	// le numéro, le geste et le run. Aucun secret : le jeton ne quitte pas l'hôte.
	MachineProxmoxGuest Action = "machine.proxmox_guest"
	// Le drapeau « à mettre à jour en dernier », posé ou retiré par l'opérateur.
	MachineUpdateLast Action = "machine.update_last"
	// Une machine priée de vérifier tout de suite les images de ses
	// conteneurs : la commande part à l'agent, rien d'autre n'est écrit.
	MachineUpdatesCheck Action = "machine.updates_check"
	// Le rôle de la machine, changé par l'opérateur.
	MachineRole Action = "machine.role"
	// Le type et l'hôte que l'opérateur a corrigés pour la machine.
	MachinePlacement Action = "machine.placement"
	// Le domaine de base et le nom public de la machine, posés, changés ou
	// retirés : la nouvelle valeur et l'ancienne (previous).
	MachineBaseDomain Action = "machine.base_domain"
	MachinePublicName Action = "machine.public_name"

	// L'agent est enrôlé (la machine créée ou retrouvée) ou révoqué : l'objet
	// est l'agent, nommé par sa machine. Avant la table agents, l'enrôlement
	// s'écrivait machine.enroll.
	AgentEnroll Action = "agent.enroll"
	AgentRevoke Action = "agent.revoke"

	EnrollmentTokenCreate Action = "enrollment_token.create" // #nosec G101 -- un nom, pas un secret.
	EnrollmentTokenCancel Action = "enrollment_token.cancel" // #nosec G101 -- un nom, pas un secret.

	ProjectCreate Action = "project.create"
	ProjectUpdate Action = "project.update"
	ProjectDelete Action = "project.delete"

	// Un environnement ajouté à un projet, ou retiré avec ses déclarations
	// (C2) : l'objet est l'environnement, le projet se lit dans les détails.
	EnvironmentCreate Action = "environment.create"
	EnvironmentDelete Action = "environment.delete"
	// Un environnement copié d'un autre (C2) : l'objet est la copie, la source
	// et les services copiés se lisent dans les détails.
	EnvironmentCopy Action = "environment.copy"

	ServiceCreate Action = "service.create"
	// Un modèle du catalogue déclaré comme service (catalog.install) : le
	// service est écrit par ServiceCreate, celle-ci dit d'où il vient.
	ServiceInstall Action = "service.install"
	ServiceUpdate  Action = "service.update"
	ServiceDelete  Action = "service.delete"
	// Le service rangé ailleurs, ou nulle part : rien ne bouge sur sa machine.
	ServiceMove Action = "service.move"
	// La prise en main (R-D1-1) : le dossier et le projet Compose se figent.
	ServiceManage Action = "service.manage"
	// « Rendre la main » (R-D1-1) : un service pris en main et pas encore
	// démarré redevient observé ; rien ne bouge sur sa machine.
	ServiceUnadopt Action = "service.unadopt"
	// La purge (R-D1-8) : le dossier effacé sur la machine, puis la
	// déclaration. La ligne garde le nom et la machine.
	ServicePurge Action = "service.purge"
	// La remise de la déclaration à l'instantané actif, refusée par l'annuaire
	// quand un retour arrière a clos la version (R-D2-4) : la déclaration reste.
	ServiceRestoreRefused Action = "service.restore_refused"
	// Une adresse ajoutée à un service ou retirée (R-D5-16).
	ServiceAddressAdd    Action = "service.address_add"
	ServiceAddressRemove Action = "service.address_remove"
	// ServiceAddressUpdate : la case « Ne pas indexer » (R-D5-20) ;
	// ServiceAddressProtect : le SSO ou l'utilisateur d'une adresse
	// (R-D5-21), jamais le mot de passe.
	ServiceAddressUpdate  Action = "service.address_update"
	ServiceAddressProtect Action = "service.address_protect"
	// Une version renommée : son rang et l'ancien nom dans les détails.
	ServiceReleaseLabel Action = "service.release_label"
	// Une version qui attendait une décision, gardée par une personne : elle
	// devient l'active (R-VIE-4). Son rang dans les détails.
	ServiceKeep Action = "service.keep"
	// La public_url héritée d'un service, effacée ou reprise en adresse par
	// une personne (D5, ARB-84) : le résultat, et l'hôte et le chemin de
	// l'ancienne valeur quand ils se lisent.
	ServicePublicURLSettle Action = "service.public_url_settle"

	UnitUpdatePolicy Action = "unit.update_policy"

	IgnoredKeyCreate Action = "ignored_key.create"
	IgnoredKeyDelete Action = "ignored_key.delete"

	LinkCreate Action = "link.create"
	LinkDelete Action = "link.delete"
	// Les trois gestes sur un lien déduit : confirmé (il devient déclaré),
	// écarté, rétabli.
	LinkConfirm Action = "link.confirm"
	LinkDismiss Action = "link.dismiss"
	LinkRestore Action = "link.restore"

	ProbeCreate Action = "probe.create"
	ProbeUpdate Action = "probe.update"
	ProbeDelete Action = "probe.delete"
	ProbePause  Action = "probe.pause"
	ProbeResume Action = "probe.resume"

	HeartbeatCreate          Action = "heartbeat.create"
	HeartbeatUpdate          Action = "heartbeat.update"
	HeartbeatDelete          Action = "heartbeat.delete"
	HeartbeatPause           Action = "heartbeat.pause"
	HeartbeatResume          Action = "heartbeat.resume"
	HeartbeatRegenerateToken Action = "heartbeat.regenerate_token" // #nosec G101 -- un nom, pas un secret.

	StatusComponentCreate Action = "status_component.create"
	StatusComponentUpdate Action = "status_component.update"
	StatusComponentDelete Action = "status_component.delete"

	IncidentOpen   Action = "incident.open"
	IncidentUpdate Action = "incident.update"
	IncidentPost   Action = "incident.post"
	IncidentDelete Action = "incident.delete"

	ChannelCreate Action = "channel.create"
	ChannelUpdate Action = "channel.update"
	ChannelDelete Action = "channel.delete"

	MuteCreate Action = "mute.create"
	MuteDelete Action = "mute.delete"

	AlertAcknowledge Action = "alert.acknowledge"

	SettingsUpdate Action = "settings.update"

	AuthEnable Action = "auth.enable"
	// Plus écrite depuis le retrait de « auth disable » (T02-08) : les lignes
	// d'avant se lisent et se traduisent encore.
	AuthDisable        Action = "auth.disable"
	AuthChangePassword Action = "auth.change_password" // #nosec G101 -- un nom, pas un secret.
	// Root refait le mot de passe, ou change le mode, par le canal local.
	AuthResetPassword Action = "auth.reset_password" // #nosec G101 -- un nom, pas un secret.
	AuthChangeMode    Action = "auth.change_mode"
	// Le code de première configuration tiré : l'échéance, jamais sa valeur.
	AuthSetupCodeIssue Action = "auth.setup_code_issue" // #nosec G101 -- un nom, pas un secret.
	// Le code à six chiffres posé, retiré par la personne, ou retiré par root
	// sur le canal local ; jamais son secret.
	AuthTOTPEnable  Action = "auth.totp_enable"
	AuthTOTPDisable Action = "auth.totp_disable"
	AuthTOTPReset   Action = "auth.totp_reset"
	// Root remet à zéro les échecs du compte sur le canal local (R-A2-16).
	AuthUnlock Action = "auth.unlock"
	// Une session de l'interface fermée par la personne connectée : la sienne,
	// une de la liste, ou toutes les autres.
	AuthCloseSession Action = "auth.close_session"

	APITokenCreate Action = "api_token.create" // #nosec G101 -- un nom, pas un secret.
	APITokenRevoke Action = "api_token.revoke" // #nosec G101 -- un nom, pas un secret.
	// La portée d'un jeton (ses machines, ses invités) remplacée.
	APITokenUpdate Action = "api_token.update" // #nosec G101 -- un nom, pas un secret.
	// Un jeton qui a tenté un verbe qu'il ne porte pas.
	APITokenDeny Action = "api_token.deny" // #nosec G101 -- un nom, pas un secret.
	// Les lectures d'un jeton, comptées par heure : une ligne par (jeton,
	// route, objet), jamais une par lecture (R-A4-18).
	APITokenRead Action = "api_token.read" // #nosec G101 -- un nom, pas un secret.

	SecretsForget Action = "secrets.forget" // #nosec G101 -- un nom, pas un secret.
	// La clé de chiffrement changée, chaque secret rescellé ; la clé qui
	// signe les ordres changée, puis la précédente retirée.
	SecretsRotate          Action = "secrets.rotate"            // #nosec G101 -- un nom, pas un secret.
	SecretsRotateServerKey Action = "secrets.rotate_server_key" // #nosec G101 -- un nom, pas un secret.
	SecretsFinishServerKey Action = "secrets.finish_server_key" // #nosec G101 -- un nom, pas un secret.

	// Un ordre écrit et signé, avant de partir vers l'agent ; refusé par
	// l'agent, avec sa raison.
	ActionOrder   Action = "action.order"
	ActionRefused Action = "action.refused"
	// L'agent est revenu à sa version d'avant, seul, parce que la nouvelle
	// n'a pas confirmé : l'acteur est l'agent de la machine. Aussi quand la
	// remise en état a échoué à son tour.
	ActionRolledBack Action = "action.rolled_back"

	// La phrase de passe n'est jamais écrite ici : seulement l'empreinte de
	// la clé qu'elle scelle.
	BackupKeyringCreate     Action = "backup_keyring.create"
	BackupKeyringReplace    Action = "backup_keyring.replace"
	BackupDestinationCreate Action = "backup_destination.create"
	BackupDestinationDelete Action = "backup_destination.delete"
	BackupPlanUpdate        Action = "backup_plan.update"
	BackupPlanDelete        Action = "backup_plan.delete"
	// Une sauvegarde lancée, par l'opérateur ou par la règle de la nuit.
	BackupPlanRun Action = "backup_plan.run"

	// Une cible restic posée ou retirée : l'adresse, le port et le dossier,
	// jamais un mot de passe. Une sauvegarde restic déclarée, changée, retirée
	// ou lancée (par l'opérateur ou la règle de la nuit) : la source, la cible
	// et ce qui part, jamais l'empreinte du mot de passe REST.
	ResticTargetSetup  Action = "restic_target.setup"
	ResticTargetRemove Action = "restic_target.remove"
	ResticBackupCreate Action = "restic_backup.create"
	ResticBackupUpdate Action = "restic_backup.update"
	ResticBackupDelete Action = "restic_backup.delete"
	// Une rétention baissée, après la saisie du nom de la sauvegarde : les
	// comptes d'avant et d'après.
	ResticBackupRetentionLower Action = "restic_backup.retention_lower"
	ResticBackupRun            Action = "restic_backup.run"
	// Le dépôt d'une sauvegarde vérifié par sa cible (restic.verify), à la
	// main ou par la règle de la nuit : jamais le mot de passe du dépôt.
	ResticBackupVerify Action = "restic_backup.verify"
	// Les sauvegardes parcourues dans l'explorateur : l'instantané et le
	// dossier lus, jamais un nom de fichier ni le mot de passe du dépôt.
	ResticBackupBrowse Action = "restic_backup.browse"
	// Une restauration lancée depuis l'écran ou par un jeton : l'instantané, le
	// chemin source et le chemin de destination, jamais un mot de passe.
	ResticBackupRestore Action = "restic_backup.restore"

	// Une destination externe créée, testée, retirée ; un service sorti de son
	// plan ou remis dedans ; la case de sauvegarde d'un environnement. Jamais
	// un identifiant, une clé ou un mot de passe : le nom, l'adresse, le seau,
	// les machines.
	ResticDestinationCreate  Action = "restic_destination.create"
	ResticDestinationTest    Action = "restic_destination.test"
	ResticDestinationDelete  Action = "restic_destination.delete"
	ResticDestinationExclude Action = "restic_destination.exclude"
	ResticDestinationInclude Action = "restic_destination.include"
	// Une machine source ajoutée à une destination, avec ses identifiants.
	ResticDestinationSourceAdd Action = "restic_destination.source_add"
	// La case « base » d'une destination : cochée ou décochée (R-E3-2).
	ResticDestinationDatabase Action = "restic_destination.database"
	EnvironmentBackupSet      Action = "environment.backup_set"

	// Un pare-feu déclaré, redéclaré ou retiré. Ni la clé ni le secret n'y
	// figurent : seulement l'hôte de l'API et si l'empreinte est épinglée.
	FirewallCreate Action = "firewall.create"
	FirewallUpdate Action = "firewall.update"
	FirewallDelete Action = "firewall.delete"

	// La demande d'un verbe à confirmation : déposée par un jeton, confirmée
	// ou refusée par l'opérateur, ou échue sans réponse. La confirmation
	// s'écrit avant le rejeu ; le geste rejoué s'écrit ensuite sous
	// l'opérateur, avec request_id.
	VerbRequest Action = "verb.request"
	VerbConfirm Action = "verb.confirm"
	VerbReject  Action = "verb.reject"
	VerbExpire  Action = "verb.expire"
	VerbLapse   Action = "verb.lapse"
	// Les demandes d'un jeton sont suspendues après trois refus d'une personne
	// en une heure (acteur : la personne du troisième refus), puis relancées.
	VerbSuspend Action = "verb.requests_suspend"
	VerbResume  Action = "verb.requests_resume"

	// Un passage d'apply confirmé, écrit avant ses objets, qui le citent par
	// apply_id : les empreintes du fichier et du plan, les comptes et le
	// nombre de signaux. Jamais le fichier ni le plan, qui peuvent porter un
	// secret.
	ManifestApply Action = "manifest.apply"

	// Une archive de modèles importée (R-D6-4) : son empreinte et les noms des
	// modèles rangés, jamais leurs textes.
	CatalogImport Action = "catalog.import"

	// Des lignes du journal purgées, écrite avant l'effacement : l'empreinte
	// de la dernière ligne effacée (last_deleted_hash) et leur nombre, pour
	// que la chaîne reste vérifiable.
	AuditPurge Action = "audit.purge"

	// Un port marqué attendu (la note, le port, la machine), ou remis parmi ce
	// qui se signale ; une clé reconnue (son nom, son empreinte), ou oubliée.
	// « Tout marquer attendu » écrit une ligne par port et par clé.
	ExpectedPortCreate Action = "expected_port.create"
	ExpectedPortDelete Action = "expected_port.delete"
	KnownSSHKeyCreate  Action = "known_ssh_key.create"
	KnownSSHKeyDelete  Action = "known_ssh_key.delete"
)

func Actions() []Action {
	return []Action{
		MachineReenroll, MachineDelete, MachineReplace, MachineProxmoxSet, MachineProxmoxUnset, MachineProxmoxGuest, MachineUpdateLast, MachineUpdatesCheck, MachineRole, MachinePlacement,
		MachineBaseDomain, MachinePublicName,
		AgentEnroll, AgentRevoke,
		EnrollmentTokenCreate, EnrollmentTokenCancel,
		ProjectCreate, ProjectUpdate, ProjectDelete, EnvironmentCreate, EnvironmentDelete, EnvironmentCopy,
		ServiceCreate, ServiceInstall, ServiceUpdate, ServiceDelete, ServiceMove, ServiceManage, ServiceUnadopt, ServicePurge, ServiceRestoreRefused, ServiceAddressAdd, ServiceAddressRemove, ServiceAddressUpdate, ServiceAddressProtect, ServiceReleaseLabel, ServiceKeep, ServicePublicURLSettle,
		UnitUpdatePolicy,
		IgnoredKeyCreate, IgnoredKeyDelete,
		LinkCreate, LinkDelete, LinkConfirm, LinkDismiss, LinkRestore,
		ProbeCreate, ProbeUpdate, ProbeDelete, ProbePause, ProbeResume,
		HeartbeatCreate, HeartbeatUpdate, HeartbeatDelete, HeartbeatPause, HeartbeatResume, HeartbeatRegenerateToken,
		StatusComponentCreate, StatusComponentUpdate, StatusComponentDelete,
		IncidentOpen, IncidentUpdate, IncidentPost, IncidentDelete,
		ChannelCreate, ChannelUpdate, ChannelDelete,
		MuteCreate, MuteDelete,
		AlertAcknowledge,
		SettingsUpdate,
		AuthEnable, AuthDisable, AuthChangePassword, AuthResetPassword, AuthChangeMode, AuthSetupCodeIssue,
		AuthTOTPEnable, AuthTOTPDisable, AuthTOTPReset, AuthUnlock, AuthCloseSession,
		APITokenCreate, APITokenUpdate, APITokenRevoke, APITokenDeny, APITokenRead,
		SecretsForget, SecretsRotate, SecretsRotateServerKey, SecretsFinishServerKey,
		ActionOrder, ActionRefused, ActionRolledBack,
		BackupKeyringCreate, BackupKeyringReplace, BackupDestinationCreate, BackupDestinationDelete,
		BackupPlanUpdate, BackupPlanDelete, BackupPlanRun,
		FirewallCreate, FirewallUpdate, FirewallDelete,
		VerbRequest, VerbConfirm, VerbReject, VerbExpire, VerbLapse, VerbSuspend, VerbResume,
		ResticTargetSetup, ResticTargetRemove, ResticBackupCreate, ResticBackupUpdate, ResticBackupDelete, ResticBackupRetentionLower, ResticBackupRun, ResticBackupVerify, ResticBackupBrowse, ResticBackupRestore,
		ResticDestinationCreate, ResticDestinationTest, ResticDestinationDelete, ResticDestinationExclude, ResticDestinationInclude, ResticDestinationSourceAdd, ResticDestinationDatabase,
		EnvironmentBackupSet, ManifestApply, CatalogImport, AuditPurge,
		ExpectedPortCreate, ExpectedPortDelete, KnownSSHKeyCreate, KnownSSHKeyDelete,
	}
}

// LegacyActions sont les actions que le MCP écrivait jusqu'au 21 octobre
// 2026, et celles des pages de statut avant qu'elles entrent dans le projet :
// lues, plus jamais écrites (voir LegacyObjectKinds).
func LegacyActions() []Action {
	return []Action{
		"mcp.enable", "mcp.disable", "mcp.regenerate_secret", "mcp.set_redirect_uris",
		"mcp_token.create", "mcp_token.revoke",
		"mcp_session.authorize", "mcp_session.deny", "mcp_session.revoke",
		"status_page.create", "status_page.update", "status_page.delete",
	}
}

// ObjectKind est la sorte d'objet que l'action vise.
func (a Action) ObjectKind() ObjectKind {
	kind, _, _ := strings.Cut(string(a), ".")
	return ObjectKind(kind)
}

// Verb est ce que l'action fait, sans l'objet : c'est ce que l'interface
// traduit.
func (a Action) Verb() string {
	_, verb, _ := strings.Cut(string(a), ".")
	return verb
}

// Verbs rend chaque verbe une fois, dans l'ordre des actions, les anciennes
// à la suite : une ancienne ligne se traduit encore.
func Verbs() []string {
	seen := map[string]bool{}
	verbs := []string{}
	for _, action := range append(Actions(), LegacyActions()...) {
		verb := action.Verb()
		if !seen[verb] {
			seen[verb] = true
			verbs = append(verbs, verb)
		}
	}
	return verbs
}

// Query choisit une page du journal, du plus récent au plus ancien. Before
// est l'identifiant sous lequel reprendre ; zéro part du plus récent.
type Query struct {
	Limit      int
	Before     int64
	ObjectKind ObjectKind
	ObjectID   string
	// ActorKind ne garde que ce genre d'acteur ; vide : tous.
	ActorKind ActorKind
	// Actor cherche un morceau de texte, sans casse ASCII, dans le nom du
	// jeton (actor_label), l'identifiant (actor_name) ou « pour qui »
	// (on_behalf_of) ; vide : tous.
	Actor string
	// ActorName ne garde que cet identifiant d'acteur, à l'identique (le
	// jeton d'un filtre d'activité) ; vide : tous.
	ActorName string
	// Except écarte cette action (les lectures comptées, que l'activité des
	// jetons ne montre pas) ; vide : aucune.
	Except Action
}

// isForbiddenDetail dit si un nom de détail porte un secret. Un nom qui finit
// par l'un d'eux (« webhook_url », « client_secret ») l'est aussi ;
// « token_id » ou « password_changed » ne le sont pas.
func isForbiddenDetail(name string) bool {
	for _, forbidden := range []string{"password", "passphrase", "token", "secret", "url"} {
		if name == forbidden || strings.HasSuffix(name, "_"+forbidden) {
			return true
		}
	}
	return false
}
