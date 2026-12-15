import type { CopyConflict, CopyMachineNote, CopyPlan, PlannedCopy } from "../../api/directory";
import { Note } from "../../components/Card";
import { Pill } from "../../components/Pill";
import { List } from "../../components/Table";
import { useT, type Translate } from "../../i18n/context";
import "../../components/PlanView.scss";

// Le plan d'une copie d'environnement (C2 §3), montré avant d'écrire : ce que
// chaque service devient, ce que la copie laisse, ce qui l'arrête. Le serveur
// juge tout ; l'écran dit, il ne recalcule rien.
export function CopyPlanView({ plan }: { plan: CopyPlan }) {
  const t = useT();
  return (
    <>
      <p>
        <b>{titleOf(t, plan)}</b>
      </p>
      {plan.conflicts.length > 0 && (
        <Note tone="danger">
          <b>{t("copy_plan.blocked")}</b>
          <ul>
            {plan.conflicts.map((conflict) => (
              <li key={`${conflict.kind}-${conflict.subject}`}>{conflictText(t, conflict)}</li>
            ))}
          </ul>
        </Note>
      )}
      {plan.services.length === 0 ? <Note tone="neutral">{t("copy_plan.nothing")}</Note> : <CopiedServices plan={plan} />}
      {plan.machines.map((note) => (
        <Note key={`${note.machine_id}-${note.kind}`} tone="warn">
          {machineText(t, note)}
        </Note>
      ))}
      {plan.copied_once.length > 0 && <Note tone="neutral">{t("copy_plan.copied_once", plan.copied_once.join(", "))}</Note>}
      {plan.recreate.length > 0 && <Note tone="neutral">{t("copy_plan.recreate", plan.recreate.join(", "))}</Note>}
      <p className="muted">{t("copy_plan.declares")}</p>
    </>
  );
}

function CopiedServices({ plan }: { plan: CopyPlan }) {
  const t = useT();
  return (
    <List>
      {plan.services.map((service) => (
        <div className="plan-change" key={service.source_id}>
          <div className="plan-head">
            <Pill tone="ok" dot={false}>
              {t("copy_plan.copied")}
            </Pill>
            <b>{service.name}</b>
            <span className="mono muted">{service.folder}</span>
            {service.addresses.map((address) => (
              <span className="mono muted" key={address}>
                {address}
              </span>
            ))}
          </div>
          {noteLines(t, service).map((line) => (
            <p className="plan-note" key={line}>
              {line}
            </p>
          ))}
        </div>
      ))}
    </List>
  );
}

// Ce que la copie d'un service laisse ou demande, une ligne chacun : un port
// pris, une variable à saisir, une sonde, une adresse sans index ni mot de
// passe, le port qui sert d'entrée faute d'adresse.
function noteLines(t: Translate, service: PlannedCopy): string[] {
  const lines: string[] = [];
  const reachable = service.addresses.length > 0;
  for (const port of service.dropped_ports) {
    lines.push(t(reachable ? "copy_plan.port_taken_address" : "copy_plan.port_taken", port, service.machine_name));
  }
  if (service.port_only.length > 0) {
    lines.push(t("copy_plan.port_only", service.name, service.port_only.join(", ")));
  }
  for (const name of service.variables) {
    lines.push(t("copy_plan.variable", name));
  }
  for (const name of service.paused_probes) {
    lines.push(t("copy_plan.probe_paused", name));
  }
  for (const name of service.skipped_probes) {
    lines.push(t("copy_plan.probe_skipped", name));
  }
  for (const address of service.addresses) {
    lines.push(t("copy_plan.noindex", address));
  }
  for (const host of service.passwords_not_copied) {
    lines.push(t("copy_plan.password", host));
  }
  return lines;
}

function titleOf(t: Translate, plan: CopyPlan): string {
  const machine = plan.services[0]?.machine_name ?? "";
  if (plan.machine_id === "" || machine === "") {
    return t("copy_plan.title_same", plan.source_name, plan.name);
  }
  return t("copy_plan.title_on", plan.source_name, plan.name, machine);
}

function machineText(t: Translate, note: CopyMachineNote): string {
  return t(note.kind === "no_proxy" ? "copy_plan.machine_no_proxy" : "copy_plan.machine_no_base_domain", note.machine_name);
}

function conflictText(t: Translate, conflict: CopyConflict): string {
  return t(`copy_plan.conflict_${conflict.kind}`, conflict.subject);
}
