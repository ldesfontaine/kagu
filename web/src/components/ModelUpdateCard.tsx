import { useState } from "react";

import { updateModel, useModelUpdate, type ModelUpdateApplied } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import { counted } from "../lib/counted";
import { AgentGate } from "./AgentGate";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, Note } from "./Card";
import { Failure } from "./Failure";
import { LineDiff } from "./LineDiff";
import "./ModelUpdateCard.scss";

// La mise à jour du modèle d'un service installé du catalogue (R-D6-8) : la
// tuile dit combien d'images changent ; « Appliquer » les déploie par le
// chemin de toute montée d'image, avec son filet de retour. Une unité qui ne
// suit pas les mises à jour est sautée, et la tuile la nomme. Le reste (une
// variable, une unité de plus, un réglage) se lit en différence et se reporte
// à la main : rien de cela n'est appliqué. Rien à montrer, pas de tuile.
export function ModelUpdateCard({ serviceID, machineID }: { serviceID: string; machineID: string }) {
  const t = useT();
  const update = useModelUpdate(serviceID);
  const apply = useAction();
  const [applied, setApplied] = useState<ModelUpdateApplied | null>(null);
  const data = update.data;
  if (data === null || !data.available) {
    return update.error ? <Failure error={update.error} /> : null;
  }
  const send = () => {
    apply.run(() => updateModel(serviceID, data.to ?? 0), { topic: "all", onDone: (result) => setApplied(result) });
  };
  const rest = data.before !== data.after;
  const skipped = applied?.skipped ?? data.skipped;
  return (
    <Card>
      <CardHeader
        title={t("catalog.model_update_title")}
        aside={
          data.images.length > 0 && (
            <AgentGate machineIDs={[machineID]}>
              {(offline) => (
                <Button small variant="primary" icon="box" onClick={send} disabled={offline || apply.busy || applied !== null}>
                  {t("catalog.model_update_apply")}
                </Button>
              )}
            </AgentGate>
          )
        }
      />
      <CardBody gap={10}>
        <Failure error={apply.error} gesture={{ machineID }} />
        <p>{counted(t, "catalog.model_update_images", data.images.length)}</p>
        <p className="secondary">{t("catalog.model_update_versions", data.model ?? "", data.from ?? 0, data.to ?? 0)}</p>
        <ul className="model-update-images">
          {data.images.map((image) => (
            <li key={image.unit} className="mono">
              {t("catalog.model_update_image", image.unit, image.from_version, image.to_version)}
            </li>
          ))}
        </ul>
        {skipped.length > 0 && <Note tone="warn">{t("catalog.model_update_skipped", skipped.join(", "))}</Note>}
        {applied !== null && <Note tone="ok">{t("catalog.model_update_sent")}</Note>}
        {rest && (
          <>
            <p className="secondary">{t("catalog.model_update_rest")}</p>
            <LineDiff before={data.before} after={data.after} />
          </>
        )}
      </CardBody>
    </Card>
  );
}
