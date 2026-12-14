import {
  alertKinds,
  type Alert,
  type AlertKind,
  type AlertObject,
  type AlertSeverity,
  type Channel,
  type AlertCategory,
  type ChannelFormat,
  type ChannelRequest,
  type ChannelTest,
  type Delivery,
  type Mute,
  type MuteRequest,
  type MuteTargetKind,
} from "../api/alerts";
import type { ResourceName, ResourceThresholds } from "../api/session";
import type { Tone } from "./tone";
import type { Translate } from "../i18n/context";
import { daysUntil } from "./certificates";
import { backupsPath } from "./backups";
import { probePath } from "./probes";
import { fromLocalInput } from "./status";
import { formatClock, formatDay, formatDuration, formatWhen, since } from "./time";

// Ce qu'une alerte dit : le fait, la cause, puis ce qu'on peut faire. Les
// mêmes clés que le canal, remplies ici avec les faits de l'API.
interface AlertText {
  fact: string;
  cause: string;
  action: string;
}

export const severityTones: Record<AlertSeverity, Tone> = {
  attention: "warn",
  danger: "danger",
};

// Le seuil d'alert.RestartLoopThreshold : trois redémarrages dans la fenêtre.
const restartLoopThreshold = 3;

function isRestartLoop(alert: Alert): boolean {
  return (alert.kind === "service_down" || alert.kind === "service_restart") && (alert.details.count ?? 0) >= restartLoopThreshold;
}

// La fenêtre de la moyenne du produit (alert.DefaultRule), pour une alerte
// ouverte avant que sa fenêtre ne soit notée.
const defaultWindowMinutes = 15;

