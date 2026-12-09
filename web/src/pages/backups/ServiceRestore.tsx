import { useEffect, useState, type ReactNode } from "react";

import { restorationPath, restoreResticInPlace, tryResticRestore, type BackupProtection, type BackupSource, type RestorationSteps } from "../../api/backups";
import { useMachineActions, type ActionRun } from "../../api/actions";
import { reasonText } from "../../components/ActionsCard";
import { ConfirmGesture } from "../../components/ConfirmGesture";
import type { MenuAction } from "../../components/MoreMenu";
import { Pill } from "../../components/Pill";
import { StepTrail } from "../../components/StepTrail";
import { useAction } from "../../hooks/useAction";
import { useResource } from "../../hooks/useResource";
import { useI18n, type Translate } from "../../i18n/context";
import { stateTones } from "../../lib/actions";
import { trialFindings, type TrialFinding } from "../../lib/restore";
import { formatBytes } from "../../lib/units";
import "./Restore.scss";

// Les deux gestes de restauration d'un service sauvegardé par restic : l'essai
// (R-E3-20, niveau 2 : à côté, contrôlé, effacé) et la restauration en place
// (R-E3-9, niveau 3 : on tape le nom du service ; interface seule, aucun
// jeton). Un geste que le serveur ferme reste au menu, grisé, avec sa raison :
// l'écran la lit (trial_blocked, in_place_blocked), il ne la recalcule pas.
export function useServiceRestore(
  source: BackupSource,
  protection: BackupProtection,
): { menu: MenuAction[]; error: ReturnType<typeof useAction>["error"]; dialogs: ReactNode; results: ReactNode } {
  const { t } = useI18n();
  const action = useAction();
  const [typing, setTyping] = useState(false);
  const [trials, setTrials] = useState<string[]>([]);
  const [restorations, setRestorations] = useState<string[]>([]);
  if (protection.origin !== "restic" || protection.scope !== "service") {
    return { menu: [], error: null, dialogs: null, results: null };
  }
  const closed = (blocked: string): { disabled: true; hint: string } | Record<string, never> => (blocked === "" ? {} : { disabled: true, hint: t(blocked) });
  const menu: MenuAction[] = [
    {
      label: t("backup.trial"),
      ...closed(protection.trial_blocked),
      onSelect: () =>
        action.run(() => tryResticRestore(source.machine_id, protection.id), {
          topic: "actions",
          onDone: (run) => setTrials((before) => [run.id, ...before]),
        }),
    },
    { label: t("backup.restore_in_place"), danger: true, ...closed(protection.in_place_blocked), onSelect: () => setTyping(true) },
  ];
  const dialogs = typing ? (
    <ConfirmGesture
      confirm={{ mode: "typeName", name: source.name, label: t("backup.restore_in_place_type", source.name) }}
      title={t("backup.restore_in_place")}
      question={t("backup.restore_in_place_question", source.name)}
      confirmLabel={t("backup.restore_in_place")}
      perform={async () => {
        const started = await restoreResticInPlace(source.machine_id, protection.id, source.name);
        setRestorations((before) => [started.subject, ...before]);
      }}
      onDone={() => setTyping(false)}
      onClose={() => setTyping(false)}
    >
      <p className="secondary">{t("backup.restore_in_place_plan")}</p>
      <p className="secondary">{t("backup.restore_in_place_limits")}</p>
    </ConfirmGesture>
  ) : null;
  const results = (
    <>
      {restorations.map((subject) => (
        <RestorationTrail key={subject} machineID={source.machine_id} backupID={protection.id} subject={subject} />
      ))}
      <TrialResults machineID={source.machine_id} runs={trials} />
    </>
  );
  return { menu, error: action.error, dialogs, results };
}

// Les étapes cochées d'une restauration en place, relues tant que la chaîne
// n'est pas finie : un maillon fait ne pousse pas toujours un signal de plus.
function RestorationTrail({ machineID, backupID, subject }: { machineID: string; backupID: string; subject: string }) {
  const { t } = useI18n();
  const steps = useResource<RestorationSteps>(() => restorationPath(machineID, backupID, subject));
  const finished = steps.data?.finished ?? false;
  const { reload } = steps;
  useEffect(() => {
    if (finished) {
      return;
    }
    const timer = setInterval(reload, 2000);
    return () => clearInterval(timer);
  }, [finished, reload]);
  if (steps.data === null || steps.data.steps.length === 0) {
    return null;
  }
  return (
    <>
      <StepTrail steps={steps.data.steps.map((one) => ({ key: one.key, state: one.state, at: one.at }))} />
      {steps.data.note !== "" && <p className="secondary">{t(steps.data.note)}</p>}
    </>
  );
}

// Ce que chaque essai a retrouvé, à mesure que la source le rapporte : l'état
// de l'ordre, la raison d'un refus ou d'un échec (la place libre qui manque, un
// export coupé), puis une ligne par partie retrouvée.
function TrialResults({ machineID, runs }: { machineID: string; runs: readonly string[] }) {
  const { t, language } = useI18n();
  const actions = useMachineActions(machineID);
  if (runs.length === 0) {
    return null;
  }
  const known = actions.data?.runs ?? [];
  return (
    <ul className="backup-restore-results">
      {runs.map((id) => {
        const run: ActionRun | undefined = known.find((candidate) => candidate.id === id);
        const state = run?.state ?? "sent";
        return (
          <li key={id}>
            <Pill small tone={stateTones[state]}>
              {t(`action.state_${state}`)}
            </Pill>
            {run !== undefined && run.reason !== "" && <span className="secondary">{reasonText(t, run.reason, run.fix)}</span>}
            {run !== undefined && trialFindings(run.output).map((finding, position) => <span key={position}>{findingText(t, language, finding)}</span>)}
          </li>
        );
      })}
    </ul>
  );
}

function findingText(t: Translate, language: string, finding: TrialFinding): string {
  switch (finding.kind) {
    case "folder":
      return t("backup.trial_folder", finding.files, formatBytes(t, language, finding.bytes));
    case "volume":
      return t("backup.trial_volume", finding.name, formatBytes(t, language, finding.bytes));
    case "database":
      return t(`backup.trial_database_${finding.complete}`, finding.name, formatBytes(t, language, finding.bytes));
  }
}
