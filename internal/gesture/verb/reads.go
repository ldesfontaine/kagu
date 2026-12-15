package verb

// Les lectures de niveau 0 (R-A4-2) ouvertes aux jetons : ce que mcp-maison
// sert à un agent IA. Toute autre route d'opérateur est fermée à un jeton : la
// liste est blanche, une route ajoutée plus tard ne s'y trouve pas. Les
// secrets des réponses sont masqués pour un jeton (apiTokenFrom,
// internal/edge/server).
func init() {
	for _, reading := range []Reading{
		{ID: "session.read", Route: "GET /api/session", Token: true},
		{ID: "counts.read", Route: "GET /api/counts", Token: true},
		{ID: "machine.list", Route: "GET /api/machines", Token: true},
		{ID: "machine.read", Route: "GET /api/machines/{id}", Token: true},
		{ID: "machine.network.read", Route: "GET /api/machines/{id}/network", Token: true},
		{ID: "machine.resources.read", Route: "GET /api/machines/{id}/resources", Token: true},
		{ID: "machine.proxmox.read", Route: "GET /api/machines/{id}/proxmox", Token: true},
		{ID: "machine.exposure.read", Route: "GET /api/machines/{id}/exposure", Token: true},
		{ID: "machine.maintenance.read", Route: "GET /api/machines/{id}/maintenance", Token: true},
		{ID: "machine.diagnosis.read", Route: "GET /api/machines/{id}/diagnosis", Token: true},
		{ID: "service.diagnosis.read", Route: "GET /api/services/{id}/diagnosis", Token: true},
		{ID: "enrollment.progress.read", Route: "GET /api/machines/tokens/{id}/progress", Token: true},
		{ID: "firewall.list", Route: "GET /api/firewalls", Token: true},
		{ID: "firewall.read", Route: "GET /api/firewalls/{id}", Token: true},
		{ID: "firewall.rules.read", Route: "GET /api/firewalls/{id}/rules", Token: true},
		{ID: "firewall.interfaces.read", Route: "GET /api/firewalls/{id}/interfaces", Token: true},
		{ID: "firewall.leases.read", Route: "GET /api/firewalls/{id}/leases", Token: true},
		{ID: "firewall.flows.read", Route: "GET /api/firewalls/{id}/flows", Token: true},
		{ID: "container.list", Route: "GET /api/containers", Token: true},
		{ID: "container.read", Route: "GET /api/containers/{id}", Token: true},
		// Les journaux d'un conteneur : du texte que des tiers ont écrit. La
		// case se coche exprès, « la lecture » ne la donne pas (R-A4-2).
		{
			ID: LogsRead, Route: "GET /api/containers/{id}/logs", Token: true, Box: true,
			Label: "api_token.read_logs_read", Summary: "api_token.read_logs_read_text",
		},
		{ID: "service.list", Route: "GET /api/directory/services", Token: true},
		{ID: "directory.gaps.read", Route: "GET /api/directory/gaps", Token: true},
		{ID: "manifest.export", Route: "GET /api/manifest/export", Token: true},
		{ID: "service.releases.list", Route: "GET /api/directory/services/{id}/releases", Token: true},
		{ID: "service.release.read", Route: "GET /api/directory/services/{id}/releases/{number}", Token: true},
		{ID: "service.variables.read", Route: "GET /api/directory/services/{id}/variables", Token: true},
		{ID: "service.files.list", Route: "GET /api/directory/services/{id}/files", Token: true},
		{ID: "service.file.read", Route: "GET /api/directory/services/{id}/files/{unit}/{name...}", Token: true},
		{ID: "job.list", Route: "GET /api/jobs", Token: true},
		{ID: "job.read", Route: "GET /api/jobs/{id}", Token: true},
		{ID: "probe.list", Route: "GET /api/probes", Token: true},
		{ID: "probe.read", Route: "GET /api/probes/{id}", Token: true},
		{ID: "project.read", Route: "GET /api/projects", Token: true},
		{ID: "environment.read", Route: "GET /api/environments/{id}", Token: true},
		{ID: "directory.project.list", Route: "GET /api/directory/projects", Token: true},
		{ID: "directory.project.read", Route: "GET /api/directory/projects/{id}", Token: true},
		{ID: "status.components.list", Route: "GET /api/status/components", Token: true},
		{ID: "status.incidents.list", Route: "GET /api/status/incidents", Token: true},
		{ID: "alert.list", Route: "GET /api/alerts", Token: true},
		{ID: "alert.read", Route: "GET /api/alerts/{id}", Token: true},
		{ID: "alert.channels.list", Route: "GET /api/alerts/channels", Token: true},
		{ID: "audit.read", Route: "GET /api/audit", Token: true},
		{ID: "actions.list", Route: "GET /api/actions", Token: true},
		{ID: "run.read", Route: "GET /api/actions/{id}", Token: true},
		{ID: "agent.updates.read", Route: "GET /api/agent-updates", Token: true},
		{ID: "backup.overview.read", Route: "GET /api/backups/overview", Token: true},
		{ID: "backup.runs.list", Route: "GET /api/backups/runs", Token: true},
		{ID: "token.verbs.read", Route: "GET /api/token/verbs", Token: true},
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
		// Deux lectures par POST (D5) : elles jugent un nom sans rien écrire.
		{ID: "service.address.check", Route: "POST /api/directory/services/{id}/addresses/actions/check", Reason: unlisted},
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
		{ID: "attention.list", Route: "GET /api/attention", Reason: unlisted},
		{ID: "first_steps.read", Route: "GET /api/first-steps", Reason: unlisted},
		{ID: "alert.channel.read", Route: "GET /api/alerts/channels/{id}", Reason: unlisted},
		{ID: "alert.mutes.list", Route: "GET /api/alerts/mutes", Reason: unlisted},
		{ID: "verb_requests.list", Route: "GET /api/verb-requests", Reason: closedGesture},
		{ID: "settings.api_tokens.list", Route: "GET /api/settings/api-tokens", Reason: access},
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
		// Les textes de modèle n'ont pas encore la marque model_text (R-D6-13).
		{ID: "catalog.list", Route: "GET /api/catalog", Reason: unlisted},
		{ID: "catalog.model.read", Route: "GET /api/catalog/{name}", Reason: unlisted},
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