export function describeAlert(t: Translate, alert: Alert, now: number, thresholds: Record<ResourceName, ResourceThresholds>): AlertText {
  const machine = alert.machine_name !== "" ? alert.machine_name : t("alert.no_machine");
  const object = alert.object.name;
  const details = alert.details;
  // Arrêté ou relancé, un conteneur qui plante en boucle se dit pareil :
  // c'est la même alerte, dont le type suit l'état du moment.
  if (isRestartLoop(alert)) {
    return {
      fact: t("alert.fact_service_restart_loop"),
      cause: t("alert.cause_service_restart_loop", object, machine, details.count ?? 0, details.exit_code ?? 0),
      action: t("alert.action_service_restart"),
    };
  }
  switch (alert.kind) {
    case "machine_lost":
      return lines(t, alert.kind, [], [object, formatDuration(t, details.since ? since(details.since, now) : 0)]);
    case "service_down":
      if (details.reason === "oom") {
        return {
          fact: t("alert.fact_service_down_oom"),
          cause: t("alert.cause_service_down_oom", object, machine),
          action: t("alert.action_service_down_oom"),
        };
      }
      if (details.reason === "killed") {
        return {
          fact: t("alert.fact_service_down_killed"),
          cause: t("alert.cause_service_down_killed", object, machine),
          action: t("alert.action_service_down_killed"),
        };
      }
      return lines(t, alert.kind, [], [object, machine, details.exit_code ?? 0]);
    case "service_unhealthy":
      return lines(t, alert.kind, [], [object, machine]);
    case "service_restart":
      return lines(t, alert.kind, [], [object, machine, details.exit_code ?? 0]);
    case "job_late":
      if (details.reason === "never_pinged") {
        return {
          fact: t("alert.fact_job_late_never"),
          cause: t("alert.cause_job_late_never", object, formatDuration(t, details.since ? since(details.since, now) : 0)),
          action: t("alert.action_job_late_never"),
        };
      }
      return lines(t, alert.kind, [], [object]);
    case "job_failed":
      return lines(t, alert.kind, [], [object, details.exit_code ?? 0]);
    case "probe_down":
      return lines(t, alert.kind, [], [object, details.target ?? "", t(`probe.reason_${details.reason ?? "unreachable"}`)]);
    case "probe_password_removed":
      return lines(t, alert.kind, [], [object, details.target ?? ""]);
    case "cert_expiring":
      return lines(t, alert.kind, [], [details.target ?? "", details.not_after ? daysUntil(details.not_after, now) : 0]);
    case "cert_expired":
      return lines(t, alert.kind, [], [details.target ?? "", details.not_after ? -daysUntil(details.not_after, now) : 0]);
    case "cert_untrusted":
      return lines(t, alert.kind, [], [details.target ?? "", t(`alert.reason_${details.reason ?? "chain"}`)]);
    case "agent_rolled_back":
      return lines(t, alert.kind, [], [machine, details.target ?? "", t(`alert.rollback_cause_${details.reason ?? "timeout"}`)]);
    case "service_rolled_back":
      return serviceRolledBackText(t, alert, machine);
    case "disk_full":
      return lines(t, alert.kind, [details.percent ?? 0], [details.mount_point ?? object, machine, details.threshold ?? thresholds.disk.attention]);
    case "cpu_high":
      return lines(t, alert.kind, [details.percent ?? 0], [machine, details.window_minutes ?? defaultWindowMinutes, details.threshold ?? thresholds.cpu.attention]);
    case "memory_high":
      return lines(t, alert.kind, [details.percent ?? 0], [machine, details.window_minutes ?? defaultWindowMinutes, details.threshold ?? thresholds.memory.attention]);
    case "backup_stale":
      return backupStaleText(t, alert, now);
    case "backup_failed":
      return lines(t, alert.kind, [], [object, machine]);
    case "restore_test_stale":
      return restoreTestStaleText(t, alert, now);
    case "source_unprotected":
      return lines(t, alert.kind, [], [object, machine]);
    case "target_full":
      return lines(t, alert.kind, [], [object, Math.floor((details.bytes ?? 0) / 2 ** 20), details.count ?? 0]);
    case "clock_unsynced":
      return lines(t, alert.kind, [], [formatDuration(t, details.since ? since(details.since, now) : 0)]);
    case "release_key_retired":
      return lines(t, alert.kind, [], [details.target ?? "", formatDay(alert.opened_at)]);
    case "catalog_import_set_aside":
      return lines(t, alert.kind, [], [details.target ?? ""]);
    case "port_unexplained":
      return lines(t, alert.kind, [], [machine, details.target ?? ""]);
    case "ssh_key_unknown":
      return lines(t, alert.kind, [], [machine, details.count ?? 0, details.target ?? ""]);
    case "os_security_pending":
      return lines(t, alert.kind, [], [machine, details.count ?? 0, formatDuration(t, details.since ? since(details.since, now) : 0)]);
    case "os_reboot_pending":
      return lines(t, alert.kind, [], [machine, formatDuration(t, details.since ? since(details.since, now) : 0)]);
    case "totp_locked":
      return lines(t, alert.kind, [], [details.until ? formatWhen(details.until, now) : "", details.target ?? ""]);
    case "target_unreachable":
      return {
        fact: t("alert.fact_target_unreachable"),
        cause: t("alert.cause_target_unreachable", object, t(`alert.target_unreachable_${unreachableReasons.includes(details.reason ?? "") ? details.reason : "error"}`), details.count ?? 0),
        action: t("alert.action_target_unreachable"),
      };
  }
}

// Les raisons d'une cible injoignable (restic.ReasonTarget*) ; une autre se
// dit comme une erreur de rest-server.
const unreachableReasons = ["offline", "stopped", "error"];

// Le retour lui-même a pu échouer : la phrase change, pas les chiffres.
function serviceRolledBackText(t: Translate, alert: Alert, machine: string): AlertText {
  const causeArgs = [alert.object.name, machine, alert.details.target ?? "", alert.details.version ?? ""];
  const late = alert.details.late === true ? ` ${t("alert.late_report")}` : "";
  if (alert.details.reason !== "rollback_failed") {
    const text = lines(t, alert.kind, [], causeArgs);
    return { ...text, cause: text.cause + late };
  }
  return {
    fact: t("alert.fact_service_rollback_failed"),
    cause: t("alert.cause_service_rollback_failed", ...causeArgs) + late,
    action: t("alert.action_service_rollback_failed"),
  };
}

