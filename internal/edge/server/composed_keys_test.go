package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/backup"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/lifecycle"
	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/fact/systemdunits"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/mail"
	"github.com/ldesfontaine/kagu/internal/kit/mcpcheck"
	"github.com/ldesfontaine/kagu/internal/kit/module"
	"github.com/ldesfontaine/kagu/internal/view/attention"
	"github.com/ldesfontaine/kagu/internal/view/firststeps"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/view/status"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Une liste fermée du serveur, et le préfixe sous lequel le front ou le
// canal en traduit chaque valeur.
type composedKeys struct {
	prefix string
	suffix string
	values []string
}

// Le front et le canal composent des clés à l'exécution : probe.reason_ +
// motif, job.status_ + état. Le test des clés en dur ne les voit pas, et le
// test de lang ne compare que les langues entre elles : un motif ajouté en
// Go sans sa clé passerait tout et s'afficherait entre crochets, dans le
// navigateur comme dans le message envoyé au canal. Ici, chaque valeur de
// chaque liste doit avoir sa clé dans chaque langue.
func TestCatalog_HasAKeyForEveryValueOfEveryClosedList(t *testing.T) {
	server := newTestServer(t)
	for _, list := range closedKeyLists() {
		if len(list.values) == 0 {
			t.Errorf("%s: empty list, the guard sees nothing", list.prefix)
		}
		for _, value := range list.values {
			key := list.prefix + value + list.suffix
			for _, code := range lang.Codes() {
				if strings.HasPrefix(server.catalogs.For(code).Get(key), "[") {
					t.Errorf("la clé %q manque dans %s", key, code)
				}
			}
		}
	}
}

