import { useState } from "react";

import { replaceMachine, useMachines, type Replacement } from "../api/machines";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import { Button } from "./Button";
import { TokenBox } from "./Copy";
import { Failure } from "./Failure";
import { Field, Input } from "./Field";
import { MachineSelect } from "./MachineSelect";
import { Modal, ModalCancel } from "./Modal";

// « Remplacer par cette machine » : depuis la fiche d'une machine hors ligne,
// ses services passent sur une autre, dans le même dossier ; leurs données
// reviennent de la dernière sauvegarde externe. Le nom de la machine perdue se
// tape, comme pour tout ce qui ne se défait pas ; le serveur le juge.
export function ReplaceMachineDialog({ machine, onClose }: { machine: { id: string; name: string }; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const machines = useMachines();
  const [by, setBy] = useState("");
  const [typedName, setTypedName] = useState("");
  const [replacement, setReplacement] = useState<Replacement | null>(null);
  const candidates = (machines.data?.machines ?? []).filter((candidate) => candidate.id !== machine.id && candidate.presence === "online");
  const confirm = () => {
    action.run(() => replaceMachine(machine.id, by, typedName), { topic: "all", onDone: setReplacement });
  };

  return (
    <Modal
      title={t("machine.replace")}
      onClose={onClose}
      dirty={replacement === null && typedName !== ""}
      closable={replacement === null}
      actions={
        replacement === null ? (
          <>
            <ModalCancel />
            <Button variant="danger" icon="refresh" onClick={confirm} disabled={by === "" || typedName === "" || action.busy}>
              {t("machine.replace_confirm")}
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>{t("modal.close")}</Button>
        )
      }
    >
      {replacement === null ? (
        <>
          <p>{t("machine.replace_question", machine.name)}</p>
          <Field label={t("machine.replace_by")} htmlFor="replace-machine-by">
            <MachineSelect id="replace-machine-by" machines={candidates} value={by} onChange={setBy} />
          </Field>
          <Field label={t("machine.replace_name_label", machine.name)} htmlFor="replace-machine-name">
            <Input id="replace-machine-name" type="text" value={typedName} onChange={(event) => setTypedName(event.target.value)} autoComplete="off" />
          </Field>
          <Failure error={action.error} />
        </>
      ) : (
        <>
          <p>{t("machine.replace_started", Object.keys(replacement.subjects).length)}</p>
          {replacement.not_restored.length > 0 && <p>{t("machine.replace_not_restored", replacement.not_restored.join(", "))}</p>}
          {replacement.trust_lines.map((line) => (
            <div key={line.machine_id}>
              <p>{t("machine.replace_trust", line.machine_name)}</p>
              <TokenBox value={line.line} />
            </div>
          ))}
        </>
      )}
    </Modal>
  );
}
