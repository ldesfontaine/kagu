import { useState } from "react";

import { addExternalSource, type BackupMachine, type ExternalDestination, type ExternalKind } from "../../api/backups";
import { Field } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { Select } from "../../components/Select";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { externalSourceChoices } from "../../lib/backupOverview";
import { SourceCredentials, type Credentials } from "./ExternalDestinationModal";

const emptyCredentials: Credentials = { access: "", secret: "" };

// « Ajouter une machine » à une destination externe : un geste de niveau 3,
// confirmé par l'envoi de la fenêtre. La machine choisie et ses propres clés,
// masquées et vides à l'ouverture comme à la création. Un refus se lit par sa
// clé dans la fenêtre, qui reste ouverte.
export function ExternalSourceDialog({ destination, machines, onClose }: { destination: Pick<ExternalDestination, "id" | "kind" | "sources">; machines: readonly BackupMachine[]; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const [machineID, setMachineID] = useState("");
  const [credentials, setCredentials] = useState<Credentials>(emptyCredentials);
  const submit = () => action.run(() => addSource(destination.id, machineID, credentials, destination.kind), { topic: "backups", onDone: onClose });
  return (
    <ModalForm
      title={t("backup.external_source_add")}
      onClose={onClose}
      dirty={machineID !== "" || credentials.access !== "" || credentials.secret !== ""}
      onSubmit={submit}
      submitLabel={t("backup.external_source_add")}
      submitIcon="plus"
      busy={action.busy}
      canSubmit={machineID !== "" && credentials.access !== "" && (destination.kind === "sftp" || credentials.secret !== "")}
      error={action.error}
    >
      <p className="secondary">{t("backup.external_source_add_text")}</p>
      <Field label={t("backup.external_source_machine")} htmlFor="external-source-machine">
        <Select id="external-source-machine" value={machineID} options={externalSourceChoices(t, machines, destination)} placeholder={t("backup.destination_machine_choose")} onChange={setMachineID} />
      </Field>
      <SourceCredentials kind={destination.kind} idSuffix="new-source" machineName={null} value={credentials} onChange={(field, value) => setCredentials({ ...credentials, [field]: value })} />
    </ModalForm>
  );
}

// La demande telle que saisie : les clés ne se retouchent pas.
export function addSource(destinationID: string, machineID: string, credentials: Credentials, kind: ExternalKind = "s3"): Promise<void> {
  const request = kind === "sftp" ? { access_key: credentials.access.trim(), secret_key: "" } : { access_key: credentials.access, secret_key: credentials.secret };
  return addExternalSource(destinationID, { machine_id: machineID, ...request });
}