// closedKeyLists rend les listes fermées et leur préfixe : la seule liste des
// clés composées à partir d'une valeur du serveur, lue aussi par le test des
// clés sans lecteur.
func closedKeyLists() []composedKeys {
	return []composedKeys{
		// R-A4-7 : le repli d'une demande à confirmer libelle chaque champ du
		// corps de tout verbe qui peut déposer une demande (niveau 2 ou borné), ouvert aux jetons.
		{prefix: verb.FieldLabelKey(""), values: confirmedBodyFields()},
		// R-G2-5 : GET /api/gestures libelle chaque lecture qui n'a pas sa case.
		{prefix: verb.ReadingLabelKey(""), values: readingsWithoutBox()},
		{prefix: "probe.status_", values: names(probe.Statuses())},
		{prefix: "probe.kind_", values: names(probe.Kinds())},
		{prefix: "probe.outcome_", values: names(probe.Outcomes())},
		{prefix: "probe.reason_", values: names(probe.Reasons())},
		{prefix: "probe.window_", values: probeWindowNames()},
		// Les phrases « ce qu'il reste à faire » du verdict d'une adresse : une
		// par raison de la ligne Certificat, une par raison de la ligne Réponse.
		{prefix: "address.todo_cert_", values: directory.CertificateReasons()},
		{prefix: "address.todo_answer_", values: append(names(probe.Reasons()), directory.AnswerReasons()...)},
		{prefix: "cert.ocsp_", values: names(probe.OCSPStatuses())},
		{prefix: "job.status_", values: names(heartbeat.Statuses())},
		{prefix: "job.kind_", values: names(heartbeat.Kinds())},
		{prefix: "job.outcome_", values: names(heartbeat.Outcomes())},
		{prefix: "container.health_", values: names(container.Healths())},
		{prefix: "network.exposure_", values: names(container.FindingKinds())},
		// Les trois politiques ont leur libellé : le sélecteur de l'unité les montre toutes.
		{prefix: "update.policy_", values: names(container.UpdatePolicies())},
		// Une vérification réussie dit ce qu'elle a trouvé, pas son issue.
		{prefix: "update.outcome_", values: without(names(update.Outcomes()), string(update.OutcomeOK))},
		{prefix: "update.kind_", values: names(update.Kinds())},
		{prefix: "update.available_", values: names(update.Kinds())},
		{prefix: "lifecycle.status_", values: names(lifecycle.Statuses())},
		{prefix: "resource.window_", values: resourceWindowNames()},
		// Le libellé d'un type, sans chiffre : liste des silences, sélecteur.
		// Le libellé d'un genre de la liste « à traiter ».
		{prefix: "attention.kind_", values: names(attention.Kinds())},
		// L'état d'une variable, que l'onglet Variables traduit.
		{prefix: "variables.", values: names(directory.AllVariableStates)},
		// Le libellé d'une ligne de « Premiers pas ».
		{prefix: "home.step_", values: names(firststeps.Steps())},
		{prefix: "alert.kind_", values: names(alert.Kinds())},
		{prefix: "alert.fact_", values: names(alert.Kinds())},
		{prefix: "alert.cause_", values: names(alert.Kinds())},
		{prefix: "alert.action_", values: names(alert.Kinds())},
		{prefix: "alert.rollback_cause_", values: alert.RollbackCauses()},
		{prefix: "alert.fact_service_down_", values: alert.ServiceDownReasons()},
		{prefix: "alert.cause_service_down_", values: alert.ServiceDownReasons()},
		{prefix: "alert.action_service_down_", values: alert.ServiceDownReasons()},
		{prefix: "alert.severity_", values: names(alert.Severities())},
		{prefix: "channel.receives_", values: names(alert.Severities())},
		{prefix: "silence.target_kind_", values: names(alert.TargetKinds())},
		// Un envoi d'essai n'est jamais une livraison de la fiche.
		{prefix: "alert.event_", values: without(without(names(alert.Events()), string(alert.EventTest)), string(alert.EventSummary))},
		{prefix: "alert.notify_", values: names(alert.Events())},
		{prefix: "alert.delivery_", values: names(alert.DeliveryStatuses())},
		{prefix: "alert.delivery_reason_", values: names(alert.Reasons())},
		{prefix: "alert.reason_", values: alert.UntrustReasons()},
		{prefix: "channel.format_", values: names(alert.Formats())},
		{prefix: "settings.mail_tls_", values: names(mail.TLSModes())},
		{prefix: "status.state_", values: names(status.States())},
		// Le public lit « unknown » là où le serveur ne dit rien.
		{prefix: "status.global_", values: append(names(status.States()), "unknown")},
		{prefix: "status.global_", suffix: "_sub", values: append(names(status.States()), "unknown")},
		{prefix: "status.incident_", values: names(status.IncidentStatuses())},
		{prefix: "incident.status_", values: names(status.IncidentStatuses())},
		{prefix: "incident.impact_", values: names(status.Impacts())},
		{prefix: "component.kind_", values: names(status.MemberKinds())},
		{prefix: "language.", values: names(lang.Codes())},
		// Une unité systemd se dit par ses trois états ; l'impossibilité de la lire, par sa raison.
		{prefix: "systemd.load_", values: names(systemdunits.Loads())},
		{prefix: "systemd.active_", values: names(systemdunits.Actives())},
		{prefix: "systemd.sub_", values: names(systemdunits.Subs())},
		{prefix: "systemd.reason_", values: names(systemdunits.Reasons())},
		// Le menu, Paramètres › Modules et la fiche disent un module et un rôle
		// par leur libellé, puis par leur phrase.
		{prefix: "module.", values: allModuleNames()},
		{prefix: "module.", suffix: "_text", values: allModuleNames()},
		{prefix: "role.", values: names(machine.Roles())},
		{prefix: "role.", suffix: "_text", values: names(machine.Roles())},
		// Où tourne la machine, et ses disques : la pastille de type, la nature d'un
		// disque, le genre et l'état d'un pool.
		{prefix: "machine.kind_", values: names(machine.Kinds())},
		{prefix: "storage.media_", values: hostinfo.DiskMedia()},
		{prefix: "storage.pool_", values: hostinfo.PoolKinds()},
		{prefix: "storage.state_", values: hostinfo.PoolStates()},
		// La pastille de la carte « Accès à l'interface », par mode.
		{prefix: "auth.state_", values: names(auth.Modes())},
		// Le choix du mode à l'activation : tous sauf « none », qui est l'état de départ.
		{prefix: "auth.mode_", values: without(names(auth.Modes()), string(auth.ModeNone))},
		{prefix: "directory.nature_", values: names(directory.Natures())},
		{prefix: "directory.category_", values: names(directory.Categories())},
		{prefix: "directory.origin_", values: names(directory.Origins())},
		{prefix: "directory.provides_", values: names(directory.Capabilities())},
		{prefix: "directory.declared_by_", values: names(directory.Provenances())},
		// Un lien : sa nature, sa preuve et le signal qui la fonde.
		{prefix: "link.", values: []string{"outgoing", "incoming"}},
		{prefix: "link.nature_", values: []string{string(link.NatureOrder), string(link.NatureConfig), string(link.NatureRoute), string(link.NatureTraffic)}},
		{prefix: "link.proof_", values: []string{string(link.ProofDeclared), string(link.ProofDeduced), string(link.ProofObserved)}},
		{prefix: "link.signal_", values: []string{string(link.SignalDependsOn), string(link.SignalContainerLink), string(link.SignalOperator), string(link.SignalPublicURL), string(link.SignalEnvironment), string(link.SignalHostConnection)}},
		{prefix: "link.source_", values: []string{string(link.KindAccount), string(link.KindAddress)}},
		// L'état d'une version d'un service (R-D2-9).
		{prefix: "directory.release_state_", values: names(deploy.ReleaseStates())},
		{prefix: "gap.state_", values: names(directory.GapStates())},
		{prefix: "gap.reason_", values: names(directory.GapReasons())},
		{prefix: "gap.level_", values: names(container.MatchLevels())},
		{prefix: "gap.key_", values: names(directory.IgnoreKinds())},
		// Le motif pour lequel un label ne rattache le conteneur à rien.
		{prefix: "gap.orphan_", values: names(directory.LabelProblems())},
		// Le journal des fichiers et le plan : l'état d'un passage, le geste,
		// le genre d'objet, la conséquence, ce qu'une suppression emporte.
		{prefix: "manifest.state_", values: names(manifest.ApplyStates())},
		{prefix: "manifest.actor_", values: names(manifest.ActorKinds())},
		{prefix: "manifest.action_", values: names(manifest.Actions())},
		{prefix: "manifest.kind_", values: names(manifest.Kinds())},
		{prefix: "manifest.note_", values: names(manifest.Notes())},
		{prefix: "manifest.carries_", values: manifest.CarryKinds()},
		{prefix: "manifest.carries_", suffix: "_one", values: manifest.CarryKinds()},
		// Le journal d'audit : qui, le verbe d'une action, la sorte d'objet ;
		// les anciennes lignes du MCP restent lisibles.
		{prefix: "audit.actor_", values: names(append(audit.ActorKinds(), audit.LegacyActorKinds()...))},
		{prefix: "audit.verb_", values: audit.Verbs()},
		{prefix: "audit.object_", values: names(append(audit.ObjectKinds(), audit.LegacyObjectKinds()...))},
		// La carte de Paramètres sur mcp-maison : ce que sa vérification a
		// trouvé, et le conseil qui suit (aucun quand il est joignable).
		{prefix: "ai_agent.state_", values: names(mcpcheck.States())},
		{prefix: "ai_agent.hint_", values: without(names(mcpcheck.States()), string(mcpcheck.StateReachable))},
		// Le plan d'une suppression : ce qui retient, part ou se détache, compté.
		// L'état de lecture des clés SSH d'un compte.
		{prefix: "ssh.state_", values: names(sshkeys.States())},
		{prefix: "deletion.kind_", values: names(deletion.Kinds())},
		{prefix: "deletion.kind_", suffix: "_one", values: names(deletion.Kinds())},
		// Les droits d'un agent : le front remplace le point par « _ ».
		{prefix: "machine.capability_", values: capabilityKeys()},
		// Les ordres : leur genre (le point devient « _ »), l'état d'un run,
		// la raison d'un refus.
		{prefix: "action.kind_", values: orderKindKeys()},
		{prefix: "action.state_", values: names(action.States())},
		{prefix: "action.reason_", values: append(agentwire.RefusalReasons(), action.ReasonUndelivered, action.ReasonTimeout, deploy.ReasonAbandoned)},
		// La fiche d'une machine dit pourquoi son agent n'a pas de mise à jour à recevoir.
		{prefix: "machine.agent_update_reason_", values: action.OfferReasons()},
		// Pourquoi un droit coché n'est pas exerçable : une phrase par raison.
		{prefix: "machine.capability_unavailable_", values: machine.UnavailableReasons()},
		// Les plans de sauvegarde : d'où ils prennent, et ce qu'un agent sait produire.
		{prefix: "backup.source_kind_", values: []string{backup.SourceDatabase, backup.SourceAgent, backup.KindFirewall}},
		{prefix: "backup.producer_", values: agentpolicy.Producers()},
		// Pourquoi l'agent refuse sa politique : l'onglet Droits et « agent rights » (E03-08).
		{prefix: "rights.refusal_", values: agentpolicy.RefusedReasons()},
		{prefix: "backup.source_sub_", values: append(backup.SourceKinds(), agentwire.ResticScopeService)},
		{prefix: "backup.target_kind_", values: backup.TargetKinds()},
		{prefix: "backup.path_reason_", values: agentwire.ResticPathReasons()},
		{prefix: "anchor.label_", values: anchorKeys()},
		{prefix: "anchor.help_", values: anchorKeys()},
		{prefix: "anchor.state_", values: []string{"set", "none", "unreadable"}},
	}
}

