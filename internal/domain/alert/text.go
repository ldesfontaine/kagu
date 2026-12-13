package alert

import (
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// Text est ce qu'une alerte dit, dans la langue de l'interface : le fait,
// la cause, puis ce qu'on peut faire. Le navigateur fait la même phrase
// avec les mêmes clés ; le canal reçoit celle-ci, rendue par le serveur.
type Text struct {
	Fact   string
	Cause  string
	Action string
	// Les lignes de journal jointes à l'alerte, telles que l'agent les a
	// rapportées, et leur titre ; vides sans journal.
	Logs      []string
	LogsLabel string
}

// Describe rend les trois lignes d'une alerte. Un nom de machine absent,
// machine retirée ou tâche sans machine, se dit par un tiret.
func Describe(catalog lang.Catalog, alert Alert, now time.Time) Text {
	return describe(catalog, alert, now, nil)
}

// describe fait de même en passant par escape chaque morceau qui ne vient pas
// du catalogue : nom d'objet, de machine, cible, point de montage. Un agent
// choisit les noms qu'il rapporte, et un canal Discord ou Slack lirait son
// texte comme du balisage, à côté du lien que Kagu ajoute lui-même.
// escape nil laisse le texte tel quel.
func describe(catalog lang.Catalog, alert Alert, now time.Time, escape func(string) string) Text {
	if escape == nil {
		escape = func(text string) string { return text }
	}
	machine := alert.MachineName
	if machine == "" {
		machine = catalog.Get("alert.no_machine")
	}
	machine = escape(machine)
	object := escape(alert.Object.Name)
	details := alert.Details
	details.Target = escape(details.Target)
	details.MountPoint = escape(details.MountPoint)
	details.Version = escape(details.Version)
	// Arrêté ou relancé, un service qui plante en boucle se dit pareil.
	if alert.IsLoop() {
		return Text{
			Fact:   catalog.Get("alert.fact_service_restart_loop"),
			Cause:  catalog.Format("alert.cause_service_restart_loop", object, machine, details.Count, details.ExitCode),
			Action: catalog.Get("alert.action_service_restart"),
		}
	}
	switch alert.Kind {
	case KindMachineLost:
		return text(catalog, "machine_lost", []any{}, []any{object, formatAge(catalog, now.Sub(details.Since))})
	case KindServiceDown:
		switch details.Reason {
		case ReasonOOM:
			return text(catalog, "service_down_oom", nil, []any{object, machine})
		case ReasonKilled:
			return text(catalog, "service_down_killed", nil, []any{object, machine})
		}
		return text(catalog, "service_down", nil, []any{object, machine, details.ExitCode})
	case KindServiceUnhealthy:
		return text(catalog, "service_unhealthy", nil, []any{object, machine})
	case KindServiceRestart:
		return text(catalog, "service_restart", nil, []any{object, machine, details.ExitCode})
	case KindJobLate:
		if details.Reason == ReasonNeverPinged {
			return text(catalog, "job_late_never", nil, []any{object, formatAge(catalog, now.Sub(details.Since))})
		}
		return text(catalog, "job_late", nil, []any{object})
	case KindJobFailed:
		return text(catalog, "job_failed", nil, []any{object, details.ExitCode})
	case KindProbeDown:
		return text(catalog, "probe_down", nil, []any{object, details.Target, catalog.Get("probe.reason_" + details.Reason)})
	case KindProbePasswordRemoved:
		return text(catalog, "probe_password_removed", nil, []any{object, details.Target})
	case KindCertExpiring:
		return text(catalog, "cert_expiring", nil, []any{details.Target, daysUntil(details.NotAfter, now)})
	case KindCertExpired:
		return text(catalog, "cert_expired", nil, []any{details.Target, -daysUntil(details.NotAfter, now)})
	case KindCertUntrusted:
		return text(catalog, "cert_untrusted", nil, []any{details.Target, catalog.Get("alert.reason_" + details.Reason)})
	case KindTOTPLocked:
		return text(catalog, "totp_locked", nil, []any{details.Until.Local().Format("15:04"), details.Target})
	case KindClockUnsynced:
		return text(catalog, "clock_unsynced", nil, []any{formatAge(catalog, now.Sub(details.Since))})
	case KindReleaseKeyRetired:
		return text(catalog, "release_key_retired", nil, []any{details.Target, alert.OpenedAt.Local().Format("2006-01-02")})
	case KindCatalogImportSetAside:
		return text(catalog, "catalog_import_set_aside", nil, []any{details.Target})
	case KindPortUnexplained:
		return text(catalog, "port_unexplained", nil, []any{machine, details.Target})
	case KindSSHKeyUnknown:
		return text(catalog, "ssh_key_unknown", nil, []any{machine, details.Count, details.Target})
	case KindOSSecurityPending:
		return text(catalog, "os_security_pending", nil, []any{machine, details.Count, formatAge(catalog, now.Sub(details.Since))})
	case KindOSRebootPending:
		return text(catalog, "os_reboot_pending", nil, []any{machine, formatAge(catalog, now.Sub(details.Since))})
	case KindAgentRolledBack:
		return text(catalog, "agent_rolled_back", nil, []any{machine, details.Target, catalog.Get("alert.rollback_cause_" + rollbackCauseOf(details))})
	case KindServiceRolledBack:
		return describeServiceRolledBack(catalog, object, machine, details)
	case KindDiskFull:
		return text(catalog, "disk_full", []any{details.Percent}, []any{details.MountPoint, machine, thresholdOf(details, ResourceDisk)})
	case KindCPUHigh:
		return text(catalog, "cpu_high", []any{details.Percent}, []any{machine, windowOf(details, ResourceCPU), thresholdOf(details, ResourceCPU)})
	case KindMemoryHigh:
		return text(catalog, "memory_high", []any{details.Percent}, []any{machine, windowOf(details, ResourceMemory), thresholdOf(details, ResourceMemory)})
	case KindBackupStale:
		age := formatAge(catalog, now.Sub(details.Since))
		return text(catalog, "backup_stale", []any{age}, []any{object, machine, age, catalog.Get("alert.backup_stale_" + staleReasonOf(details))})
	case KindBackupFailed:
		return text(catalog, "backup_failed", nil, []any{object, machine})
	case KindRestoreTestStale:
		return describeRestoreTestStale(catalog, object, machine, details, formatAge(catalog, now.Sub(details.Since)))
	case KindSourceUnprotected:
		return text(catalog, "source_unprotected", nil, []any{object, machine})
	case KindTargetFull:
		return text(catalog, "target_full", nil, []any{object, details.Bytes >> 20, details.Count})
	case KindTargetUnreachable:
		return Text{
			Fact:   catalog.Get("alert.fact_target_unreachable"),
			Cause:  catalog.Format("alert.cause_target_unreachable", object, catalog.Get("alert.target_unreachable_"+unreachableReasonOf(details)), details.Count),
			Action: catalog.Get("alert.action_target_unreachable"),
		}
	}
	return Text{Fact: string(alert.Kind), Cause: object}
}

// describeServiceRolledBack : la version qui n'a pas tenu et celle où le
// service est revenu ; si le retour a échoué aussi, la phrase le dit. Le
// journal part tel quel : chaque format le protège à sa façon (fence, HTML).
func describeServiceRolledBack(catalog lang.Catalog, object, machine string, details Details) Text {
	kind := "service_rolled_back"
	if details.Reason == ReasonRollbackFailed {
		kind = "service_rollback_failed"
	}
	described := text(catalog, kind, nil, []any{object, machine, details.Target, details.Version})
	if details.Late {
		described.Cause += " " + catalog.Get("alert.late_report")
	}
	if len(details.Log) > 0 {
		described.Logs, described.LogsLabel = details.Log, catalog.Get("alert.logs_label")
	}
	return described
}

// describeRestoreTestStale : depuis quand aucun test n'a réussi ; le geste dépend de ce qui retient la vérification (le droit de la cible, ou
// rien : la nuit la rejoue).
func describeRestoreTestStale(catalog lang.Catalog, object, machine string, details Details, age string) Text {
	action := "alert.action_restore_test_stale"
	switch details.Reason {
	case restic.ReasonVerifyRightMissing, restic.ReasonVerifyRightUnavailable:
		action = "alert.action_restore_test_stale_right"
	case restic.ReasonSourceRightMissing, restic.ReasonSourceRightUnavailable:
		action = "alert.action_restore_test_stale_source_right"
	}
	return Text{
		Fact:   catalog.Format("alert.fact_restore_test_stale", age),
		Cause:  catalog.Format("alert.cause_restore_test_stale", object, machine, age),
		Action: catalog.Get(action),
	}
}

// staleReasonOf : le dernier essai a échoué, a été refusé, ou rien n'a abouti.
func staleReasonOf(details Details) string {
	if details.Reason == "failed" || details.Reason == "refused" {
		return details.Reason
	}
	return "none"
}

// unreachableReasonOf : une cible hors ligne, arrêtée ou en erreur ; une
// raison inconnue se dit comme une erreur.
func unreachableReasonOf(details Details) string {
	if details.Reason == restic.ReasonTargetOffline || details.Reason == restic.ReasonTargetStopped {
		return details.Reason
	}
	return restic.ReasonTargetError
}

// rollbackCauseOf : la cause que dit l'alerte ; une cause inconnue se dit comme
// un délai passé.
func rollbackCauseOf(details Details) string {
	if slices.Contains(RollbackCauses(), details.Reason) {
		return details.Reason
	}
	return RollbackTimeout
}

// thresholdOf est le seuil que cite la phrase ; une alerte ouverte avant que
// le seuil ne soit noté cite celui par défaut.
func thresholdOf(details Details, resource Resource) int {
	if details.Threshold == 0 {
		return DefaultRule(resource).Attention
	}
	return details.Threshold
}

// windowOf est la fenêtre de la moyenne que cite la phrase, en minutes.
func windowOf(details Details, resource Resource) int {
	if details.WindowMinutes == 0 {
		return int(DefaultRule(resource).Window.Minutes())
	}
	return details.WindowMinutes
}

func text(catalog lang.Catalog, kind string, factArgs, causeArgs []any) Text {
	return Text{
		Fact:   catalog.Format("alert.fact_"+kind, factArgs...),
		Cause:  catalog.Format("alert.cause_"+kind, causeArgs...),
		Action: catalog.Get("alert.action_" + kind),
	}
}

// daysUntil arrondit vers le haut ce qui reste, vers le bas ce qui est
// passé : « 1 jour » et « −1 jour » ne se confondent jamais, comme dans le
// navigateur.
func daysUntil(at, now time.Time) int {
	remaining := at.Sub(now)
	day := 24 * time.Hour
	if remaining >= 0 {
		return int((remaining + day - 1) / day)
	}
	return -int((-remaining + day - 1) / day)
}

// formatAge dit une durée avec les mots du catalogue : minutes sous
// l'heure, heures sous le jour, jours ensuite.
func formatAge(catalog lang.Catalog, age time.Duration) string {
	switch {
	case age < time.Hour:
		return catalog.Format("time.minutes", int(age.Minutes()))
	case age < 24*time.Hour:
		return catalog.Format("time.hours", int(age.Hours()))
	}
	return catalog.Format("time.days", int(age.Hours()/24))
}