function ageSince(t: Translate, alert: Alert, now: number): string {
  return formatDuration(t, alert.details.since ? since(alert.details.since, now) : 0);
}

function backupStaleText(t: Translate, alert: Alert, now: number): AlertText {
  const age = ageSince(t, alert, now);
  const reason = alert.details.reason === "failed" || alert.details.reason === "refused" ? alert.details.reason : "none";
  return {
    fact: t("alert.fact_backup_stale", age),
    cause: t("alert.cause_backup_stale", alert.object.name, alert.machine_name !== "" ? alert.machine_name : t("alert.no_machine"), age, t(`alert.backup_stale_${reason}`)),
    action: t("alert.action_backup_stale"),
  };
}

// La cible sans le droit a un autre geste : la ligne grant, en root sur elle.
// Vers une destination externe, c'est la source qui vérifie : son droit à elle.
function restoreTestStaleText(t: Translate, alert: Alert, now: number): AlertText {
  const age = ageSince(t, alert, now);
  const machine = alert.machine_name !== "" ? alert.machine_name : t("alert.no_machine");
  const reason = alert.details.reason ?? "";
  const targetBlocked = reason === "verify_right_missing" || reason === "verify_right_unavailable";
  const sourceBlocked = reason === "produce_missing" || reason === "produce_unavailable";
  let action = "alert.action_restore_test_stale";
  if (targetBlocked) {
    action = "alert.action_restore_test_stale_right";
  } else if (sourceBlocked) {
    action = "alert.action_restore_test_stale_source_right";
  }
  return {
    fact: t("alert.fact_restore_test_stale", age),
    cause: t("alert.cause_restore_test_stale", alert.object.name, machine, age),
    action: t(action),
  };
}

function lines(t: Translate, kind: AlertKind, factArgs: (string | number)[], causeArgs: (string | number)[]): AlertText {
  return {
    fact: t(`alert.fact_${kind}`, ...factArgs),
    cause: t(`alert.cause_${kind}`, ...causeArgs),
    action: t(`alert.action_${kind}`),
  };
}

// L'état d'une alerte tel que la pastille le dit. « Lue » est l'acquittement
// de l'API : l'opérateur l'a lue, une aggravation la rend non lue.
type AlertState = "unseen" | "seen" | "resolved";

export function stateOf(alert: Pick<Alert, "status" | "acknowledged_at">): AlertState {
  if (alert.status === "resolved") {
    return "resolved";
  }
  return alert.acknowledged_at !== null ? "seen" : "unseen";
}

export const alertStateTones: Record<AlertState, Tone> = {
  unseen: "danger",
  seen: "accent",
  resolved: "ok",
};

// La boîte de réception : les ouvertes que personne n'a lues en tête, les
// lues ensuite. L'ordre du serveur (les plus graves d'abord) est gardé dans
// chaque moitié. Les résolues forment l'historique, lu à part.
export function inboxOf(open: Alert[]): { unseen: Alert[]; seen: Alert[] } {
  return {
    unseen: open.filter((alert) => stateOf(alert) === "unseen"),
    seen: open.filter((alert) => stateOf(alert) === "seen"),
  };
}

// Les filtres de la boîte, dans l'adresse (?gravite=danger&genre=disk_full…) :
// un lien les partage, un rechargement les garde. Vide : pas de filtre.
export interface AlertFilter {
  severity: AlertSeverity | "";
  kind: AlertKind | "";
  machineID: string;
  serviceID: string;
}

const filterParameters = { severity: "gravite", kind: "genre", machineID: "machine", serviceID: "service" } as const;

