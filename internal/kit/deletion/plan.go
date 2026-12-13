package deletion

import "fmt"

// Kind est ce qu'une ligne du plan compte ou nomme ; le front en tire le
// libellé (deletion.kind_<genre>).
type Kind string

const (
	// Ce qui retient : des objets déclarés, nommés un par un.
	KindDeclaredServices Kind = "declared_services"
	KindProbes           Kind = "probes"
	KindHeartbeats       Kind = "heartbeats"
	KindComponents       Kind = "components"
	// La machine qui reçoit les sauvegardes : retirée, elles n'auraient plus
	// où aller.
	KindBackupDestinations Kind = "backup_destinations"
	// La machine qui produit la sauvegarde d'un plan : retirée, le plan
	// n'aurait plus de source.
	KindBackupPlans Kind = "backup_plans"
	// Une destination externe retirée : ses sauvegardes d'office partent, ses
	// dépôts restent chez le fournisseur, que Kagu n'efface jamais.
	KindExternalBackups      Kind = "external_backups"
	KindExternalRepositories Kind = "external_repositories"
	// Les services déployés d'un projet : non rangés, ils perdraient leur
	// chez-lui (R-C1-2).
	KindDeployedServices Kind = "deployed_services"
	// Les services d'un environnement qui ont quitté « declared » : un
	// déploiement les a écrits sur une machine, leur déclaration ne part pas
	// avec l'environnement (R-C2-10).
	KindStartedServices Kind = "started_services"
	// Les services d'un projet qui, non rangés, porteraient le nom d'un autre
	// service de leur machine (R-C1-3).
	KindNameClashes Kind = "name_clashes"
	// Le dossier d'un service géré ou libre sur sa machine : la déclaration
	// ne part pas sans lui, c'est Retirer puis Purger qui l'efface.
	KindFolders Kind = "folders"

	// Ce qui part avec l'objet, ou s'en détache : des lignes comptées.
	KindAgents           Kind = "agents"
	KindEnrollmentTokens Kind = "enrollment_tokens"
	KindMachineSamples   Kind = "machine_samples"
	KindMachineNetworks  Kind = "machine_networks"
	KindMachineVolumes   Kind = "machine_volumes"
	KindContainers       Kind = "containers"
	KindContainerEvents  Kind = "container_events"
	KindImageChecks      Kind = "image_checks"
	KindSSHKeys          Kind = "ssh_keys"
	KindSystemdUnits     Kind = "systemd_units"
	// L'hôte Proxmox déclaré sur la machine part avec elle ; les VM d'un autre
	// hôte qui lui étaient rapprochées restent, sans le lien.
	KindProxmoxHosts   Kind = "proxmox_hosts"
	KindProxmoxLinks   Kind = "proxmox_links"
	KindIgnoredKeys    Kind = "ignored_keys"
	KindSilences       Kind = "silences"
	KindProbeResults   Kind = "probe_results"
	KindProbeDays      Kind = "probe_days"
	KindHeartbeatPings Kind = "heartbeat_pings"
	KindHeartbeatRuns  Kind = "heartbeat_runs"
	KindUnits          Kind = "units"
	KindMembers        Kind = "members"
	KindAlerts         Kind = "alerts"
	KindProjectLinks   Kind = "project_links"
	KindIncidentLinks  Kind = "incident_links"
	// La place du proxy sur sa machine : la purger la rend, et les réseaux de
	// proxy des services exposés perdent leur proxy jusqu'au redéploiement
	// (R-D5-15, R-D5-18).
	KindProxySeat Kind = "proxy_seat"
	// La page publique d'un projet, qui répond 404 une fois le projet supprimé.
	KindPublications Kind = "publications"
)

// Kinds rend la liste fermée : chaque genre a son libellé dans les catalogues.
func Kinds() []Kind {
	return []Kind{
		KindDeclaredServices, KindProbes, KindHeartbeats, KindComponents, KindBackupDestinations, KindBackupPlans,
		KindExternalBackups, KindExternalRepositories, KindDeployedServices, KindStartedServices, KindNameClashes, KindFolders,
		KindAgents, KindEnrollmentTokens, KindMachineSamples, KindMachineNetworks, KindMachineVolumes, KindContainers,
		KindContainerEvents, KindImageChecks, KindSSHKeys, KindSystemdUnits, KindProxmoxHosts, KindProxmoxLinks, KindIgnoredKeys, KindSilences,
		KindProbeResults, KindProbeDays, KindHeartbeatPings, KindHeartbeatRuns,
		KindUnits, KindMembers, KindAlerts, KindProjectLinks, KindIncidentLinks, KindProxySeat, KindPublications,
	}
}

// Object est un objet déclaré qui retient la suppression : l'opérateur doit
// le supprimer ou le détacher d'abord.
type Object struct {
	ID   string
	Name string
}

// Blocker est un genre d'objets qui retient la suppression, avec chacun d'eux.
type Blocker struct {
	Kind    Kind
	Objects []Object
}

// Count est un genre de lignes emportées ou détachées, et leur nombre.
type Count struct {
	Kind  Kind
	Count int
}

// Plan dit ce qu'une suppression ferait. Tant qu'il a un bloqueur, rien ne
// part. Seuls les genres non vides y figurent.
type Plan struct {
	Blockers []Blocker
	Removes  []Count
	Detaches []Count
}

func (p Plan) IsBlocked() bool {
	return len(p.Blockers) > 0
}

// Block ajoute les objets qui retiennent, s'il y en a.
func (p *Plan) Block(kind Kind, objects []Object) {
	if len(objects) > 0 {
		p.Blockers = append(p.Blockers, Blocker{Kind: kind, Objects: objects})
	}
}

// Remove ajoute ce qui part avec l'objet, s'il y en a.
func (p *Plan) Remove(kind Kind, count int) {
	if count > 0 {
		p.Removes = append(p.Removes, Count{Kind: kind, Count: count})
	}
}

// Detach ajoute ce qui reste mais perd son lien vers l'objet, s'il y en a.
func (p *Plan) Detach(kind Kind, count int) {
	if count > 0 {
		p.Detaches = append(p.Detaches, Count{Kind: kind, Count: count})
	}
}

// RefusedError est le refus d'une suppression bloquée : la raison est le
// refus du domaine (sa clé), le plan dit ce qui retient.
type RefusedError struct {
	Plan   Plan
	Reason error
}

func (e *RefusedError) Error() string {
	return e.Reason.Error()
}

// Unwrap rend le refus du domaine : errors.Is le reconnaît, refusal.KeyOf y
// lit la clé.
func (e *RefusedError) Unwrap() error {
	return e.Reason
}

// Refuse rend le refus d'un plan bloqué, nil sinon. reasons donne le refus
// que le domaine déclare pour chaque genre qui peut le retenir : la clé
// rendue est celle du premier bloqueur. Un genre sans refus déclaré est une
// faute du code, pas un refus : l'erreur n'a pas de clé.
func Refuse(plan Plan, reasons map[Kind]error) error {
	if !plan.IsBlocked() {
		return nil
	}
	first := plan.Blockers[0].Kind
	reason, declared := reasons[first]
	if !declared {
		reason = fmt.Errorf("deletion blocked by %s, which has no declared refusal", first)
	}
	return &RefusedError{Plan: plan, Reason: reason}
}
