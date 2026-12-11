import { useState } from "react";

import {
  deployService,
  saveDeclaredService,
  useDeployPlan,
  type DeclaredService,
  type ServiceVariable,
} from "../../api/directory";
import { Card, CardBody, CardHeader, Note } from "../../components/Card";
import { Field, Input } from "../../components/Field";
import { Failure } from "../../components/Failure";
import { ModalForm } from "../../components/ModalForm";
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
// déclaration. « Poser… » (T06-25) ouvre une fenêtre à un champ : la valeur
// d'un secret saisi part avec un déploiement, et nulle part ailleurs.
export function VariablesTab({
  service,
  variables,
}: {
  service: DeclaredService;
  variables: readonly ServiceVariable[];
}) {
  const t = useT();
  const action = useAction();
  const plan = useDeployPlan(service.id).data;
  const [edits, setEdits] = useState<SettingEdits>({});
  const [adding, setAdding] = useState<NewVariableKind | null>(null);
  const [pasting, setPasting] = useState(false);
  const [erasing, setErasing] = useState<string | null>(null);
  const [putting, setPutting] = useState<string | null>(null);
  const saved = settingsOfUnits(service.units);
  const draft = draftOf(saved, edits);

  const declare = (form: ServiceFormValues, onDone?: () => void) =>
    action.run(() => saveDeclaredService(service.id, serviceRequestOf(form)), {
      topic: "directory",
      ...(onDone === undefined ? {} : { onDone }),
    });

  const actions: VariableActions = {
    busy: action.busy,
    edit: (unitName, name, value) => setEdits(withEdit(edits, unitName, name, value)),
    add: setAdding,
    paste: () => setPasting(true),
    declare: (name) => {
      setErasing(null);
      declare(withSecret(serviceFormOf(service), declaredSecret(name, false)));
    },
    undeclare: (name) =>
      declare(withoutSecret(serviceFormOf(service), name), () =>
        setErasing(name),
      ),
    put: (name) => setPutting(name),
    save:
      plan === null
        ? null
        : () =>
            action.run(
              () =>
                saveThenDeploy(
                  plan.deployed,
                  () =>
                    saveDeclaredService(
                      service.id,
                      serviceRequestOf(
                        withDraft(serviceFormOf(service), draft),
                      ),
                    ),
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

  // « Appliquer » : la déclaration seule. Aucune valeur de secret ne passe ici.
  const paste = (changes: PasteChanges, unitName: string) => declare(withPaste(serviceFormOf(service), unitName, changes), () => setPasting(false));

  // « Appliquer et déployer » : la déclaration, puis le déploiement qui porte
  // les valeurs collées dans `variables`. Elles ne vivent que le temps de ce
  // geste : ni état de la page, ni stockage, ni corps de la déclaration.
  const pasteAndDeploy =
    plan === null
      ? undefined
      : (changes: PasteChanges, unitName: string) =>
          action.run(
            () =>
              saveThenDeploy(
                plan.deployed,
                () => saveDeclaredService(service.id, serviceRequestOf(withPaste(serviceFormOf(service), unitName, changes))),
                (id, redeploy) => deployService(id, redeploy, changes.secretValues, ""),
              ),
            { topic: "directory", onDone: () => setPasting(false) },
          );

  return (
    <Card>
      <CardHeader title={t("variables.tab")} />
      <CardBody>
        <Failure error={adding !== null || pasting ? null : action.error} />
        <VariableTable units={draft} variables={variables} changes={changeCount(saved, edits)} erasing={erasing} actions={actions} />
      </CardBody>
      {adding !== null && <AddVariable units={draft} initialKind={adding} busy={action.busy} error={action.error} onAdd={add} onClose={() => setAdding(null)} />}
      {putting !== null && (
        <PutDialog serviceID={service.id} name={putting} onClose={() => setPutting(null)} />
      )}
      {pasting && <PasteEnvModal units={draft} variables={variables} busy={action.busy} failure={<Failure error={action.error} />} onApply={paste} onApplyAndDeploy={pasteAndDeploy} onClose={() => setPasting(false)} />}
    </Card>
  );
}

// La fenêtre « Poser… » : un champ, la phrase qui dit où va la valeur, et
// « Poser et déployer ». La valeur vit dans l'état de la fenêtre, démontée à
// sa fermeture : elle n'est jamais écrite dans le navigateur. Le serveur juge
// la valeur et dit son refus ; l'écran ne recopie aucune règle.
function PutDialog({
  serviceID,
  name,
  onClose,
}: {
  serviceID: string;
  name: string;
  onClose: () => void;
}) {
  const t = useT();
  const action = useAction();
  const plan = useDeployPlan(serviceID);
  const [value, setValue] = useState("");
  const send = () => {
    const current = plan.data;
    if (current) {
      action.run(
        () => deployService(serviceID, current.deployed, { [name]: value }, ""),
        { topic: "actions", onDone: onClose },
      );
    }
  };
  return (
    <ModalForm
      title={t("variables.put_title", name)}
      onClose={onClose}
      dirty={value !== ""}
      onSubmit={send}
      submitLabel={t("variables.put_and_deploy")}
      submitIcon="box"
      busy={action.busy}
      canSubmit={value !== "" && plan.data !== null}
      error={action.error}
    >
      <Note tone="neutral">{t("variables.put_notice")}</Note>
      <Field label={name} htmlFor="variable-value">
        <Input
          id="variable-value"
          mono
          type="password"
          value={value}
          onChange={(event) => setValue(event.target.value)}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
        />
      </Field>
    </ModalForm>
  );
}
