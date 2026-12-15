import type { ReactNode } from "react";

import type { DiagnosisAlerts, DiagnosisOnline, DiagnosisOrders, DiagnosisRun, InfoState, MachineDiagnosis, ServiceDiagnosis } from "../api/diagnosis";
import { useI18n, useT, type Translate } from "../i18n/context";
import { stateTones } from "../lib/actions";
import { orderKindLabel } from "../lib/agentUpdate";
import { formatWhen, seenAgo } from "../lib/time";
import { formatBytes } from "../lib/units";
import { reasonText } from "./ActionsCard";
import { Card, CardBody, CardHeader, KeyValue, Note } from "./Card";
import { CapturedLines } from "./CapturedLines";
import { Pill } from "./Pill";
import { PlainText } from "./PlainText";
import { StepTrail } from "./StepTrail";

// Le dossier de diagnostic (G1), rendu en sections : le serveur a dit l'état
// de chaque information, l'écran l'affiche. Une information absente se dit
// absente ; un texte de tiers passe par PlainText, avec sa source.

// Ce qu'une section dit quand le serveur n'a pas l'information.
function absentWord(t: Translate, state: InfoState | "not_captured"): string {
  return t(`diagnosis.absent_${state}`);
}

// Une section : son titre à gauche, son contenu à droite.
function Section({ title, children }: { title: string; children: ReactNode }) {
  return <KeyValue label={title} value={<span className="stack">{children}</span>} />;
}

function OnlineLine({ online, now }: { online: DiagnosisOnline; now: number }) {
  const t = useT();
  const seen = online.last_signal_at === undefined || online.signal !== "observed" ? null : online.last_signal_at;
  return (
    <span className="cluster">
      <Pill tone={online.state === "online" ? "ok" : "warn"}>{t(`state.${online.state}`)}</Pill>
      <span className="secondary">{seenAgo(t, seen, now)}</span>
    </span>
  );
}

function RunLine({ run, now }: { run: DiagnosisRun; now: number }) {
  const t = useT();
  return (
    <span className="stack">
      <span className="cluster">
        <Pill tone={stateTones[run.state as keyof typeof stateTones] ?? "neutral"}>{t(`action.state_${run.state}`)}</Pill>
        <span className="secondary">
          {orderKindLabel(t, run.kind)} · {formatWhen(run.requested_at, now)}
        </span>
      </span>
      {run.reason !== undefined && <span className="secondary">{reasonText(t, run.reason.text)}</span>}
      {run.output.state === "withheld" && <span className="secondary muted">{absentWord(t, "withheld")}</span>}
      {run.output.lines.length > 0 && <PlainText source={t("diagnosis.source_command_output")} text={run.output.lines.map((line) => line.text.text).join("\n")} />}
    </span>
  );
}

function OrdersList({ orders, now }: { orders: DiagnosisOrders; now: number }) {
  const t = useT();
  if (orders.runs.length === 0) {
    return <span className="muted">{t("diagnosis.no_orders")}</span>;
  }
  return (
    <>
      {orders.runs.map((run) => (
        <RunLine key={run.id} run={run} now={now} />
      ))}
    </>
  );
}

function AlertsList({ alerts }: { alerts: DiagnosisAlerts }) {
  const t = useT();
  if (alerts.open.length === 0) {
    return <span className="muted">{t("diagnosis.no_alerts")}</span>;
  }
  return (
    <>
      {alerts.open.map((alert) => (
        <span key={alert.id}>{t(`alert.kind_${alert.kind}`)}</span>
      ))}
    </>
  );
}

// Les sections que la coupe du dossier a entamées.
function TruncatedNote({ sections }: { sections: readonly string[] }) {
  const t = useT();
  if (sections.length === 0) {
    return null;
  }
  return <Note tone="warn">{t("diagnosis.truncated", sections.map((name) => t(`diagnosis.section_${name}`)).join(", "))}</Note>;
}

