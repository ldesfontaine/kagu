import { useState } from "react";
import { useNavigate } from "react-router";

import { createExternalDestination, useBackupOverview, type BackupMachine, type ExternalKind, type ExternalSourceRequest } from "../../api/backups";
import { Button } from "../../components/Button";
import { Note } from "../../components/Card";
import { TokenBox } from "../../components/Copy";
import { Field, Input } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Modal } from "../../components/Modal";
import { ModalForm } from "../../components/ModalForm";
import { Select } from "../../components/Select";
import { useAction } from "../../hooks/useAction";
import { useForm } from "../../hooks/useForm";
import { useT } from "../../i18n/context";
import { backupsPath } from "../../lib/backups";
import { downloadText } from "../../lib/download";
import { showsMachine } from "../../lib/hierarchy";
import { isFormModified } from "../../lib/modal";

// « Ajouter une destination » externe : la fenêtre de la page Sauvegardes, à
// /sauvegardes/externes/nouvelle. Le stockage (S3 : adresse, seau, région,
// préfixe ; SFTP : adresse du serveur et préfixe), puis, par machine source,
// ses propres identifiants : des champs masqués, vides à l'ouverture, que rien
// ne remplit ni ne relit ; chez SFTP, le seul compte de la machine, qui tire
// elle-même sa clé SSH. Une fois créée, la fenêtre montre la clé de secours,
// une seule fois.
export function ExternalDestinationModal() {
  const overview = useBackupOverview();
  if (overview.data === null) {
    return null;
  }
  return <ExternalDestinationDialog machines={overview.data.machines} />;
}

export interface Credentials {
  access: string;
  secret: string;
}

const emptyForm = { name: "", endpoint: "", bucket: "", region: "", prefix: "" };

const kinds: readonly ExternalKind[] = ["s3", "sftp"];

function ExternalDestinationDialog({ machines }: { machines: readonly BackupMachine[] }) {
  const t = useT();
  const navigate = useNavigate();
  const form = useForm(emptyForm);
  const { values, change } = form;
  const [kind, setKind] = useState<ExternalKind>("s3");
  const isSFTP = kind === "sftp";
  const [credentials, setCredentials] = useState<Record<string, Credentials>>({});
  const action = useAction();
  // La clé de secours : dans l'état de la fenêtre seulement, jamais dans
  // l'adresse, le cache des requêtes ni le stockage du navigateur. La
  // fenêtre démontée, elle est perdue pour l'écran.
  const [recoveryKey, setRecoveryKey] = useState<string | null>(null);

  const close = () => void navigate(backupsPath, { replace: true });
  if (recoveryKey !== null) {
    return <RecoveryKeyDialog destinationName={values.name.trim()} recoveryKey={recoveryKey} onKept={close} />;
  }

  const sources = chosenSources(machines, credentials, kind);
  const credentialOf = (machineID: string): Credentials => credentials[machineID] ?? { access: "", secret: "" };
  const changeCredential = (machineID: string, field: keyof Credentials, value: string) => {
    setCredentials({ ...credentials, [machineID]: { ...credentialOf(machineID), [field]: value } });
  };
  const create = () => {
    const request = {
      kind,
      name: values.name.trim(),
      endpoint: values.endpoint.trim(),
      bucket: isSFTP ? "" : values.bucket.trim(),
      region: isSFTP ? "" : values.region.trim(),
      prefix: values.prefix.trim(),
      sources,
    };
    action.run(() => createExternalDestination(request), { topic: "backups", onDone: (created) => setRecoveryKey(created.recovery_key) });
  };
  const namesMachine = showsMachine(machines.length);

  return (
    <ModalForm
      title={t("backup.external_add")}
      onClose={close}
      dirty={isFormModified(values, emptyForm) || Object.keys(credentials).length > 0}
      onSubmit={create}
      submitLabel={t("backup.external_create")}
      submitIcon="plus"
      busy={action.busy}
      canSubmit={values.name.trim() !== "" && values.endpoint.trim() !== "" && (isSFTP || values.bucket.trim() !== "") && sources.length > 0}
      error={action.error}
    >
      <Note tone="neutral">
        <span className="backup-note-line">
          <Icon name="lock" />
          {t(isSFTP ? "backup.external_sftp_provider_setup" : "backup.external_provider_setup")}
        </span>
      </Note>
      <Field label={t("backup.external_kind")} htmlFor="external-kind">
        <Select
          id="external-kind"
          value={kind}
          options={kinds.map((option) => ({ value: option, label: t(`backup.external_kind_${option}`) }))}
          onChange={(value) => setKind(value === "sftp" ? "sftp" : "s3")}
        />
      </Field>
      <Field label={t("backup.external_name")} htmlFor="external-name">
        <Input id="external-name" type="text" autoComplete="off" maxLength={80} value={values.name} onChange={(event) => change("name", event.target.value)} autoFocus required />
      </Field>
      <Field
        label={t(isSFTP ? "backup.external_sftp_address" : "backup.external_endpoint")}
        htmlFor="external-endpoint"
        help={t(isSFTP ? "backup.external_sftp_address_help" : "backup.external_endpoint_help")}
      >
        <Input id="external-endpoint" mono type={isSFTP ? "text" : "url"} autoComplete="off" value={values.endpoint} onChange={(event) => change("endpoint", event.target.value)} required />
      </Field>
      {!isSFTP && (
        <div className="backup-row2">
          <Field label={t("backup.external_bucket")} htmlFor="external-bucket">
            <Input id="external-bucket" mono type="text" autoComplete="off" value={values.bucket} onChange={(event) => change("bucket", event.target.value)} required />
          </Field>
          <Field label={t("backup.external_region")} htmlFor="external-region">
            <Input id="external-region" mono type="text" autoComplete="off" value={values.region} onChange={(event) => change("region", event.target.value)} />
          </Field>
        </div>
      )}
      <Field label={t("backup.external_prefix")} htmlFor="external-prefix" help={t("backup.external_prefix_help")}>
        <Input id="external-prefix" mono type="text" autoComplete="off" value={values.prefix} onChange={(event) => change("prefix", event.target.value)} />
      </Field>
      <p className="secondary">{t(isSFTP ? "backup.external_sftp_credentials_help" : "backup.external_credentials_help")}</p>
      {machines.map((machine) => (
        <SourceCredentials
          key={machine.machine_id}
          kind={kind}
          idSuffix={machine.machine_id}
          machineName={namesMachine ? machine.machine_name : null}
          value={credentialOf(machine.machine_id)}
          onChange={(field, value) => changeCredential(machine.machine_id, field, value)}
        />
      ))}
    </ModalForm>
  );
}