func orderKindKeys() []string {
	out := make([]string, 0, len(agentwire.OrderKinds()))
	for _, kind := range agentwire.OrderKinds() {
		out = append(out, strings.ReplaceAll(string(kind), ".", "_"))
	}
	return out
}

func capabilityKeys() []string {
	out := make([]string, 0, len(agentpolicy.CapabilityNames()))
	for _, name := range agentpolicy.CapabilityNames() {
		out = append(out, strings.ReplaceAll(name, ".", "_"))
	}
	return out
}

// anchorKeys : le nom d'un type d'ancre devient le suffixe de ses clés
// (« restic.target-cert » : « restic_target_cert »), comme le front le compose.
func anchorKeys() []string {
	out := make([]string, 0, len(anchor.Names()))
	for _, name := range anchor.Names() {
		out = append(out, strings.NewReplacer(".", "_", "-", "_").Replace(name))
	}
	return out
}

func names[T ~string](values []T) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, string(value))
	}
	return out
}

func without(values []string, excluded string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != excluded {
			out = append(out, value)
		}
	}
	return out
}

func probeWindowNames() []string {
	out := make([]string, 0, len(probe.Windows))
	for _, window := range probe.Windows {
		out = append(out, window.Name)
	}
	return out
}

func resourceWindowNames() []string {
	out := make([]string, 0, len(resource.Windows))
	for _, window := range resource.Windows {
		out = append(out, window.Name)
	}
	return out
}

// allModuleNames rend chaque module des deux portées ; les sondes, qui vivent
// dans les deux, y sont deux fois, ce que le test des clés tolère.
func allModuleNames() []string {
	return append(names(module.In(module.ScopeMachine)), names(module.In(module.ScopeInstallation))...)
}

// confirmedBodyFields rend, sans doublon, les champs du corps des verbes
// qu'un jeton ne fait qu'après confirmation.
// readingsWithoutBox rend, de chaque lecture sans case, la fin de la clé de
// son libellé.
func readingsWithoutBox() []string {
	var ends []string
	for _, reading := range verb.Default.Readings() {
		if reading.Label == "" {
			ends = append(ends, strings.TrimPrefix(reading.LabelKey(), verb.ReadingLabelKey("")))
		}
	}
	return ends
}

func confirmedBodyFields() []string {
	var fields []string
	for _, offered := range verb.Default.All() {
		for _, route := range offered.Routes() {
			if !route.Token || !(route.AsksConfirmation() || route.Bounded) {
				continue
			}
			for _, field := range route.Body {
				if !slices.Contains(fields, field) {
					fields = append(fields, field)
				}
			}
		}
	}
	return fields
}