// Une valeur inconnue de l'adresse ne filtre rien.
export function alertFilterOf(params: URLSearchParams): AlertFilter {
  const severity = params.get(filterParameters.severity);
  const kind = params.get(filterParameters.kind);
  return {
    severity: alertSeverities.find((candidate) => candidate === severity) ?? "",
    kind: alertKinds.find((candidate) => candidate === kind) ?? "",
    machineID: params.get(filterParameters.machineID) ?? "",
    serviceID: params.get(filterParameters.serviceID) ?? "",
  };
}

// L'adresse après le choix d'un filtre ; vide, il quitte l'adresse.
export function withAlertFilter(params: URLSearchParams, field: keyof AlertFilter, value: string): URLSearchParams {
  const next = new URLSearchParams(params);
  if (value === "") {
    next.delete(filterParameters[field]);
  } else {
    next.set(filterParameters[field], value);
  }
  return next;
}

export function isFiltering(filter: AlertFilter): boolean {
  return filter.severity !== "" || filter.kind !== "" || filter.machineID !== "" || filter.serviceID !== "";
}

export function filterAlerts(alerts: Alert[], filter: AlertFilter): Alert[] {
  return alerts.filter(
    (alert) =>
      (filter.severity === "" || alert.severity === filter.severity) &&
      (filter.kind === "" || alert.kind === filter.kind) &&
      (filter.machineID === "" || alert.machine_id === filter.machineID) &&
      (filter.serviceID === "" || alert.service_id === filter.serviceID),
  );
}

// Ce que les filtres proposent : seulement ce que les alertes lues portent,
// pour qu'aucun choix ne mène à une liste vide, et le choix déjà posé quand
// aucune alerte ne le porte plus (l'adresse le garde, le menu le montre).
interface FilterChoices {
  kinds: AlertKind[];
  machines: { id: string; name: string }[];
  serviceIDs: string[];
}

export function filterChoicesOf(alerts: Alert[], chosen: AlertFilter): FilterChoices {
  const machines = new Map<string, string>();
  const serviceIDs = new Set<string>();
  for (const alert of alerts) {
    if (alert.machine_id !== "") {
      machines.set(alert.machine_id, alert.machine_name);
    }
    if (alert.service_id !== "") {
      serviceIDs.add(alert.service_id);
    }
  }
  if (chosen.machineID !== "" && !machines.has(chosen.machineID)) {
    machines.set(chosen.machineID, chosen.machineID);
  }
  if (chosen.serviceID !== "") {
    serviceIDs.add(chosen.serviceID);
  }
  return {
    kinds: alertKinds.filter((kind) => kind === chosen.kind || alerts.some((alert) => alert.kind === kind)),
    machines: [...machines].map(([id, name]) => ({ id, name })).sort((left, right) => left.name.localeCompare(right.name)),
    serviceIDs: [...serviceIDs],
  };
}

// Où mène un objet : sa fiche ; un volume, sa machine ; une sauvegarde, une
// source ou une cible, la page Sauvegardes ; un service, sa fiche de l'annuaire.
export function objectPath(object: AlertObject, machineID: string): string | null {
  switch (object.kind) {
    case "machine":
      return `/machines/${object.id}`;
    case "container":
      return `/services/conteneurs/${object.id}`;
    case "heartbeat":
      return `/taches/${object.id}`;
    case "probe":
      return probePath(object.id);
    case "volume":
      return machineID !== "" ? `/machines/${machineID}` : null;
    case "backup":
      return backupsPath;
    case "service":
      return `/services/annuaire/${object.id}`;
    case "account":
    case "server":
      return null;
  }
}

// Le sous-titre de la page : rien, tout lu, ou ce qui reste à lire.
export function alertsSubtitle(t: Translate, open: number, unacknowledged: number): string {
  if (open === 0) {
    return t("alerts.subtitle_none");
  }
  if (unacknowledged === 0) {
    return t("alerts.subtitle_acknowledged", open);
  }
  return t("alerts.subtitle_open", open, unacknowledged);
}