// Ce que le fournisseur demande d'une machine : chez S3 sa paire de clés, chez
// SFTP son seul compte (la clé SSH, la machine la tire elle-même).
export function SourceCredentials({
  kind,
  idSuffix,
  machineName,
  value,
  onChange,
}: {
  kind: ExternalKind;
  idSuffix: string;
  machineName: string | null;
  value: Credentials;
  onChange: (field: keyof Credentials, value: string) => void;
}) {
  const t = useT();
  if (kind === "s3") {
    return <CredentialPair idSuffix={idSuffix} machineName={machineName} value={value} onChange={onChange} />;
  }
  return (
    <Field label={machineName === null ? t("backup.external_sftp_account") : t("backup.external_sftp_account_of", machineName)} htmlFor={`external-account-${idSuffix}`}>
      <Input id={`external-account-${idSuffix}`} mono type="text" autoComplete="off" value={value.access} onChange={(event) => onChange("access", event.target.value)} />
    </Field>
  );
}

// La clé d'accès et la clé secrète d'une machine : des champs masqués,
// vides à l'ouverture, que rien ne remplit ni ne relit. machineName : le nom
// à dire dans le libellé, null quand une seule machine (R-OBJ-10).
function CredentialPair({
  idSuffix,
  machineName,
  value,
  onChange,
}: {
  idSuffix: string;
  machineName: string | null;
  value: Credentials;
  onChange: (field: keyof Credentials, value: string) => void;
}) {
  const t = useT();
  return (
    <div className="backup-row2">
      <Field label={machineName === null ? t("backup.external_access_key") : t("backup.external_access_key_of", machineName)} htmlFor={`external-access-${idSuffix}`}>
        <Input id={`external-access-${idSuffix}`} mono type="password" autoComplete="new-password" value={value.access} onChange={(event) => onChange("access", event.target.value)} />
      </Field>
      <Field label={machineName === null ? t("backup.external_secret_key") : t("backup.external_secret_key_of", machineName)} htmlFor={`external-secret-${idSuffix}`}>
        <Input id={`external-secret-${idSuffix}`} mono type="password" autoComplete="new-password" value={value.secret} onChange={(event) => onChange("secret", event.target.value)} />
      </Field>
    </div>
  );
}

// Les machines dont les deux clés (SFTP : le compte) sont saisies : les
// sources de la destination. Une machine laissée vide n'y sauvegarde pas.
function chosenSources(machines: readonly BackupMachine[], credentials: Record<string, Credentials>, kind: ExternalKind): ExternalSourceRequest[] {
  return machines.flatMap((machine) => {
    const typed = credentials[machine.machine_id];
    const access = kind === "sftp" ? typed?.access.trim() : typed?.access;
    if (typed === undefined || access === undefined || access === "" || (kind === "s3" && typed.secret === "")) {
      return [];
    }
    return [{ machine_id: machine.machine_id, access_key: access, secret_key: kind === "sftp" ? "" : typed.secret }];
  });
}

// La clé de secours, montrée une fois, à copier ou à enregistrer. Ni Échap,
// ni croix, ni clic à côté : seule « Je l'ai gardée » ferme la fenêtre, et
// elle ne se rouvre jamais.
export function RecoveryKeyDialog({ destinationName, recoveryKey, onKept }: { destinationName: string; recoveryKey: string; onKept: () => void }) {
  const t = useT();
  return (
    <Modal
      title={t("backup.external_recovery_title")}
      onClose={onKept}
      closable={false}
      actions={
        <Button variant="primary" icon="check" onClick={onKept}>
          {t("backup.external_recovery_kept")}
        </Button>
      }
    >
      <Note tone="warn">
        <p>
          <b>{t("backup.external_recovery_now")}</b>
        </p>
        <p>{t("backup.external_recovery_text")}</p>
      </Note>
      <TokenBox value={recoveryKey} />
      <div>
        <Button small icon="file" onClick={() => downloadText(t("backup.external_recovery_file", destinationName), `${recoveryKey}\n`)}>
          {t("backup.external_recovery_download")}
        </Button>
      </div>
    </Modal>
  );
}
