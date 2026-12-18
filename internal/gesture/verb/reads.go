package verb

import (
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Les lectures de niveau 0 (R-A4-2) ouvertes aux jetons : ce que le MCP sert
// à un agent IA. Toute autre route d'opérateur est fermée à un jeton : la
// liste est blanche, une route ajoutée plus tard ne s'y trouve pas. Chacune
// dit ses champs de tiers, que le serveur marque dans la réponse à un jeton
// (R-A4-15), et son filtre de portée (R-A4-17). Les secrets des réponses sont
// masqués pour un jeton (apiTokenFrom, internal/edge/server).
func init() {
	for _, reading := range []Reading{
		{ID: "session.read", Route: "GET /api/session", Token: true, OwnText: true, Filter: FilterNone},
		// Un compte : un jeton limité compte ce que sa portée voit (countsInReach).
		{ID: "counts.read", Route: "GET /api/counts", Token: true, OwnText: true, Filter: FilterEnvironment, ByHandler: true},
		{
			ID: "machine.list", Route: "GET /api/machines", Token: true, Filter: FilterMachine,
			ThirdParty: machineText("machines[]."),
			Rows:       []Rows{{Path: "machines[]", Machine: "id"}},
		},
		{
			ID: "machine.read", Route: "GET /api/machines/{id}", Token: true, Filter: FilterMachine, Subject: "machine",
			ThirdParty: slices.Concat(machineText(""), texts(untrusted.CommandOutput, "arrival[].detail")),
		},
		// Le graphe des réseaux Docker : conteneurs, réseaux et liens d'une
		// machine, que la portée par service ne découpe pas encore.
		{
			ID: "machine.network.read", Route: "GET /api/machines/{id}/network", Token: true, Filter: FilterEnvironment, Unscoped: true,
			ThirdParty: slices.Concat(containerText("containers[]."),
				texts(untrusted.ContainerName, "groups[].name"),
				texts(untrusted.HostName, "engine.version", "engine.api_version")),
		},
		{
			ID: "machine.resources.read", Route: "GET /api/machines/{id}/resources", Token: true, Filter: FilterMachine, Subject: "machine",
			ThirdParty: texts(untrusted.HostName, "sample.disks[].mount_point", "sample.disks[].device"),
		},
		// Les invités d'un hôte Proxmox se jugent par leur numéro (portée
		// des invités), que la lecture ne découpe pas encore.
		{
			ID: "machine.proxmox.read", Route: "GET /api/machines/{id}/proxmox", Token: true, Filter: FilterMachine, Unscoped: true,
			ThirdParty: texts(untrusted.HostName, "node", "guests[].name", "guests[].node", "guests[].last_backup_storage", "storages[].node", "storages[].name", "backup_blind_storages[]"),
		},
		{
			ID: "machine.exposure.read", Route: "GET /api/machines/{id}/exposure", Token: true, Filter: FilterMachine, Subject: "machine",
			ThirdParty: texts(untrusted.HostName, "ports[].account", "ssh.accounts[].name", "ssh.accounts[].keys[].comment", "ssh.accounts[].keys[].file", "ssh.accounts[].keys[].options[]"),
		},
		{
			ID: "machine.maintenance.read", Route: "GET /api/machines/{id}/maintenance", Token: true, Filter: FilterMachine, Subject: "machine",
			ThirdParty: texts(untrusted.SystemdUnit, "packages[].name", "packages[].from", "packages[].to", "kernel_running", "kernel_installed"),
		},
		{
			ID: "machine.diagnosis.read", Route: "GET /api/machines/{id}/diagnosis", Token: true, Filter: FilterMachine, Subject: "machine", Counted: true,
			ThirdParty: slices.Concat(
				texts(untrusted.HostName, "subject.hostname.text", "subject.os.text", "subject.agent_version.text"),
				texts(untrusted.CommandOutput, "orders.runs[].output.lines[].text", "orders.runs[].reason"),
				texts(untrusted.HostName, "disk.mounts[].mount_point"),
			),
		},
		{
			ID: "service.diagnosis.read", Route: "GET /api/services/{id}/diagnosis", Token: true, Filter: FilterEnvironment, Subject: "service", Counted: true,
			ThirdParty: slices.Concat(
				texts(untrusted.CommandOutput, "gesture.run.output.lines[].text", "gesture.run.reason", "gesture.failure.output.lines[].text", "gesture.failure.reason", "gesture.steps[].detail", "orders.runs[].output.lines[].text", "orders.runs[].reason", "version.reason"),
				texts(untrusted.ContainerLog, "logs.captures[].lines[]"),
				texts(untrusted.ContainerName, "logs.captures[].unit"),
				texts(untrusted.ReleaseLabel, "version.label"),
			),
		},
		// Le jeton d'enrôlement n'a pas encore de machine : rien à juger
		// contre la portée.
		{
			ID: "enrollment.progress.read", Route: "GET /api/machines/tokens/{id}/progress", Token: true, Filter: FilterMachine, Unscoped: true,
			ThirdParty: texts(untrusted.CommandOutput, "steps[].detail"),
		},
		{
			ID: "firewall.list", Route: "GET /api/firewalls", Token: true, Filter: FilterNone,
			ThirdParty: texts(untrusted.LeaseName, "firewalls[].version"),
		},
		{
			ID: "firewall.read", Route: "GET /api/firewalls/{id}", Token: true, Filter: FilterNone,
			ThirdParty: texts(untrusted.LeaseName, "version", "gateways[].name"),
		},
		{
			ID: "firewall.rules.read", Route: "GET /api/firewalls/{id}/rules", Token: true, Filter: FilterNone,
			ThirdParty: texts(untrusted.LeaseName, "rules[].description", "rules[].interface", "rules[].source", "rules[].source_port", "rules[].destination", "rules[].destination_port"),
		},
		{
			ID: "firewall.interfaces.read", Route: "GET /api/firewalls/{id}/interfaces", Token: true, Filter: FilterNone,
			ThirdParty: texts(untrusted.LeaseName, "interfaces[].name", "interfaces[].device", "interfaces[].role"),
		},
		{
			ID: "firewall.leases.read", Route: "GET /api/firewalls/{id}/leases", Token: true, Filter: FilterMachine,
			ThirdParty: texts(untrusted.LeaseName, "leases[].hostname", "leases[].interface"),
			Rows:       []Rows{{Path: "leases[]", Machine: "machine.id"}},
		},
		{
			ID: "firewall.flows.read", Route: "GET /api/firewalls/{id}/flows", Token: true, Filter: FilterNone,
			ThirdParty: flowText(),
		},
		{
			ID: "container.list", Route: "GET /api/containers", Token: true, Filter: FilterEnvironment,
			ThirdParty: slices.Concat(containerText("containers[]."),
				texts(untrusted.HostName, "engines[].version", "engines[].api_version")),
			Rows: []Rows{
				{Path: "containers[]", Machine: "machine_id", Service: "declared_service_id"},
				{Path: "engines[]", Machine: "machine_id"},
			},
		},
		{
			ID: "container.read", Route: "GET /api/containers/{id}", Token: true, Filter: FilterEnvironment, Subject: "container",
			ThirdParty: slices.Concat(containerText("container."),
				texts(untrusted.HostName, "engine.version", "engine.api_version"),
				texts(untrusted.ContainerLog, "transitions[].snippet"),
				texts(untrusted.ContainerName, "directory.label_service", "directory.label_unit", "directory.key_value")),
		},
		// Les journaux d'un conteneur : du texte que des tiers ont écrit. La
		// case se coche exprès, « la lecture » ne la donne pas (R-A4-2).
		{
			ID: LogsRead, Route: "GET /api/containers/{id}/logs", Token: true, Box: true, Counted: true,
			Label: "api_token.read_logs_read", Summary: "api_token.read_logs_read_text",
			Filter: FilterEnvironment, Subject: "container",
			ThirdParty: texts(untrusted.ContainerLog, "lines[].text"),
		},
		{
			ID: "service.list", Route: "GET /api/directory/services", Token: true, OwnText: true, Filter: FilterEnvironment,
			Rows: []Rows{{Path: "services[]", Machine: "machine_id", Service: "id", Environment: "environment_id"}},
		},
		// Les conteneurs sans service se rattachent à une machine : la
		// liste mêle les deux portées.
		{
			ID: "directory.gaps.read", Route: "GET /api/directory/gaps", Token: true, Filter: FilterEnvironment, Unscoped: true,
			ThirdParty: texts(untrusted.ContainerName, "services[].units[].containers[].name", "services[].units[].containers[].image", "undeclared[].key_value", "undeclared[].project", "undeclared[].compose_service", "undeclared[].containers[].name", "undeclared[].containers[].image", "undeclared[].containers[].compose_service", "undeclared[].containers[].label_service", "undeclared[].containers[].label_unit"),
		},
		// Un document YAML, pas du JSON : l'encodeur ne l'ouvre pas, et une
		// portée limitée ne le reçoit pas.
		{ID: "manifest.export", Route: "GET /api/manifest/export", Token: true, OwnText: true, Filter: FilterEnvironment, Unscoped: true, Counted: true},
		{
			ID: "service.releases.list", Route: "GET /api/directory/services/{id}/releases", Token: true, Filter: FilterEnvironment, Subject: "service",
			ThirdParty: releaseText("releases[]."),
		},
		{
			ID: "service.release.read", Route: "GET /api/directory/services/{id}/releases/{number}", Token: true, Filter: FilterEnvironment, Subject: "service",
			ThirdParty: releaseText(""),
		},
		{
			// Un nom non déclaré est lu par l'agent dans le .env de la machine :
			// texte de tiers. Un nom déclaré par la personne reste en clair.
			ID: "service.variables.read", Route: "GET /api/directory/services/{id}/variables", Token: true, Filter: FilterEnvironment, Subject: "service",
			ThirdParty: textsWhere(untrusted.HostName, "state=undeclared", "variables[].name"),
		},
		{ID: "service.files.list", Route: "GET /api/directory/services/{id}/files", Token: true, OwnText: true, Filter: FilterEnvironment, Subject: "service"},
		{ID: "service.file.read", Route: "GET /api/directory/services/{id}/files/{unit}/{name...}", Token: true, OwnText: true, Filter: FilterEnvironment, Subject: "service"},
		{
			ID: "job.list", Route: "GET /api/jobs", Token: true, OwnText: true, Filter: FilterMachine,
			Rows: []Rows{{Path: "jobs[]", Machine: "machine_id"}},
		},
		{
			ID: "job.read", Route: "GET /api/jobs/{id}", Token: true, Filter: FilterMachine, Subject: "heartbeat",
			ThirdParty: texts(untrusted.CommandOutput, "runs[].payload"),
		},
		// Les jours d'une sonde sont une table par identifiant de sonde,
		// que la portée ne découpe pas encore.
		{
			ID: "probe.list", Route: "GET /api/probes", Token: true, Filter: FilterMachine, Unscoped: true,
			ThirdParty: texts(untrusted.ProbeResponse, "probes[].certificate.subject", "probes[].certificate.issuer"),
		},
		{
			ID: "probe.read", Route: "GET /api/probes/{id}", Token: true, Filter: FilterMachine, Subject: "probe",
			ThirdParty: texts(untrusted.ProbeResponse, "probe.certificate.subject", "probe.certificate.issuer"),
		},
		// Un projet se juge par tous ses environnements : la liste imbriquée
		// n'est pas découpée encore.
		{ID: "project.read", Route: "GET /api/projects", Token: true, OwnText: true, Filter: FilterEnvironment, Unscoped: true},
		{ID: "environment.read", Route: "GET /api/environments/{id}", Token: true, OwnText: true, Filter: FilterEnvironment, Subject: "environment"},
		{ID: "directory.project.list", Route: "GET /api/directory/projects", Token: true, OwnText: true, Filter: FilterEnvironment, Unscoped: true},
		{ID: "directory.project.read", Route: "GET /api/directory/projects/{id}", Token: true, OwnText: true, Filter: FilterEnvironment, Subject: "project"},
		// Les composants et les incidents mêlent des objets de toute sorte.
		{ID: "status.components.list", Route: "GET /api/status/components", Token: true, OwnText: true, Filter: FilterEnvironment, Unscoped: true},
		{ID: "status.incidents.list", Route: "GET /api/status/incidents", Token: true, OwnText: true, Filter: FilterEnvironment, Unscoped: true},
		{
			ID: "alert.list", Route: "GET /api/alerts", Token: true, Filter: FilterMachine,
			ThirdParty: alertText("alerts[]."),
			// La liste et ses comptes se jugent ensemble (listAlerts).
			ByHandler: true,
		},
		{
			ID: "alert.read", Route: "GET /api/alerts/{id}", Token: true, Filter: FilterMachine,
			ThirdParty: alertText("alert."),
			Rows:       []Rows{{Machine: "alert.machine_id", Service: "alert.service_id"}},
		},
		{ID: "alert.channels.list", Route: "GET /api/alerts/channels", Token: true, OwnText: true, Filter: FilterNone},
		// La liste « à traiter » (R-G1-11) : un jeton la lit sans la porte, sans
		// les demandes ni les adresses, et dans sa portée (attentionInReach).
		// Le nom d'un objet d'alerte (un conteneur) est écrit par un tiers : il sort marqué.
		{ID: "attention.list", Route: "GET /api/attention", Token: true, ThirdParty: objectNameText("groups[].lines[].", "type"), Filter: FilterEnvironment, ByHandler: true},
		{
			ID: "audit.read", Route: "GET /api/audit", Token: true, Filter: FilterEnvironment,
			ThirdParty: slices.Concat(
				texts(untrusted.TokenDeclared, "events[].details.on_behalf_of"),
				texts(untrusted.HostName, "events[].details.hostname", "events[].details.from"),
				texts(untrusted.ReleaseLabel, "events[].details.label", "events[].details.previous_label"),
				texts(untrusted.CommandOutput, "events[].details.reason"),
			),
			// Une ligne sans objet de portée (une connexion, un réglage) n'est
			// rendue qu'à un jeton sans limite.
			Rows: []Rows{{Path: "events[]", Kind: "object_kind", Object: "object_id"}},
		},
		{
			ID: "actions.list", Route: "GET /api/actions", Token: true, Filter: FilterEnvironment,
			ThirdParty: texts(untrusted.CommandOutput, "runs[].output[].line", "runs[].reason"),
			Rows:       []Rows{{Path: "runs[]", Machine: "machine_id", Service: "service_id"}},
		},
		// Un run seul : sa sortie, sa raison et le détail de ses étapes sont
		// écrits par l'agent (ARB-305), sa version porte les textes de
		// service.release.read (ARB-386). Le handler juge le run contre la
		// portée (runInReach).
		{
			ID: "run.read", Route: "GET /api/actions/{id}", Token: true, Filter: FilterEnvironment, ByHandler: true,
			ThirdParty: slices.Concat(texts(untrusted.CommandOutput, "run.output[].line", "run.reason", "steps[].detail"), releaseText("release.")),
		},
		{
			ID: "agent.updates.read", Route: "GET /api/agent-updates", Token: true, Filter: FilterMachine,
			ThirdParty: texts(untrusted.HostName, "machines[].version"),
			Rows:       []Rows{{Path: "machines[]", Machine: "machine_id"}},
		},
		// Les sources, les cibles et les environnements d'une sauvegarde se
		// jugent par la machine ou par le service selon la ligne : pas encore
		// découpés.
		{
			ID: "backup.overview.read", Route: "GET /api/backups/overview", Token: true, Filter: FilterEnvironment, Unscoped: true,
			ThirdParty: slices.Concat(
				texts(untrusted.ContainerName, "sources[].name", "sources[].used_by[]", "sources[].parts[].name", "sources[].protections[].parts[].name", "sources[].protections[].runs[].parts[].name"),
				texts(untrusted.HostName, "targets[].version", "targets[].node", "targets[].type", "targets[].holds[]", "targets[].dir", "machines[].os", "machines[].arch"),
			),
		},
		{
			ID: "backup.runs.list", Route: "GET /api/backups/runs", Token: true, Filter: FilterMachine, Unscoped: true,
			ThirdParty: texts(untrusted.ContainerName, "runs[].source"),
		},
		{ID: "token.verbs.read", Route: "GET /api/token/verbs", Token: true, OwnText: true, Filter: FilterNone},
		// Le registre des gestes : ce que le serveur sait des gestes, que le
		// client d'un jeton lit au lieu de le recopier (R-G2-5). Les champs de
		// tiers qu'il décrit ne sont pas des textes de tiers : le texte est celui
		// du registre et du catalogue.
		{ID: "gestures.read", Route: "GET /api/gestures", Token: true, OwnText: true, Filter: FilterNone},
		// « Vérifier » une adresse : la lecture par POST rend ce que la sonde a
		// reçu du service, un texte de tiers (D5, R-D5-7).
		{
			ID: "service.address.check", Route: "POST /api/directory/services/{id}/addresses/actions/check", Token: true, Filter: FilterEnvironment, Subject: "service", Egress: true,
			ThirdParty: texts(untrusted.ProbeResponse, "addresses[].verdict.answer.received"),
		},
		// Le catalogue : les textes d'un modèle importé sont ceux d'un tiers
		// (D6, R-D6-13) ; ceux d'un modèle officiel, signés avec la version,
		// ne le sont pas.
		{
			ID: "catalog.list", Route: "GET /api/catalog", Token: true, Filter: FilterNone,
			ThirdParty: textsWhere(untrusted.ModelText, "source=import", "models[].title", "models[].summary"),
		},
		{
			ID: "catalog.model.read", Route: "GET /api/catalog/{name}", Token: true, Filter: FilterNone,
			ThirdParty: slices.Concat(
				textsWhere(untrusted.ModelText, "source=import", "title", "summary"),
				textsWhere(untrusted.ModelText, "/source=import", "adds.units[].name", "adds.units[].image", "adds.folders[]", "adds.variables.drawn[]", "adds.variables.asked[]"),
			),
		},
	} {
		Default.MustRegisterRead(reading)
	}
}

// Les lectures de niveau 0 fermées aux jetons, chacune avec sa raison : une
// lecture inscrite sans la liste de ses champs venus d'ailleurs (R-A4-15)
// reste fermée jusqu'à ce que ses champs soient marqués.
func init() {
	const (
		unlisted      = "api_token.read_reason_unlisted"
		access        = "api_token.read_reason_access"
		closedGesture = "api_token.read_reason_closed_gesture"
		unscoped      = "api_token.read_reason_unscoped"
	)
	for _, reading := range []Reading{
		{ID: "machine.delete_plan.read", Route: "GET /api/machines/{id}/delete-plan", Reason: closedGesture},
		{ID: "machine.agent_update.read", Route: "GET /api/machines/{id}/agent-update", Reason: unlisted},
		{ID: "agent.migration.read", Route: "GET /api/agent-migration", Reason: unlisted},
		{ID: "machine.thresholds.read", Route: "GET /api/machines/{id}/thresholds", Reason: unlisted},
		{ID: "machine.storage.read", Route: "GET /api/machines/{id}/storage", Reason: unlisted},
		{ID: "machine.resources.history.read", Route: "GET /api/machines/{id}/resources/history", Reason: unlisted},
		{ID: "resources.list", Route: "GET /api/resources", Reason: unlisted},
		{ID: "machine.containers.list", Route: "GET /api/machines/{id}/containers", Reason: unlisted},
		{ID: "machine.probes.list", Route: "GET /api/machines/{id}/probes", Reason: unlisted},
		{ID: "machine.ssh_keys.list", Route: "GET /api/machines/{id}/ssh-keys", Reason: unlisted},
		{ID: "machine.systemd_units.list", Route: "GET /api/machines/{id}/systemd-units", Reason: unlisted},
		{ID: "ssh_keys.list", Route: "GET /api/ssh-keys", Reason: unlisted},
		{ID: "network.read", Route: "GET /api/network", Reason: unlisted},
		{ID: "container.transitions.read", Route: "GET /api/containers/{id}/transitions", Reason: unlisted},
		// Le flux des journaux : du texte de tiers, comme la case logs.read.
		{ID: "logs.stream", Route: "GET /api/containers/{id}/logs/stream", Reason: unlisted},
		{ID: "service.read", Route: "GET /api/directory/services/{id}", Reason: unlisted},
		{ID: "service.delete_plan.read", Route: "GET /api/directory/services/{id}/delete-plan", Reason: closedGesture},
		{ID: "service.links.read", Route: "GET /api/directory/services/{id}/links", Reason: unlisted},
		{ID: "service.deploy_plan.read", Route: "GET /api/directory/services/{id}/deploy-plan", Reason: closedGesture},
		// Ce que la mise à jour du modèle d'un service changerait (T11-14) : lecture de session comme le plan de déploiement.
		{ID: "service.model_update.read", Route: "GET /api/directory/services/{id}/model-update", Reason: closedGesture},
		// Une lecture par POST (D5) : elle juge un nom sans rien écrire.
		{ID: "machine.base_domain.check", Route: "POST /api/machines/{id}/actions/check-base-domain", Reason: unlisted},
		// Quatre autres lectures par POST : elles essaient sans rien décider.
		// Relire l'hôte Proxmox ne fait que rafraîchir ce qui en est observé ;
		// lire un certificat, essayer un canal ou le relais de courriel
		// n'écrivent rien et ne s'écrivent pas au journal.
		{ID: "machine.proxmox.refresh", Route: "POST /api/machines/{id}/actions/refresh-proxmox", Reason: unlisted},
		{ID: "certificate.inspect", Route: "POST /api/certificate/inspect", Reason: unlisted},
		{ID: "alert.channel.test", Route: "POST /api/alerts/channels/{id}/actions/test", Reason: closedGesture},
		{ID: "settings.mail.test", Route: "POST /api/settings/mail/actions/test", Reason: closedGesture},
		{ID: "directory.address_proposal.read", Route: "GET /api/directory/address-proposal", Reason: unscoped},
		{ID: "environment.delete_plan.read", Route: "GET /api/environments/{id}/delete-plan", Reason: closedGesture},
		// Le plan de copie : champs venus d'ailleurs sans liste ; le geste, lui, est ouvert (niveau 1).
		{ID: "environment.copy_plan.read", Route: "GET /api/environments/{id}/copy-plan", Reason: unlisted},
		{ID: "directory.project.delete_plan.read", Route: "GET /api/directory/projects/{id}/delete-plan", Reason: closedGesture},
		{ID: "directory.placement_choices.read", Route: "GET /api/directory/placement-choices", Reason: unlisted},
		{ID: "directory.proposed_port.read", Route: "GET /api/directory/proposed-port", Reason: unscoped},
		{ID: "directory.proposal.read", Route: "GET /api/directory/proposal", Reason: unlisted},
		{ID: "manifest.applies.list", Route: "GET /api/manifest/applies", Reason: unlisted},
		{ID: "manifest.apply.read", Route: "GET /api/manifest/applies/{id}", Reason: unlisted},
		{ID: "probe.delete_plan.read", Route: "GET /api/probes/{id}/delete-plan", Reason: closedGesture},
		{ID: "job.delete_plan.read", Route: "GET /api/jobs/{id}/delete-plan", Reason: closedGesture},
		{ID: "status.component.read", Route: "GET /api/status/components/{id}", Reason: unlisted},
		{ID: "status.component.delete_plan.read", Route: "GET /api/status/components/{id}/delete-plan", Reason: closedGesture},
		{ID: "status.incident.read", Route: "GET /api/status/incidents/{id}", Reason: unlisted},
		{ID: "first_steps.read", Route: "GET /api/first-steps", Reason: unlisted},
		{ID: "alert.channel.read", Route: "GET /api/alerts/channels/{id}", Reason: unlisted},
		{ID: "alert.mutes.list", Route: "GET /api/alerts/mutes", Reason: unlisted},
		{ID: "verb_requests.list", Route: "GET /api/verb-requests", Reason: closedGesture},
		{ID: "settings.api_tokens.list", Route: "GET /api/settings/api-tokens", Reason: access},
		// Ce que les jetons ont fait : un jeton ne lit pas ce que les autres ont fait (G2, R-G2-4).
		{ID: "agents.activity.read", Route: "GET /api/agents/activity", Reason: access},
		{ID: "settings.mcp.read", Route: "GET /api/settings/mcp", Reason: access},
		{ID: "settings.thresholds.read", Route: "GET /api/settings/thresholds", Reason: unlisted},
		{ID: "settings.reminder.read", Route: "GET /api/settings/reminder", Reason: unlisted},
		{ID: "settings.lifecycle.read", Route: "GET /api/settings/lifecycle", Reason: unlisted},
		{ID: "settings.mail.read", Route: "GET /api/settings/mail", Reason: unlisted},
		{ID: "auth.read", Route: "GET /api/auth", Reason: access},
		{ID: "auth.sessions.list", Route: "GET /api/auth/sessions", Reason: access},
		{ID: "auth.totp.proposal.read", Route: "GET /api/auth/totp/proposal", Reason: access},
		{ID: "audit.forwarding.read", Route: "GET /api/audit/forwarding", Reason: unlisted},
		{ID: "agent.server_key.read", Route: "GET /api/agents/server-key", Reason: unlisted},
		{ID: "backups.list", Route: "GET /api/backups", Reason: unlisted},
		// T08-04 : le formulaire d'installation d'un modèle et son icône, même raison.
		{ID: "catalog.assistant.read", Route: "GET /api/catalog/{name}/assistant", Reason: unlisted},
		{ID: "catalog.icon.read", Route: "GET /api/catalog/{name}/icon", Reason: unlisted},
		{ID: "backup.external_destination.delete_plan.read", Route: "GET /api/backups/external-destinations/{id}/delete-plan", Reason: closedGesture},
		// Les étapes d'une restauration en place, geste de niveau 3 (R-SAUV-4).
		{ID: "restic.restoration.steps.read", Route: "GET /api/machines/{id}/restic-backups/{backup}/restorations/{subject}", Reason: closedGesture},
	} {
		Default.MustRegisterRead(reading)
	}
}

// texts liste des chemins de réponse qui portent la même source.
func texts(source untrusted.Source, paths ...string) []ThirdPartyField {
	return textsWhere(source, "", paths...)
}

// textsWhere est texts, pour les objets que la condition (ThirdPartyField.Where)
// retient.
func textsWhere(source untrusted.Source, where string, paths ...string) []ThirdPartyField {
	fields := make([]ThirdPartyField, 0, len(paths))
	for _, path := range paths {
		fields = append(fields, ThirdPartyField{Path: path, Source: source, Where: where})
	}
	return fields
}

// under range les champs sous un préfixe : « machines[]. » dans une liste,
// rien dans la fiche d'un objet seul.
func under(prefix string, fields []ThirdPartyField) []ThirdPartyField {
	for index := range fields {
		fields[index].Path = prefix + fields[index].Path
	}
	return fields
}

// machineText : les textes qu'un agent dit de sa machine (source host_name).
func machineText(prefix string) []ThirdPartyField {
	return under(prefix, texts(untrusted.HostName,
		"hostname", "os", "arch", "agent.version", "agent.run_as.name",
		"agent.capabilities[].paths[]", "agent.anchors.kinds[].values[]",
		"agent.policy_refusal.detail", "agent.rights.groups[].rights[].paths[]",
		"roles[].version", "proxmox.guest_list[].name", "proxmox.node",
		"proxmox.cluster.name", "proxmox.hosted.name", "proxmox.hosted.node", "host.node"))
}

// containerText : ce que Docker et le registre disent d'un conteneur, sous
// prefix : « containers[]. » dans la liste, « container. » dans la fiche.
func containerText(prefix string) []ThirdPartyField {
	return under(prefix, slices.Concat(
		texts(untrusted.ContainerName,
			"name", "group", "image", "image_short_name", "compose_service", "compose_dir", "compose_file",
			"network_mode", "networks[].name", "networks[].aliases[]", "depends_on[].name"),
		texts(untrusted.ProbeResponse,
			"image_check.newer_tag", "image_check.newer_digest", "image_check.remote_digest", "image_check.target", "image_check.command"),
	))
}

// releaseText : le nom d'une version, donné par une CI, et la raison que
// l'agent a rapportée.
func releaseText(prefix string) []ThirdPartyField {
	return slices.Concat(
		under(prefix, texts(untrusted.ReleaseLabel, "label", "shown_label")),
		under(prefix, texts(untrusted.CommandOutput, "reason")),
	)
}

// alertText : le nom de l'objet d'une alerte dépend de sa sorte (le conteneur,
// le point de montage ou la source de sauvegarde, textes d'un tiers), et ses
// détails portent des lignes de journal.
func alertText(prefix string) []ThirdPartyField {
	return slices.Concat(
		objectNameText(prefix, "kind"),
		under(prefix, texts(untrusted.HostName, "details.mount_point")),
		under(prefix, texts(untrusted.ContainerLog, "details.log[]")),
	)
}

// objectNameText : le nom d'un objet d'alerte que des tiers ont écrit (un
// conteneur, un volume, une sauvegarde), sous prefix ; kindKey est la clé de
// l'objet qui dit sa sorte (« kind » dans une alerte, « type » dans une ligne
// « à traiter »).
func objectNameText(prefix, kindKey string) []ThirdPartyField {
	return slices.Concat(
		under(prefix, textsWhere(untrusted.ContainerName, kindKey+"=container", "object.name")),
		under(prefix, textsWhere(untrusted.HostName, kindKey+"=volume", "object.name")),
		under(prefix, textsWhere(untrusted.ContainerName, kindKey+"=backup", "object.name")),
	)
}

// flowText : les noms et les descriptions que le pare-feu écrit dans la
// matrice des flux (zones, alias, règles). Les ports, les protocoles et les
// identifiants de règle, bornés par leur forme, restent sans marque.
func flowText() []ThirdPartyField {
	fields := texts(untrusted.LeaseName, "zones[].id", "zones[].label", "objects[].id", "objects[].label", "rows[]", "columns[]")
	for _, list := range []string{"cells[].allowed[].", "cells[].denied[].", "unplaced[]."} {
		fields = append(fields, under(list, texts(untrusted.LeaseName, "why", "from.object", "from.except", "to.object", "to.except"))...)
	}
	return fields
}