// Pourquoi une livraison a échoué, par les mots du catalogue.
export function deliveryReason(t: Translate, delivery: Pick<Delivery, "reason" | "code">): string {
  if (delivery.reason === "status") {
    return t("alert.delivery_reason_status", delivery.code);
  }
  // Un refus du relais porte son code SMTP : c'est lui qu'on cherche dans la doc du relais.
  if (delivery.reason.startsWith("smtp_") && delivery.code > 0) {
    return t("alert.smtp_code", t(`alert.delivery_reason_${delivery.reason}`), delivery.code);
  }
  return t(`alert.delivery_reason_${delivery.reason}`);
}

// L'échec d'une livraison : son motif, et l'heure de l'essai suivant s'il y
// en a un.
export function deliveryFailure(t: Translate, delivery: Pick<Delivery, "reason" | "code" | "next_attempt_at">): string {
  const reason = deliveryReason(t, delivery);
  if (delivery.next_attempt_at === null) {
    return reason;
  }
  return `${reason} · ${t("alert.delivery_retry", formatClock(delivery.next_attempt_at))}`;
}

// Ce qu'a donné l'envoi d'essai d'un canal : le code reçu, ou le motif.
export function channelTestResult(t: Translate, test: ChannelTest): string {
  if (!test.ok) {
    return t("channel.test_failed", deliveryReason(t, test));
  }
  // Un e-mail n'a pas de code HTTP : le relais l'a accepté, c'est tout ce qu'on sait.
  return test.code > 0 ? t("channel.test_ok", test.code) : t("channel.test_accepted");
}

export const deliveryTones: Record<Delivery["status"], Tone> = {
  pending: "neutral",
  delivered: "ok",
  failed: "danger",
  held: "warn",
  muted: "neutral",
};

// Ce qu'un silence vise, en une phrase : le type, l'objet, les deux, ou tout.
export function muteTargets(t: Translate, mute: Pick<Mute, "kind" | "target">): string {
  const kind = mute.kind !== "" ? t(`alert.kind_${mute.kind}`) : "";
  const object = mute.target.kind !== "" ? mute.target.name : "";
  if (kind !== "" && object !== "") {
    return t("silence.targets_both", kind, object);
  }
  if (kind !== "") {
    return t("silence.targets_kind", kind);
  }
  if (object !== "") {
    return t("silence.targets_object", object);
  }
  return t("silence.targets_all");
}

// L'état d'un silence tel que la pastille le dit.
export type MuteState = "active" | "planned" | "expired";

export function muteStateOf(mute: Pick<Mute, "active" | "starts_at">, now: number): MuteState {
  if (mute.active) {
    return "active";
  }
  return Date.parse(mute.starts_at) > now ? "planned" : "expired";
}

// Les durées qu'un silence propose, en minutes.
export const silenceDurations: readonly { key: string; minutes: number }[] = [
  { key: "1h", minutes: 60 },
  { key: "4h", minutes: 4 * 60 },
  { key: "24h", minutes: 24 * 60 },
  { key: "7d", minutes: 7 * 24 * 60 },
];

// Le formulaire d'un silence, tel que l'opérateur le règle. La page le
// pré-remplit depuis l'adresse (type, cible) quand elle vient d'une alerte ;
// targetName ne sert qu'à montrer un conteneur non déclaré, qu'aucune liste
// ne propose. startsAt est la valeur d'un champ datetime-local ; vide : tout
// de suite.
interface MuteFormValues {
  kind: AlertKind | "";
  targetKind: MuteTargetKind;
  targetID: string;
  targetName: string;
  startsAt: string;
  minutes: number;
  reason: string;
  announce: boolean;
  publicTitle: string;
}

const defaultSilenceMinutes = 60;

