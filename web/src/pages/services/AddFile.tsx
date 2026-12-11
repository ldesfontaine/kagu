import { useState } from "react";

import type { DeclaredService } from "../../api/directory";
import { Button } from "../../components/Button";
import { Field, Input } from "../../components/Field";
import { Failure } from "../../components/Failure";
import { Modal, ModalCancel } from "../../components/Modal";
import { Select } from "../../components/Select";
import { ServiceFileEditor } from "../../components/ServiceFileEditor";
import { useI18n } from "../../i18n/context";
import { fileNameOf, replaceWithReference, variableNameFor } from "../../lib/serviceFiles";
import { useFileSaver } from "./useSaveFiles";

// « Ajouter un fichier de configuration » : le chemin dans le conteneur, le
// contenu, « Enregistrer et déployer » (D4 §3). L'unité n'est demandée que
// s'il y en a plusieurs ; le nom se tire du chemin, le serveur le juge.
export function AddFile({ service, onClose }: { service: DeclaredService; onClose: () => void }) {
  const { t, fileReference: reference } = useI18n();
  const saver = useFileSaver(service);
  const [unitName, setUnitName] = useState(service.units[0]?.name ?? "");
  const [path, setPath] = useState("");
  const [content, setContent] = useState("");
  const [secrets, setSecrets] = useState<string[]>([]);
  const name = fileNameOf(path);
  const ready = saver.files !== null && name !== "" && path.trim().startsWith("/");
  const submit = (deploy: boolean) => {
    const cited = secrets.filter((secret) => content.includes(reference.replace("%s", secret)));
    saver.save(unitName, { kind: "add", name, path: path.trim(), content }, cited, deploy, onClose);
  };
  const replace = (line: number, key: string) => {
    const secret = variableNameFor(key, [...service.variables.map((variable) => variable.name), ...secrets]);
    setContent(replaceWithReference(content, line, reference, secret));
    setSecrets([...secrets, secret]);
  };
  return (
    <Modal
      title={t("files.add_title")}
      onClose={onClose}
      dirty={path !== "" || content !== ""}
      wide
      actions={
        <>
          <ModalCancel />
          <Button icon="check" disabled={saver.busy || !ready} onClick={() => submit(false)}>
            {t("files.save")}
          </Button>
          <Button variant="primary" icon="box" disabled={saver.busy || !ready || !saver.canDeploy} onClick={() => submit(true)}>
            {t("files.save_deploy")}
          </Button>
        </>
      }
    >
      {service.units.length > 1 && (
        <Field label={t("files.unit_label")} htmlFor="file-unit">
          <Select id="file-unit" value={unitName} options={service.units.map((unit) => ({ value: unit.name, label: unit.name }))} onChange={setUnitName} />
        </Field>
      )}
      <Field label={t("files.path_label")} htmlFor="file-path" help={t("files.path_help")}>
        <Input id="file-path" mono type="text" value={path} onChange={(event) => setPath(event.target.value)} placeholder="/etc/nginx/nginx.conf" autoComplete="off" autoCapitalize="off" spellCheck={false} autoFocus />
      </Field>
      <ServiceFileEditor label={t("files.content_label")} value={content} onChange={setContent} onReplace={replace} disabled={saver.busy} />
      <Failure error={saver.error} />
    </Modal>
  );
}