// « Santé » : le dossier d'un service, dans l'onglet Vue.
export function ServiceHealth({ document, now }: { document: ServiceDiagnosis; now: number }) {
  const t = useT();
  const gesture = document.gesture;
  return (
    <Card>
      <CardHeader title={t("diagnosis.service_title")} aside={t("diagnosis.service_text")} />
      <CardBody gap={10}>
        <TruncatedNote sections={document.truncated} />
        <Section title={t("diagnosis.section_state")}>
          {document.state.state === "observed" ? <span>{t(`diagnosis.life_${document.state.value ?? "unknown"}`)}</span> : <span className="muted">{absentWord(t, document.state.state)}</span>}
          <OnlineLine online={document.online} now={now} />
        </Section>
        <Section title={t("diagnosis.section_gesture")}>
          {gesture.run === null ? <span className="muted">{t("diagnosis.no_orders")}</span> : <RunLine run={gesture.run} now={now} />}
          {gesture.steps.length > 0 && <StepTrail steps={gesture.steps.map(({ detail, ...step }) => (detail === undefined ? step : { ...step, detail: detail.text }))} />}
        </Section>
        <Section title={t("diagnosis.section_health")}>
          {document.health.state === "observed" ? (
            document.health.units.map((unit) => (
              <span key={unit.unit} className="cluster">
                <span className="mono">{unit.unit}</span>
                <span className="secondary">{t(`diagnosis.docker_${unit.state}`)}</span>
                {unit.health !== undefined && unit.health !== "" && <span className="secondary">{t(`container.health_${unit.health}`)}</span>}
                {unit.restart_count > 0 && <span className="secondary">{t("diagnosis.restarts", unit.restart_count)}</span>}
              </span>
            ))
          ) : (
            <span className="muted">{absentWord(t, document.health.state)}</span>
          )}
        </Section>
        <Section title={t("diagnosis.section_logs")}>
          {document.logs.captures.length > 0 ? document.logs.captures.map((capture) => <CapturedLines key={`${capture.unit.text}${capture.captured_at}`} capture={capture} />) : <span className="muted">{absentWord(t, document.logs.state)}</span>}
        </Section>
        <Section title={t("diagnosis.section_missing")}>
          {document.variables_missing.state !== "observed" ? (
            <span className="muted">{absentWord(t, document.variables_missing.state)}</span>
          ) : document.variables_missing.names.length === 0 ? (
            <span className="muted">{t("diagnosis.none")}</span>
          ) : (
            <PlainText text={document.variables_missing.names.join("\n")} />
          )}
        </Section>
        <Section title={t("diagnosis.section_address")}>
          <span className="muted">{absentWord(t, document.address.state)}</span>
        </Section>
        <Section title={t("diagnosis.section_backup")}>
          <span className="muted">{absentWord(t, document.backup.state)}</span>
        </Section>
      </CardBody>
    </Card>
  );
}

// « Diagnostic » : le dossier d'une machine, sur sa fiche.
export function MachineDiagnostic({ document, now }: { document: MachineDiagnosis; now: number }) {
  const { t, language } = useI18n();
  const subject = document.subject;
  return (
    <Card>
      <CardHeader title={t("diagnosis.machine_title")} aside={t("diagnosis.machine_text")} />
      <CardBody gap={10}>
        <TruncatedNote sections={document.truncated} />
        <Section title={t("diagnosis.section_state")}>
          <OnlineLine online={document.online} now={now} />
        </Section>
        <Section title={t("diagnosis.section_identity")}>
          {[subject.hostname, subject.os, subject.agent_version].map((field, position) =>
            field.state === "observed" ? <PlainText key={position} source={t("diagnosis.source_host_name")} text={field.text?.text ?? ""} /> : <span key={position} className="muted">{absentWord(t, field.state)}</span>,
          )}
        </Section>
        <Section title={t("diagnosis.section_gesture")}>
          {document.gesture.state === "in_progress" ? <span>{orderKindLabel(t, document.gesture.kind ?? "")}</span> : <span className="muted">{t("diagnosis.idle")}</span>}
        </Section>
        <Section title={t("diagnosis.section_disk")}>
          {document.disk.state === "observed" ? (
            document.disk.mounts.map((mount) => (
              <span key={mount.mount_point.text} className="cluster">
                <PlainText text={mount.mount_point.text} />
                <Pill tone={mount.full ? "danger" : "neutral"} dot={false}>
                  {t("diagnosis.used_percent", mount.used_percent)}
                </Pill>
                <span className="secondary">{formatBytes(t, language, mount.free)}</span>
              </span>
            ))
          ) : (
            <span className="muted">{absentWord(t, document.disk.state)}</span>
          )}
        </Section>
        <Section title={t("diagnosis.section_maintenance")}>
          {document.maintenance.state === "observed" ? (
            <span>
              {t("diagnosis.pending", document.maintenance.pending ?? 0, document.maintenance.security ?? 0)}
              {document.maintenance.reboot_required === true && ` · ${t("diagnosis.reboot")}`}
            </span>
          ) : (
            <span className="muted">{absentWord(t, "not_observed")}</span>
          )}
        </Section>
        <Section title={t("diagnosis.section_exposure")}>
          {document.exposure.state === "observed" ? <span>{t("diagnosis.listening", document.exposure.listening ?? 0, document.exposure.unexplained ?? 0)}</span> : <span className="muted">{absentWord(t, document.exposure.state)}</span>}
        </Section>
        <Section title={t("diagnosis.section_alerts")}>
          <AlertsList alerts={document.alerts} />
        </Section>
        <Section title={t("diagnosis.section_gaps")}>
          {document.gaps.state === "observed" ? <span>{t("diagnosis.gaps", document.gaps.services.length, document.gaps.undeclared)}</span> : <span className="muted">{absentWord(t, document.gaps.state)}</span>}
        </Section>
        <Section title={t("diagnosis.section_orders")}>
          <OrdersList orders={document.orders} now={now} />
        </Section>
      </CardBody>
    </Card>
  );
}
