import { useState } from "react";

import { deployService, useDeployPlan, type ServiceVariable } from "../../api/directory";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, KeyValue, Note } from "../../components/Card";
import { Field, Input } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";

// L'onglet « Variables » d'un service (D3, T06-24, T06-25) : chaque nom et
// son état, tel que le serveur le dit d'après le dernier rapport de l'agent.
// Jamais une valeur : le serveur n'en a pas. « Poser… » ouvre une fenêtre à
// un champ : la valeur part avec un déploiement, et nulle part ailleurs.
export function VariablesTab({ serviceID, variables }: { serviceID: string; variables: readonly ServiceVariable[] }) {
  const t = useT();
  const [putting, setPutting] = useState<string | null>(null);
  return (
    <Card>
      <CardHeader title={t("variables.tab")} />
      <CardBody>
        {variables.map((variable) => (
          <KeyValue
            key={variable.name}
            label={variable.name}
            value={
              <>
                {t(`variables.${variable.state}`)}{" "}
                {variable.birth === "typed" && (
                  <Button small variant="secondary" onClick={() => setPutting(variable.name)}>
                    {t("variables.put")}
                  </Button>
                )}
              </>
            }
          />
        ))}
      </CardBody>
      {putting !== null && <PutDialog serviceID={serviceID} name={putting} onClose={() => setPutting(null)} />}
    </Card>
  );
}

// La fenêtre « Poser… » : un champ, la phrase qui dit où va la valeur, et
// « Poser et déployer ». La valeur vit dans l'état de la fenêtre, démontée à
// sa fermeture : elle n'est jamais écrite dans le navigateur. Le serveur juge
// la valeur et dit son refus ; l'écran ne recopie aucune règle.
function PutDialog({ serviceID, name, onClose }: { serviceID: string; name: string; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const plan = useDeployPlan(serviceID);
  const [value, setValue] = useState("");
  const send = () => {
    const current = plan.data;
    if (current) {
      action.run(() => deployService(serviceID, current.deployed, { [name]: value }, ""), { topic: "actions", onDone: onClose });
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
        <Input id="variable-value" mono type="password" value={value} onChange={(event) => setValue(event.target.value)} autoComplete="off" autoCapitalize="off" spellCheck={false} />
      </Field>
    </ModalForm>
  );
}
