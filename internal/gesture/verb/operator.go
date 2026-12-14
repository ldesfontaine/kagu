package verb

import (
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les gestes de la personne connectée, fermés aux jetons (R-A4-1) : inscrits
// pour que leur niveau se lise ici, comme celui de tout geste. Aucune fiche ne
// les ouvre à un jeton : ils sont de niveau 3 et disent pourquoi. Le ticket
// qui en ouvre un le sort d'ici, avec la ligne de fiche qui le dit. Le niveau
// 3 ne change rien à l'écran : seul le niveau 4 redemande le mot de passe.
//
// Un corps ne déclare aucun champ de valeur (IsValueField) : celui d'un
// déploiement porte aussi les valeurs saisies (variables), celui d'une clé
// ignorée sa valeur (value) ; la route les lit, le registre ne les nomme pas.
func init() {
	const (
		// Donner ou retirer un accès : un jeton ne s'en donne pas un autre.
		access = "api_token.verb_reason_access"
		// Saisir un secret (D3) : aucun jeton ne pose de secret.
		secret = "api_token.verb_reason_secret" // #nosec G101 -- une clé de catalogue, pas un secret.
		// Destination, plan et rétention des sauvegardes (E3).
		backup = "api_token.verb_reason_backup"
		// La page publique d'un projet.
		public = "api_token.verb_status_components_reset_reason"
		// Le reste : aucune fiche ne l'ouvre encore.
		unopened = "api_token.verb_reason_unopened"
	)
	for _, gesture := range []Verb{
		// L'enrôlement et les jetons.
		{
			ID: "enrollment.token.create", Route: "POST /api/machines/tokens", Body: []string{"name", "role", "set"},
			Label: "api_token.verb_enrollment_token_create", Summary: "api_token.verb_enrollment_token_create_text",
			Reason: access, Audit: audit.EnrollmentTokenCreate,
		},
		{
			ID: "enrollment.token.cancel", Route: "DELETE /api/machines/tokens/{id}", Body: []string{},
			Label: "api_token.verb_enrollment_token_cancel", Summary: "api_token.verb_enrollment_token_cancel_text",
			Reason: access, Audit: audit.EnrollmentTokenCancel,
		},
		{
			ID: "machine.reenroll", Route: "POST /api/machines/{id}/actions/reenroll", Body: []string{"set"},
			Label: "api_token.verb_machine_reenroll", Summary: "api_token.verb_machine_reenroll_text",
			Reason: access, Audit: audit.MachineReenroll,
		},
		{
			ID: "api_token.create", Route: "POST /api/settings/api-tokens",
			Body:  []string{"name", "scope", "expires_in_days", "verbs", "machines", "guests", "environments", "services"},
			Label: "api_token.verb_api_token_create", Summary: "api_token.verb_api_token_create_text",
			Reason: access, Audit: audit.APITokenCreate,
		},
		{
			ID: "api_token.reach.set", Route: "PUT /api/settings/api-tokens/{id}/reach", Body: []string{"machines", "guests", "environments", "services"},
			Label: "api_token.verb_api_token_reach_set", Summary: "api_token.verb_api_token_reach_set_text",
			Reason: access, Audit: audit.APITokenUpdate,
		},
		{
			ID: "api_token.revoke", Route: "DELETE /api/settings/api-tokens/{id}", Body: []string{},
			Label: "api_token.verb_api_token_revoke", Summary: "api_token.verb_api_token_revoke_text",
			Reason: access, Audit: audit.APITokenRevoke,
		},
		{
			ID: "api_token.requests.resume", Route: "POST /api/settings/api-tokens/{id}/actions/resume-requests", Body: []string{},
			Label: "api_token.verb_api_token_requests_resume", Summary: "api_token.verb_api_token_requests_resume_text",
			Reason: access, Audit: audit.VerbResume,
		},
		{
			ID: "api_token.revoke_all", Route: "DELETE /api/settings/api-tokens", Body: []string{},
			Label: "api_token.verb_api_token_revoke_all", Summary: "api_token.verb_api_token_revoke_all_text",
			Reason: access, Audit: audit.APITokenRevoke,
		},
		{
			ID: "verb_request.confirm", Route: "POST /api/verb-requests/{id}/actions/confirm", Body: []string{},
			Label: "api_token.verb_verb_request_confirm", Summary: "api_token.verb_verb_request_confirm_text",
			Reason: access, Audit: audit.VerbConfirm,
		},
		{
			ID: "verb_request.reject", Route: "POST /api/verb-requests/{id}/actions/reject", Body: []string{},
			Label: "api_token.verb_verb_request_reject", Summary: "api_token.verb_verb_request_reject_text",
			Reason: access, Audit: audit.VerbReject,
		},

		// Les machines.
		{
			ID: "machine.update_last", Route: "PUT /api/machines/{id}/update-last", Body: []string{"update_last"},
			Label: "api_token.verb_machine_update_last", Summary: "api_token.verb_machine_update_last_text",
			Reason: unopened, Audit: audit.MachineUpdateLast,
		},
		{
			ID: "machine.role.set", Route: "PUT /api/machines/{id}/role", Body: []string{"role"},
			Label: "api_token.verb_machine_role_set", Summary: "api_token.verb_machine_role_set_text",
			Reason: unopened, Audit: audit.MachineRole,
		},
		{
			ID: "machine.placement.set", Route: "PUT /api/machines/{id}/placement", Body: []string{"kind_override", "host_override"},
			Label: "api_token.verb_machine_placement_set", Summary: "api_token.verb_machine_placement_set_text",
			Reason: unopened, Audit: audit.MachinePlacement,
		},
		{
			ID: "machine.threshold.set", Route: "PUT /api/machines/{id}/thresholds/{resource}",
			Body:  []string{"attention", "danger", "window_minutes"},
			Label: "api_token.verb_machine_threshold_set", Summary: "api_token.verb_machine_threshold_set_text",
			Reason: unopened, Audit: audit.SettingsUpdate,
		},
		{
			ID: "machine.threshold.clear", Route: "DELETE /api/machines/{id}/thresholds/{resource}", Body: []string{},
			Label: "api_token.verb_machine_threshold_clear", Summary: "api_token.verb_machine_threshold_clear_text",
			Reason: unopened, Audit: audit.SettingsUpdate,
		},
		{
			// La fiche A4 le met au niveau 1 : fermé jusqu'au ticket qui l'ouvre.
			ID: "images.updates.check", Route: "POST /api/machines/{id}/actions/check-updates", Body: []string{},
			Label: "api_token.verb_images_updates_check", Summary: "api_token.verb_images_updates_check_text",
			Reason: unopened, Audit: audit.MachineUpdatesCheck,
		},
		{
			ID: "machine.proxmox.set", Route: "PUT /api/machines/{id}/proxmox", Body: []string{"api_url", "token_id", "token_secret", "pin"},
			Label: "api_token.verb_machine_proxmox_set", Summary: "api_token.verb_machine_proxmox_set_text",
			Reason: secret, Audit: audit.MachineProxmoxSet,
		},
		{
			ID: "machine.proxmox.remove", Route: "POST /api/machines/{id}/actions/remove-proxmox", Body: []string{},
			Label: "api_token.verb_machine_proxmox_remove", Summary: "api_token.verb_machine_proxmox_remove_text",
			Reason: unopened, Audit: audit.MachineProxmoxUnset,
		},

		// Les pare-feux.
		{
			ID: "firewall.create", Route: "POST /api/firewalls", Body: []string{"name", "kind", "api_url", "api_key", "api_secret", "pin"},
			Label: "api_token.verb_firewall_create", Summary: "api_token.verb_firewall_create_text",
			Reason: secret, Audit: audit.FirewallCreate,
		},
		{
			ID: "firewall.update", Route: "PUT /api/firewalls/{id}", Body: []string{"name", "kind", "api_url", "api_key", "api_secret", "pin"},
			Label: "api_token.verb_firewall_update", Summary: "api_token.verb_firewall_update_text",
			Reason: secret, Audit: audit.FirewallUpdate,
		},
		{
			ID: "firewall.delete", Route: "DELETE /api/firewalls/{id}", Body: []string{},
			Label: "api_token.verb_firewall_delete", Summary: "api_token.verb_firewall_delete_text",
			Reason: unopened, Audit: audit.FirewallDelete,
		},

		// L'annuaire. La fiche met service.deploy au niveau 1 : il s'inscrit
		// fermé jusqu'au ticket qui l'ouvre. Il envoie docker.deploy au premier
		// déploiement, docker.update ensuite : pas de genre unique à déclarer.
		{
			ID: "service.deploy", Route: "POST /api/directory/services/{id}/actions/deploy", Body: []string{"label", "without_backup"},
			Label: "api_token.verb_service_deploy", Summary: "api_token.verb_service_deploy_text",
			Reason: unopened, Audit: audit.ActionOrder,
		},
		{
			ID: "service.redeploy", Route: "POST /api/directory/services/{id}/actions/redeploy", Body: []string{"label", "without_backup"},
			Label: "api_token.verb_service_redeploy", Summary: "api_token.verb_service_redeploy_text",
			Reason: unopened, Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ActionOrder,
		},
		{
			ID: "unit.update_policy.set", Route: "PUT /api/directory/units/{id}/update-policy", Body: []string{"policy"},
			Label: "api_token.verb_unit_update_policy_set", Summary: "api_token.verb_unit_update_policy_set_text",
			Reason: unopened, Audit: audit.UnitUpdatePolicy,
		},
		{
			ID: "unit.upgrade", Route: "POST /api/directory/units/{id}/actions/upgrade", Body: []string{"version"},
			Label: "api_token.verb_unit_upgrade", Summary: "api_token.verb_unit_upgrade_text",
			Reason: unopened, Order: agentwire.KindDockerUpdate, Right: agentpolicy.CapabilityDockerUpdate, Audit: audit.ServiceUpdate,
		},
		{
			ID: "link.confirm", Route: "POST /api/directory/links/{id}/actions/confirm", Body: []string{},
			Label: "api_token.verb_link_confirm", Summary: "api_token.verb_link_confirm_text",
			Reason: unopened, Audit: audit.LinkConfirm,
		},
		{
			ID: "link.dismiss", Route: "POST /api/directory/links/{id}/actions/dismiss", Body: []string{},
			Label: "api_token.verb_link_dismiss", Summary: "api_token.verb_link_dismiss_text",
			Reason: unopened, Audit: audit.LinkDismiss,
		},
		{
			ID: "link.restore", Route: "POST /api/directory/links/{id}/actions/restore", Body: []string{},
			Label: "api_token.verb_link_restore", Summary: "api_token.verb_link_restore_text",
			Reason: unopened, Audit: audit.LinkRestore,
		},
		{
			ID: "directory.ignored.add", Route: "POST /api/directory/ignored", Body: []string{"machine_id", "kind"},
			Label: "api_token.verb_directory_ignored_add", Summary: "api_token.verb_directory_ignored_add_text",
			Reason: unopened, Audit: audit.IgnoredKeyCreate,
		},
		{
			// La clé se donne par la requête (?machine, ?kind, ?value), pas par un corps.
			ID: "directory.ignored.remove", Route: "DELETE /api/directory/ignored", Body: []string{},
			Label: "api_token.verb_directory_ignored_remove", Summary: "api_token.verb_directory_ignored_remove_text",
			Reason: unopened, Audit: audit.IgnoredKeyDelete,
		},

		// Les sondes et les tâches.
		{
			ID: "probe.create", Route: "POST /api/probes", Body: probeBody,
			Label: "api_token.verb_probe_create", Summary: "api_token.verb_probe_create_text",
			Reason: unopened, Audit: audit.ProbeCreate,
		},
		{
			ID: "probe.update", Route: "PUT /api/probes/{id}", Body: probeBody,
			Label: "api_token.verb_probe_update", Summary: "api_token.verb_probe_update_text",
			Reason: unopened, Audit: audit.ProbeUpdate,
		},
		{
			ID: "probe.delete", Route: "DELETE /api/probes/{id}", Body: []string{},
			Label: "api_token.verb_probe_delete", Summary: "api_token.verb_probe_delete_text",
			Reason: unopened, Audit: audit.ProbeDelete,
		},
		{
			ID: "job.create", Route: "POST /api/jobs", Body: []string{"name", "machine_id", "interval_minutes", "grace_minutes"},
			Label: "api_token.verb_job_create", Summary: "api_token.verb_job_create_text",
			Reason: unopened, Audit: audit.HeartbeatCreate,
		},
		{
			ID: "job.update", Route: "PUT /api/jobs/{id}", Body: []string{"name", "machine_id", "interval_minutes", "grace_minutes"},
			Label: "api_token.verb_job_update", Summary: "api_token.verb_job_update_text",
			Reason: unopened, Audit: audit.HeartbeatUpdate,
		},
		{
			ID: "job.delete", Route: "DELETE /api/jobs/{id}", Body: []string{},
			Label: "api_token.verb_job_delete", Summary: "api_token.verb_job_delete_text",
			Reason: unopened, Audit: audit.HeartbeatDelete,
		},
		{
			ID: "job.token.regenerate", Route: "POST /api/jobs/{id}/actions/regenerate-token", Body: []string{},
			Label: "api_token.verb_job_token_regenerate", Summary: "api_token.verb_job_token_regenerate_text",
			Reason: access, Audit: audit.HeartbeatRegenerateToken,
		},

		// Les alertes. Marquer lue n'a pas d'inverse : rien ne remet une alerte
		// en non lue.
		{
			ID: "alert.channel.create", Route: "POST /api/alerts/channels", Body: channelBody,
			Label: "api_token.verb_alert_channel_create", Summary: "api_token.verb_alert_channel_create_text",
			Reason: secret, Audit: audit.ChannelCreate,
		},
		{
			ID: "alert.channel.update", Route: "PUT /api/alerts/channels/{id}", Body: channelBody,
			Label: "api_token.verb_alert_channel_update", Summary: "api_token.verb_alert_channel_update_text",
			Reason: secret, Audit: audit.ChannelUpdate,
		},
		{
			ID: "alert.channel.delete", Route: "DELETE /api/alerts/channels/{id}", Body: []string{},
			Label: "api_token.verb_alert_channel_delete", Summary: "api_token.verb_alert_channel_delete_text",
			Reason: unopened, Audit: audit.ChannelDelete,
		},
		{
			ID: "alert.mute.create", Route: "POST /api/alerts/mutes",
			Body:  []string{"kind", "target_kind", "target_id", "reason", "starts_at", "duration_minutes", "announce", "public_title"},
			Label: "api_token.verb_alert_mute_create", Summary: "api_token.verb_alert_mute_create_text",
			Reason: unopened, Audit: audit.MuteCreate,
		},
		{
			ID: "alert.mute.delete", Route: "DELETE /api/alerts/mutes/{id}", Body: []string{},
			Label: "api_token.verb_alert_mute_delete", Summary: "api_token.verb_alert_mute_delete_text",
			Reason: unopened, Audit: audit.MuteDelete,
		},
		{
			ID: "alert.acknowledge", Route: "POST /api/alerts/{id}/actions/acknowledge", Body: []string{},
			Label: "api_token.verb_alert_acknowledge", Summary: "api_token.verb_alert_acknowledge_text",
			Reason: unopened, Audit: audit.AlertAcknowledge,
			// La sélection : un seul événement pour toutes.
			Also: []Form{{Route: "POST /api/alerts/actions/acknowledge", Params: []string{}, Audit: audit.AlertAcknowledge}},
		},

		// Les réglages.
		{
			ID: "settings.threshold.set", Route: "PUT /api/settings/thresholds/{resource}",
			Body:  []string{"attention", "danger", "window_minutes"},
			Label: "api_token.verb_settings_threshold_set", Summary: "api_token.verb_settings_threshold_set_text",
			Reason: unopened, Audit: audit.SettingsUpdate,
		},
		{
			ID: "settings.reminder.set", Route: "PUT /api/settings/reminder", Body: []string{"hours"},
			Label: "api_token.verb_settings_reminder_set", Summary: "api_token.verb_settings_reminder_set_text",
			Reason: unopened, Audit: audit.SettingsUpdate,
		},
		{
			ID: "settings.lifecycle.set", Route: "PUT /api/settings/lifecycle", Body: []string{"enabled"},
			Label: "api_token.verb_settings_lifecycle_set", Summary: "api_token.verb_settings_lifecycle_set_text",
			Reason: unopened, Audit: audit.SettingsUpdate,
		},
		{
			ID: "settings.mail.set", Route: "PUT /api/settings/mail",
			Body:  []string{"host", "port", "tls", "username", "password", "clear_password", "from"},
			Label: "api_token.verb_settings_mail_set", Summary: "api_token.verb_settings_mail_set_text",
			Reason: secret, Audit: audit.SettingsUpdate,
		},

		// Les sauvegardes. Lancer un plan envoie un genre ou trois selon le
		// plan : pas de genre unique à déclarer.
		{
			ID: "backup.keyring.create", Route: "POST /api/backups/keyring", Body: []string{"passphrase", "replace"},
			Label: "api_token.verb_backup_keyring_create", Summary: "api_token.verb_backup_keyring_create_text",
			Reason: secret, Audit: audit.BackupKeyringCreate,
		},
		{
			ID: "backup.destination.create", Route: "POST /api/backups/destinations", Body: []string{"name", "machine_id", "path"},
			Label: "api_token.verb_backup_destination_create", Summary: "api_token.verb_backup_destination_create_text",
			Reason: backup, Audit: audit.BackupDestinationCreate,
		},
		{
			ID: "backup.destination.delete", Route: "DELETE /api/backups/destinations/{id}", Body: []string{},
			Label: "api_token.verb_backup_destination_delete", Summary: "api_token.verb_backup_destination_delete_text",
			Reason: backup, Audit: audit.BackupDestinationDelete,
		},
		{
			ID: "backup.plan.save", Route: "PUT /api/backups/plans/{subject}",
			Body:  []string{"name", "source_kind", "source_machine_id", "producer", "selector", "destination_id", "keep"},
			Label: "api_token.verb_backup_plan_save", Summary: "api_token.verb_backup_plan_save_text",
			Reason: backup, Audit: audit.BackupPlanUpdate,
		},
		{
			ID: "backup.plan.delete", Route: "DELETE /api/backups/plans/{subject}", Body: []string{},
			Label: "api_token.verb_backup_plan_delete", Summary: "api_token.verb_backup_plan_delete_text",
			Reason: backup, Audit: audit.BackupPlanDelete,
		},
		{
			ID: "backup.plan.run", Route: "POST /api/backups/plans/{subject}/actions/run", Body: []string{},
			Label: "api_token.verb_backup_plan_run", Summary: "api_token.verb_backup_plan_run_text",
			Reason: unopened, Audit: audit.BackupPlanRun,
		},
		{
			ID: "restic.target.setup", Route: "POST /api/machines/{id}/actions/restic-target-setup",
			Body:  []string{"host", "port", "dir", "retention_floor"},
			Label: "api_token.verb_restic_target_setup", Summary: "api_token.verb_restic_target_setup_text",
			Reason: backup, Order: agentwire.KindResticTargetSetup, Right: agentpolicy.CapabilityResticTarget, Audit: audit.ResticTargetSetup,
		},
		{
			ID: "restic.target.remove", Route: "POST /api/machines/{id}/actions/restic-target-remove", Body: []string{},
			Label: "api_token.verb_restic_target_remove", Summary: "api_token.verb_restic_target_remove_text",
			Reason: backup, Audit: audit.ResticTargetRemove,
		},
		{
			ID: "restic.backup.create", Route: "POST /api/machines/{id}/restic-backups",
			Body:  []string{"name", "scope", "vmid", "service_id", "target_machine_id", "retention"},
			Label: "api_token.verb_restic_backup_create", Summary: "api_token.verb_restic_backup_create_text",
			Reason: backup, Audit: audit.ResticBackupCreate,
		},
		{
			ID: "restic.backup.update", Route: "PUT /api/machines/{id}/restic-backups/{backup}", Body: []string{"name", "retention", "confirm_name"},
			Label: "api_token.verb_restic_backup_update", Summary: "api_token.verb_restic_backup_update_text",
			Reason: backup, Audit: audit.ResticBackupUpdate,
		},
		{
			ID: "restic.backup.delete", Route: "DELETE /api/machines/{id}/restic-backups/{backup}", Body: []string{},
			Label: "api_token.verb_restic_backup_delete", Summary: "api_token.verb_restic_backup_delete_text",
			Reason: backup, Audit: audit.ResticBackupDelete,
		},

		// La page de statut.
		{
			ID: "status.component.create", Route: "POST /api/status/components", Body: []string{"project_id", "name", "position", "members"},
			Label: "api_token.verb_status_component_create", Summary: "api_token.verb_status_component_create_text",
			Reason: public, Audit: audit.StatusComponentCreate,
		},
		{
			ID: "status.component.update", Route: "PUT /api/status/components/{id}", Body: []string{"project_id", "name", "position", "members"},
			Label: "api_token.verb_status_component_update", Summary: "api_token.verb_status_component_update_text",
			Reason: public, Audit: audit.StatusComponentUpdate,
		},
		{
			ID: "status.component.delete", Route: "DELETE /api/status/components/{id}", Body: []string{},
			Label: "api_token.verb_status_component_delete", Summary: "api_token.verb_status_component_delete_text",
			Reason: public, Audit: audit.StatusComponentDelete,
		},
		{
			ID: "status.incident.open", Route: "POST /api/status/incidents",
			Body:  []string{"title", "impact", "status", "message", "targets", "starts_at", "ends_at"},
			Label: "api_token.verb_status_incident_open", Summary: "api_token.verb_status_incident_open_text",
			Reason: public, Audit: audit.IncidentOpen,
		},
		{
			ID: "status.incident.change", Route: "PUT /api/status/incidents/{id}", Body: []string{"title", "targets", "starts_at", "ends_at"},
			Label: "api_token.verb_status_incident_change", Summary: "api_token.verb_status_incident_change_text",
			Reason: public, Audit: audit.IncidentUpdate,
		},
		{
			ID: "status.incident.delete", Route: "DELETE /api/status/incidents/{id}", Body: []string{},
			Label: "api_token.verb_status_incident_delete", Summary: "api_token.verb_status_incident_delete_text",
			Reason: public, Audit: audit.IncidentDelete,
		},
		{
			ID: "status.incident.post_update", Route: "POST /api/status/incidents/{id}/updates", Body: []string{"status", "message"},
			Label: "api_token.verb_status_incident_post_update", Summary: "api_token.verb_status_incident_post_update_text",
			Reason: public, Audit: audit.IncidentPost,
		},
	} {
		gesture.Params = PathParams(gesture.Route)
		gesture.Level = 3
		Default.MustRegister(gesture)
	}
}

var (
	probeBody = []string{
		"name", "kind", "target", "machine_id", "service_id", "interval_seconds", "timeout_seconds",
		"failure_threshold", "recovery_threshold", "method", "expected_status", "expected_body", "follow_redirects", "tls",
	}
	channelBody = []string{
		"name", "url", "format", "destination", "secret", "clear_secret", "min_severity",
		"notify_resolve", "receives_audit", "categories", "attach_logs", "enabled",
	}
)
