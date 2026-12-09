import { useState } from "react";

import { deployService, saveDeclaredService, useDeployPlan, type DeclaredService, type ServiceVariable } from "../../api/directory";
import { Card, CardBody, CardHeader } from "../../components/Card";
import { Failure } from "../../components/Failure";
import { PasteEnvModal } from "../../components/PasteEnvModal";
import { VariableTable, type NewVariableKind, type VariableActions } from "../../components/VariableTable";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { serviceFormOf, serviceRequestOf, type ServiceFormValues } from "../../lib/directory";
import type { PasteChanges } from "../../lib/dotenv";
import { changeCount, declaredSecret, draftOf, saveThenDeploy, settingsOfUnits, withDraft, withEdit, withPaste, withSecret, withoutSecret, type SettingEdits } from "../../lib/variables";
import { AddVariable, type NewVariable } from "./AddVariable";

// L'onglet « Variables » d'un service (D3, 06 §4.6) : le .env en deux groupes.
// Les changements de réglages attendent le prochain déploiement (« Enregistrer
// et déployer ») ; déclarer, retirer ou ajouter un secret n'écrit que la
// déclaration : aucune valeur ne passe par ici.
export function VariablesTab({ service, variables }: { service: DeclaredService; variables: readonly ServiceVariable[] }) {
  const t = useT();
  const action = useAction();
  const plan = useDeployPlan(service.id).data;
  const [edits, setEdits] = useState<SettingEdits>({});
  const [adding, setAdding] = useState<NewVariableKind | null>(null);
  const [pasting, setPasting] = useState(false);
  const [erasing, setErasing] = useState<string | null>(null);
  const saved = settingsOfUnits(service.units);
  const draft = draftOf(saved, edits);

  const declare = (form: ServiceFormValues, onDone?: () => void) =>
    action.run(() => saveDeclaredService(service.id, serviceRequestOf(form)), { topic: "directory", ...(onDone === undefined ? {} : { onDone }) });

  const actions: VariableActions = {
    busy: action.busy,
    edit: (unitName, name, value) => setEdits(withEdit(edits, unitName, name, value)),
    add: setAdding,
    paste: () => setPasting(true),
    declare: (name) => {
      setErasing(null);
      declare(withSecret(serviceFormOf(service), declaredSecret(name, false)));
    },
    undeclare: (name) => declare(withoutSecret(serviceFormOf(service), name), () => setErasing(name)),
    save:
      plan === null
        ? null
        : () =>
            action.run(
              () =>
                saveThenDeploy(
                  plan.deployed,
                  () => saveDeclaredService(service.id, serviceRequestOf(withDraft(serviceFormOf(service), draft))),
                  (id, redeploy) => deployService(id, redeploy, null, ""),
                ),
              { topic: "directory", onDone: () => setEdits({}) },
            ),
  };

  const add = (variable: NewVariable) => {
    if (variable.kind === "setting") {
      setEdits(withEdit(edits, variable.unitName, variable.name, variable.value));
      setAdding(null);
      return;
    }
    declare(withSecret(serviceFormOf(service), declaredSecret(variable.name, variable.required)), () => setAdding(null));
  };

  // « Appliquer » : la déclaration seule. Aucune valeur de secret ne passe
  // ici : la fenêtre n'en garde pas, faute d'endroit où les poser.
  const paste = (changes: PasteChanges, unitName: string) => declare(withPaste(serviceFormOf(service), unitName, changes), () => setPasting(false));

  return (
    <Card>
      <CardHeader title={t("variables.tab")} />
      <CardBody>
        <Failure error={adding !== null || pasting ? null : action.error} />
        <VariableTable units={draft} variables={variables} changes={changeCount(saved, edits)} erasing={erasing} actions={actions} />
      </CardBody>
      {adding !== null && <AddVariable units={draft} initialKind={adding} busy={action.busy} error={action.error} onAdd={add} onClose={() => setAdding(null)} />}
      {pasting && <PasteEnvModal units={draft} variables={variables} busy={action.busy} failure={<Failure error={action.error} />} onApply={paste} onClose={() => setPasting(false)} />}
    </Card>
  );
}
