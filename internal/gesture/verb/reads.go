package verb

// Les lectures de niveau 0 (R-A4-2) : ce que mcp-maison sert à un agent IA.
// Toute autre route d'opérateur est fermée à un jeton : la liste est blanche,
// une route ajoutée plus tard ne s'y trouve pas. Les secrets des réponses sont
// masqués pour un jeton (apiTokenFrom, internal/edge/server).
func init() {
	for _, reading := range []Reading{
		{ID: "session.read", Route: "GET /api/session"},
		{ID: "counts.read", Route: "GET /api/counts"},
		{ID: "machine.list", Route: "GET /api/machines"},
		{ID: "machine.read", Route: "GET /api/machines/{id}"},
		{ID: "machine.network.read", Route: "GET /api/machines/{id}/network"},
		{ID: "machine.resources.read", Route: "GET /api/machines/{id}/resources"},
		{ID: "machine.proxmox.read", Route: "GET /api/machines/{id}/proxmox"},
		{ID: "enrollment.progress.read", Route: "GET /api/machines/tokens/{id}/progress"},
		{ID: "firewall.list", Route: "GET /api/firewalls"},
		{ID: "firewall.read", Route: "GET /api/firewalls/{id}"},
		{ID: "firewall.rules.read", Route: "GET /api/firewalls/{id}/rules"},
		{ID: "firewall.interfaces.read", Route: "GET /api/firewalls/{id}/interfaces"},
		{ID: "firewall.leases.read", Route: "GET /api/firewalls/{id}/leases"},
		{ID: "firewall.flows.read", Route: "GET /api/firewalls/{id}/flows"},
		{ID: "container.list", Route: "GET /api/containers"},
		{ID: "container.read", Route: "GET /api/containers/{id}"},
		// Les journaux d'un conteneur : du texte que des tiers ont écrit. La
		// case se coche exprès, « la lecture » ne la donne pas (R-A4-2).
		{
			ID: LogsRead, Route: "GET /api/containers/{id}/logs", Box: true,
			Label: "api_token.read_logs_read", Summary: "api_token.read_logs_read_text",
		},
		{ID: "service.list", Route: "GET /api/directory/services"},
		{ID: "directory.gaps.read", Route: "GET /api/directory/gaps"},
		{ID: "manifest.export", Route: "GET /api/manifest/export"},
		{ID: "service.releases.list", Route: "GET /api/directory/services/{id}/releases"},
		{ID: "service.release.read", Route: "GET /api/directory/services/{id}/releases/{number}"},
		{ID: "service.variables.read", Route: "GET /api/directory/services/{id}/variables"},
		{ID: "job.list", Route: "GET /api/jobs"},
		{ID: "job.read", Route: "GET /api/jobs/{id}"},
		{ID: "probe.list", Route: "GET /api/probes"},
		{ID: "probe.read", Route: "GET /api/probes/{id}"},
		{ID: "project.read", Route: "GET /api/projects"},
		{ID: "environment.read", Route: "GET /api/environments/{id}"},
		{ID: "directory.project.list", Route: "GET /api/directory/projects"},
		{ID: "directory.project.read", Route: "GET /api/directory/projects/{id}"},
		{ID: "status.components.list", Route: "GET /api/status/components"},
		{ID: "status.incidents.list", Route: "GET /api/status/incidents"},
		{ID: "alert.list", Route: "GET /api/alerts"},
		{ID: "alert.read", Route: "GET /api/alerts/{id}"},
		{ID: "alert.channels.list", Route: "GET /api/alerts/channels"},
		{ID: "audit.read", Route: "GET /api/audit"},
		{ID: "actions.list", Route: "GET /api/actions"},
		{ID: "agent.updates.read", Route: "GET /api/agent-updates"},
		{ID: "backup.overview.read", Route: "GET /api/backups/overview"},
		{ID: "backup.runs.list", Route: "GET /api/backups/runs"},
		{ID: "token.verbs.read", Route: "GET /api/token/verbs"},
	} {
		Default.MustRegisterRead(reading)
	}
}