export const emptyMuteForm: MuteFormValues = {
  kind: "",
  targetKind: "",
  targetID: "",
  targetName: "",
  startsAt: "",
  minutes: defaultSilenceMinutes,
  reason: "",
  announce: false,
  publicTitle: "",
};

// Seul un objet du répertoire peut s'annoncer : une page de statut n'en
// montre pas d'autres.
// Ce que les réglages repliés d'un silence acceptent, en clair : « tous les
// types, dès maintenant ».
export function muteSettingsHint(t: Translate, values: Pick<MuteFormValues, "kind" | "startsAt">): string {
  const kind = values.kind === "" ? t("silence.hint_kind_any") : t(`alert.kind_${values.kind}`);
  const start = values.startsAt === "" ? t("silence.hint_start_now") : t("silence.hint_start_at", values.startsAt.replace("T", " "));
  return `${kind}, ${start}`;
}

export function canAnnounce(values: Pick<MuteFormValues, "targetKind" | "targetID">): boolean {
  return values.targetID !== "" && announceableKinds.includes(values.targetKind);
}

const announceableKinds: readonly MuteTargetKind[] = ["machine", "service", "probe", "heartbeat"];

// Un genre sans objet choisi ne vise rien : le serveur reçoit « tout ».
export function muteRequestOf(values: MuteFormValues): MuteRequest {
  const announced = values.announce && canAnnounce(values);
  return {
    kind: values.kind,
    target_kind: values.targetID !== "" ? values.targetKind : "",
    target_id: values.targetID,
    reason: values.reason,
    starts_at: fromLocalInput(values.startsAt),
    duration_minutes: values.minutes,
    announce: announced,
    public_title: announced ? values.publicTitle : "",
  };
}

// Les fenêtres des canaux et des silences, sur la page Paramètres.
export const newChannelPath = "/parametres/canaux/nouveau";
export const newMutePath = "/parametres/silences/nouveau";

export function channelPathOf(id: number | string): string {
  return `/parametres/canaux/${encodeURIComponent(String(id))}`;
}

// Ce qu'on fait taire depuis une alerte : son objet, ou ce qui le porte. Un
// volume se tait par le disque de sa machine, un conteneur par son service
// déclaré quand il en a un, un service par lui-même.
function muteTargetOf(alert: Pick<Alert, "kind" | "object" | "machine_id" | "machine_name" | "service_id">): { kind: AlertKind | ""; targetKind: MuteTargetKind; targetID: string; targetName: string } {
  switch (alert.object.kind) {
    case "volume":
    case "backup":
      return { kind: alert.kind, targetKind: "machine", targetID: alert.machine_id, targetName: alert.machine_name };
    case "container":
      if (alert.service_id !== "") {
        return { kind: alert.kind, targetKind: "service", targetID: alert.service_id, targetName: "" };
      }
      return { kind: alert.kind, targetKind: "container", targetID: alert.object.id, targetName: alert.object.name };
    case "service":
      return { kind: alert.kind, targetKind: "service", targetID: alert.object.id, targetName: "" };
  }
  if (alert.object.kind === "account" || alert.object.kind === "server") {
    return { kind: alert.kind, targetKind: "", targetID: "", targetName: "" };
  }
  return { kind: alert.kind, targetKind: alert.object.kind, targetID: alert.object.id, targetName: alert.object.name };
}

// L'adresse de la fenêtre du silence, pré-remplie depuis l'alerte.
export function mutePathOf(alert: Pick<Alert, "kind" | "object" | "machine_id" | "machine_name" | "service_id">): string {
  const target = muteTargetOf(alert);
  const query = new URLSearchParams({ kind: target.kind, target_kind: target.targetKind, target_id: target.targetID, target_name: target.targetName });
  return `${newMutePath}?${query.toString()}`;
}

// Les listes fermées du formulaire d'un canal, dans son ordre.
export const channelFormats: readonly ChannelFormat[] = ["json", "text", "discord", "slack", "email", "matrix"];
export const alertSeverities: readonly AlertSeverity[] = ["attention", "danger"];
export const alertCategories: readonly AlertCategory[] = ["machines", "services", "jobs", "probes", "backups", "updates", "access"];

