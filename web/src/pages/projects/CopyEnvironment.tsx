import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router";

import { copyEnvironment, copyPlanOfRefusal, fetchCopyPlan, useFilteredServices, type CopyPlan, type Environment, type Project } from "../../api/directory";
import { failureOf, type ApiError } from "../../api/client";
import { useMachines } from "../../api/machines";
import { Button } from "../../components/Button";
import { Field, Input } from "../../components/Field";
import { MachineSelect } from "../../components/MachineSelect";
import { Modal, ModalCancel } from "../../components/Modal";
import { Failure } from "../../components/Failure";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useShowsMachine } from "../../hooks/useShowsMachine";
import { useT } from "../../i18n/context";
import { projectPagePath } from "../../lib/hierarchy";
import { CopyPlanView } from "../services/CopyPlan";

// « Copier production » (C2 §3) : le nom (prérempli) et la machine (la même
// que la source ; la question n'est posée que s'il y en a plusieurs), puis le
// plan, puis « Copier ». La copie déclare, ne déploie rien. Un plan que la
// source a périmé est refusé, et le plan d'aujourd'hui remplace celui qu'on lisait.
export function CopyEnvironment({ project, source, onClose, kindChoice }: { project: Project; source: Environment; onClose: () => void; kindChoice: ReactNode }) {
  const t = useT();
  const navigate = useNavigate();
  const action = useAction();
  const showsMachine = useShowsMachine();
  const machines = useMachines(showsMachine);
  const sourceServices = useFilteredServices({ machineID: "", projectID: "", environmentID: source.id, unplaced: false });
  const sourceMachines = [...new Set((sourceServices.data?.services ?? []).map((service) => service.machine_id))];
  const [name, setName] = useState("staging");
  const [chosenMachine, setChosenMachine] = useState<string | null>(null);
  const [plan, setPlan] = useState<CopyPlan | null>(null);
  const [planning, setPlanning] = useState(false);
  const [planFailure, setPlanFailure] = useState<ApiError | null>(null);
  // La même machine quand la source n'en a qu'une ; sinon « les mêmes machines ».
  const machineID = chosenMachine ?? (sourceMachines.length === 1 ? (sourceMachines[0] ?? "") : "");
  const trimmed = name.trim();

  const readPlan = async () => {
    setPlanning(true);
    setPlanFailure(null);
    try {
      setPlan(await fetchCopyPlan(source.id, trimmed, machineID));
    } catch (failure) {
      setPlanFailure(failureOf(failure));
    } finally {
      setPlanning(false);
    }
  };
  // Un plan que la source a périmé, ou qui retient, est refusé avec le plan
  // d'aujourd'hui : il remplace celui qu'on lisait, et le prochain clic
  // confirme celui-là.
  const copyAndKeepTheRefusedPlan = async (confirmed: CopyPlan) => {
    try {
      return await copyEnvironment(source.id, { name: trimmed, machine_id: machineID, plan_hash: confirmed.hash });
    } catch (failure) {
      const current = copyPlanOfRefusal(failure);
      if (current !== null) {
        setPlan(current);
      }
      throw failure;
    }
  };
  const copy = () => {
    if (plan === null) {
      return;
    }
    action.run(() => copyAndKeepTheRefusedPlan(plan), {
      topic: "all",
      onDone: (copied) => {
        onClose();
        navigate(projectPagePath(project.id, copied.name));
      },
    });
  };

  if (plan !== null) {
    return (
      <Modal
        title={t("project.environment_copy_title", source.name)}
        onClose={onClose}
        wide
        actions={
          <>
            <ModalCancel />
            <Button variant="primary" icon="plus" onClick={copy} disabled={action.busy || !plan.applicable}>
              {t("project.environment_copy_submit")}
            </Button>
          </>
        }
      >
        <CopyPlanView plan={plan} />
        <Failure error={action.error} />
      </Modal>
    );
  }
  return (
    <ModalForm
      title={t("project.environment_copy_title", source.name)}
      onClose={onClose}
      dirty={trimmed !== "staging"}
      onSubmit={() => void readPlan()}
      submitLabel={t("project.environment_copy_plan")}
      submitIcon="chevron-right"
      busy={planning}
      canSubmit={trimmed !== ""}
      error={planFailure}
    >
      {kindChoice}
      <Field label={t("project.environment_name_label")} htmlFor="copy-environment-name" help={t("project.environment_new_help")}>
        <Input
          id="copy-environment-name"
          mono
          type="text"
          value={name}
          onChange={(event) => setName(event.target.value)}
          maxLength={16}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          autoFocus
          required
        />
      </Field>
      {showsMachine && (
        <Field label={t("project.environment_machine_label")} htmlFor="copy-environment-machine" help={t("project.environment_machine_help")}>
          <MachineSelect
            id="copy-environment-machine"
            machines={machines.data?.machines ?? []}
            value={machineID}
            onChange={setChosenMachine}
            {...(sourceMachines.length > 1 ? { noneLabel: t("project.environment_machine_same") } : {})}
          />
        </Field>
      )}
    </ModalForm>
  );
}
