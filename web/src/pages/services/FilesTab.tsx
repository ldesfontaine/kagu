import { useState } from "react";

import type { DeclaredService, ServiceFile } from "../../api/directory";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, Note } from "../../components/Card";
import { Failure } from "../../components/Failure";
import { ModalForm } from "../../components/ModalForm";
import { Pill } from "../../components/Pill";
import { ServiceFileEditor } from "../../components/ServiceFileEditor";
import { Table } from "../../components/Table";
import { useI18n } from "../../i18n/context";
import { fileKeyOf, rememberRead, replaceWithReference, variableNameFor } from "../../lib/serviceFiles";
import { formatBytes } from "../../lib/units";
import { AddFile } from "./AddFile";
import { useFileSaver } from "./useSaveFiles";

// L'onglet « Fichiers » (D4, 06 §4.6) : les fichiers de configuration que le
// service déclare, jamais le disque de la machine. On ouvre un fichier, on le
// change, « Enregistrer » (il attend le prochain déploiement) ou
// « Enregistrer et déployer » (chaque déploiement fait une version).
export function FilesTab({ service, files }: { service: DeclaredService; files: readonly ServiceFile[] }) {
  const { t, language } = useI18n();
  const saver = useFileSaver(service);
  const [openKey, setOpenKey] = useState<string | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  // L'empreinte du fichier au premier caractère tapé : la liste se relit au
  // direct, le brouillon, lui, reste celui de ce texte-là (R-D4-7).
  const [reads, setReads] = useState<Record<string, string>>({});
  const [secrets, setSecrets] = useState<Record<string, string[]>>({});
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState(false);
  const open = files.find((file) => fileKeyOf(file) === openKey);
  const forget = (key: string) => {
    setDrafts(({ [key]: _gone, ...kept }) => kept);
    setReads(({ [key]: _gone, ...kept }) => kept);
    setSecrets(({ [key]: _gone, ...kept }) => kept);
  };

  return (
    <>
      <Card>
        <CardHeader title={t("files.tab")} aside={<Button small icon="plus" onClick={() => setAdding(true)}>{t("service.add_file")}</Button>} />
        <Table>
          <thead>
            <tr>
              <th>{t("files.col_name")}</th>
              <th className="wide-only">{t("files.col_path")}</th>
              <th className="wide-only">{t("files.col_unit")}</th>
              <th className="th-end">{t("files.col_size")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {files.map((file) => (
              <tr key={fileKeyOf(file)}>
                <td>
                  <Button variant="link" onClick={() => setOpenKey(fileKeyOf(file))}>
                    {file.name}
                  </Button>
                  {file.pending && (
                    <>
                      {" "}
                      <Pill tone="warn" dot={false} small>
                        {t("files.pending")}
                      </Pill>
                    </>
                  )}
                  {file.refs.length > 0 && <span className="secondary"> · {t("files.cites", file.refs.join(", "))}</span>}
                </td>
                <td className="mono wide-only">{file.mount}</td>
                <td className="mono wide-only">{file.unit}</td>
                <td className="mono td-end">{formatBytes(t, language, file.size)}</td>
                <td>
                  <Button small onClick={() => setOpenKey(fileKeyOf(file))}>
                    {t("files.open")}
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
      {open !== undefined && (
        <OpenFile
          key={fileKeyOf(open)}
          file={open}
          service={service}
          draft={drafts[fileKeyOf(open)] ?? open.content}
          pendingSecrets={secrets[fileKeyOf(open)] ?? []}
          saver={saver}
          readSha256={reads[fileKeyOf(open)] ?? open.sha256}
          onDraft={(text) => {
            setDrafts({ ...drafts, [fileKeyOf(open)]: text });
            setReads(rememberRead(reads, fileKeyOf(open), open.sha256));
          }}
          onSecret={(name) => setSecrets({ ...secrets, [fileKeyOf(open)]: [...(secrets[fileKeyOf(open)] ?? []), name] })}
          onReopen={() => forget(fileKeyOf(open))}
          onSaved={() => forget(fileKeyOf(open))}
          onRemove={() => setRemoving(true)}
          onClose={() => setOpenKey(null)}
        />
      )}
      {adding && <AddFile service={service} onClose={() => setAdding(false)} />}
      {removing && open !== undefined && (
        <ModalForm
          title={t("files.remove")}
          onClose={() => setRemoving(false)}
          dirty={false}
          onSubmit={() =>
            saver.save(open.unit, { kind: "remove", name: open.name }, [], false, () => {
              setRemoving(false);
              setOpenKey(null);
            })
          }
          submitLabel={t("files.remove")}
          submitIcon="x"
          busy={saver.busy}
          error={saver.error}
        >
          <p>{t("files.remove_confirm", open.name)}</p>
        </ModalForm>
      )}
    </>
  );
}

// Le fichier ouvert : son éditeur et ses gestes. Un refus d'empreinte
// (directory.file_changed) dit que le fichier a changé depuis son ouverture :
// « Rouvrir » reprend le texte enregistré, ce qui a été tapé s'en va.
function OpenFile({
  file,
  service,
  draft,
  pendingSecrets,
  readSha256,
  saver,
  onDraft,
  onSecret,
  onReopen,
  onSaved,
  onRemove,
  onClose,
}: {
  file: ServiceFile;
  service: DeclaredService;
  draft: string;
  pendingSecrets: readonly string[];
  readSha256: string;
  saver: ReturnType<typeof useFileSaver>;
  onDraft: (text: string) => void;
  onSecret: (name: string) => void;
  onReopen: () => void;
  onSaved: () => void;
  onRemove: () => void;
  onClose: () => void;
}) {
  const { t, fileReference: reference } = useI18n();
  const changed = saver.error?.code === "directory.file_changed";
  const dirty = draft !== file.content;
  // Seules les variables que le texte cite encore se déclarent.
  const cited = pendingSecrets.filter((secret) => draft.includes(reference.replace("%s", secret)));
  const save = (deploy: boolean) => saver.save(file.unit, { kind: "change", name: file.name, content: draft, readSha256 }, cited, deploy, onSaved);
  const replace = (line: number, key: string) => {
    const secret = variableNameFor(key, [...service.variables.map((variable) => variable.name), ...pendingSecrets]);
    onDraft(replaceWithReference(draft, line, reference, secret));
    onSecret(secret);
  };
  return (
    <Card>
      <CardHeader title={file.name} aside={<Button small variant="ghost" icon="x" aria-label={t("modal.close")} onClick={onClose} />} />
      <CardBody gap={12}>
        {changed && (
          <Note tone="warn">
            <p>{t("files.changed")}</p>
            <Button small onClick={onReopen}>
              {t("files.reload")}
            </Button>
          </Note>
        )}
        <ServiceFileEditor label={t("files.editor_label", file.name)} value={draft} onChange={onDraft} onReplace={replace} disabled={saver.busy} />
        {!changed && <Failure error={saver.error} />}
        {cited.length > 0 && <p className="secondary">{t("files.replaced", cited.join(", "))}</p>}
        <div className="cluster">
          <Button icon="check" disabled={saver.busy || !dirty} onClick={() => save(false)}>
            {t("files.save")}
          </Button>
          <Button variant="primary" icon="box" disabled={saver.busy || !saver.canDeploy || !(dirty || file.pending)} onClick={() => save(true)}>
            {t("files.save_deploy")}
          </Button>
          <Button variant="danger" icon="x" disabled={saver.busy} onClick={onRemove}>
            {t("files.remove")}
          </Button>
        </div>
      </CardBody>
    </Card>
  );
}