// Le formulaire d'un canal. Le secret (ou le jeton d'un bot Matrix) ne
// revient jamais du serveur : le champ part vide, et vide il garde celui
// qui est enregistré ; clearSecret le retire.
interface ChannelFormValues {
  name: string;
  url: string;
  format: ChannelFormat;
  destination: string;
  secret: string;
  clearSecret: boolean;
  minSeverity: AlertSeverity;
  notifyResolve: boolean;
  receivesAudit: boolean;
  // Vide : toutes les alertes.
  categories: AlertCategory[];
  attachLogs: boolean;
  enabled: boolean;
}

export const emptyChannelForm: ChannelFormValues = {
  name: "",
  url: "",
  format: "json",
  destination: "",
  secret: "",
  clearSecret: false,
  minSeverity: "attention",
  notifyResolve: true,
  receivesAudit: false,
  categories: [],
  // Oui par défaut, comme le serveur pour un canal d'avant la case.
  attachLogs: true,
  enabled: true,
};

// Ce que les réglages repliés d'un canal acceptent, en clair : « dès Attention,
// avec les résolutions ».
export function channelSettingsHint(t: Translate, values: Pick<ChannelFormValues, "minSeverity" | "notifyResolve" | "receivesAudit" | "categories" | "attachLogs" | "enabled">): string {
  return [
    values.categories.length === 0 ? t("channel.hint_categories_all") : values.categories.map((category) => t(`channel.category_short_${category}`)).join(", "),
    t("channel.hint_from", t(`alert.severity_${values.minSeverity}`)),
    t(values.notifyResolve ? "channel.hint_resolve_on" : "channel.hint_resolve_off"),
    ...(values.receivesAudit ? [t("channel.hint_audit")] : []),
    ...(values.attachLogs ? [t("channel.hint_logs")] : []),
    ...(values.enabled ? [] : [t("channel.hint_disabled")]),
  ].join(", ");
}

// Un webhook n'a pas de destination : le champ part vide.
export function channelFormOf(channel: Channel): ChannelFormValues {
  return {
    name: channel.name,
    url: channel.url,
    format: channel.format,
    destination: channel.destination ?? "",
    secret: "",
    clearSecret: false,
    minSeverity: channel.min_severity,
    notifyResolve: channel.notify_resolve,
    receivesAudit: channel.receives_audit,
    categories: channel.categories,
    attachLogs: channel.attach_logs,
    enabled: channel.enabled,
  };
}

export function channelRequestOf(values: ChannelFormValues): ChannelRequest {
  return {
    name: values.name,
    url: values.url,
    format: values.format,
    destination: values.destination,
    secret: values.secret,
    clear_secret: values.clearSecret,
    min_severity: values.minSeverity,
    notify_resolve: values.notifyResolve,
    receives_audit: values.receivesAudit,
    categories: values.categories,
    attach_logs: values.attachLogs,
    enabled: values.enabled,
  };
}

// Les canaux et les silences vivaient sous /alertes/canaux et /alertes/silences,
// en onglets de la page Alertes : ils sont sous Paramètres › Notifications. Un
// lien d'avant mène à la fenêtre qu'il ouvrait, ou à la section quand c'était
// l'onglet ; un autre onglet (lues, résolues) mène à la boîte.
export function renamedAlertLocation(pathname: string): { pathname: string; hash: string } {
  const [, , section = "", ...rest] = pathname.split("/");
  const base = section === "canaux" || section === "silences" ? `/parametres/${section}` : null;
  if (base === null) {
    return { pathname: "/alertes", hash: "" };
  }
  return rest.length === 0 || rest[0] === "" ? { pathname: "/parametres", hash: "#notifications" } : { pathname: `${base}/${rest.join("/")}`, hash: "" };
}
