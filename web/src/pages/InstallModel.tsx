import { useState } from "react";
import { useNavigate, useParams } from "react-router";

import { installModel, useAssistant, useCatalogModel, type Assistant, type AssistantMachine } from "../api/catalog";
import { useMachines } from "../api/machines";
import { Note } from "../components/Card";
import { Fold } from "../components/Disclosure";
import { Failure } from "../components/Failure";
import { Checkbox, Field, Input } from "../components/Field";
import { LockedAction } from "../components/LockedAction";
import { MachineSelect } from "../components/MachineSelect";
import { Modal } from "../components/Modal";
import { Wizard, type WizardStep } from "../components/Wizard";
import { useAction } from "../hooks/useAction";
import { useT, type Translate } from "../i18n/context";
import { holdSecrets } from "../lib/heldSecrets";
import { filledSecrets, installRequestOf, machineFit, missingSecrets, queryOf, shown, untouchedInstall, type InstallValues } from "../lib/install";
import { modelPagePath, projectPagePath, servicePath } from "../lib/hierarchy";
import { AddsList } from "../components/AddsList";

// « Installer » un modèle du catalogue (06 §4.7, chemin 4) : la fenêtre de la
// fiche d'un modèle, à l'adresse /catalogue/:name/installer. Un seul écran :
// ce que le modèle ajoute, puis quatre champs que le serveur préremplit
// (projet, environnement, adresse, secrets) et, sous « Plus de réglages », le
// nom du service et la machine. Rien n'est calculé ici : le nom pris en -2,
// l'adresse en -preprod, « Ne pas indexer », les machines grisées viennent de
// l'API, relue quand le projet, l'environnement ou la machine changent. Un
// secret saisi part avec l'installation (le serveur le juge, ne l'écrit pas) ;
// le navigateur le garde en mémoire seule pour le premier « Déployer ».
export function InstallModel() {
  const { name = "" } = useParams();
  const t = useT();
  const navigate = useNavigate();
  const [values, setValues] = useState<InstallValues>(untouchedInstall);
  const assistant = useAssistant(name, queryOf(values));
  const action = useAction();
  const form = assistant.data;
  const machineID = form === null ? "" : values.machine !== "" ? values.machine : form.more.machine;
  const sheet = useCatalogModel(name, machineID);
  const close = () => void navigate(modelPagePath(name), { replace: true });
  const change = (patch: Partial<InstallValues>) => setValues((current) => ({ ...current, ...patch }));
  const install = () => {
    if (form === null) {
      return;
    }
    action.run(() => installModel(installRequestOf(name, form, values)), {
      topic: "all",
      onDone: (installed) => {
        holdSecrets(installed.service.id, filledSecrets(values));
        void navigate(installed.project.created ? servicePath(installed.service.id) : projectPagePath(installed.project.id), { replace: true });
      },
    });
  };
  return (
    <Modal title={t("catalog.install_title", sheet.data?.title ?? name)} onClose={close} dirty={values !== untouchedInstall} wide>
      {assistant.error && <Failure error={assistant.error} />}
      {form !== null && (
        <>
          {sheet.data !== null && (
            <div className="stack gap-8">
              <b>{t("catalog.sheet_title")}</b>
              <AddsList adds={sheet.data.adds} />
            </div>
          )}
          <Wizard
            steps={[installStep(t, form, values, change)]}
            mode="create"
            onSubmit={install}
            submitLabel={t("catalog.install")}
            submitIcon="plus"
            busy={action.busy}
            error={action.error}
          />
          <span className="secondary">{t("catalog.nothing_written_yet")}</span>
        </>
      )}
    </Modal>
  );
}

function installStep(t: Translate, form: Assistant, values: InstallValues, change: (patch: Partial<InstallValues>) => void): WizardStep {
  return {
    id: "install",
    title: t("catalog.install"),
    validate: () => (missingSecrets(form, values).length > 0 ? "catalog.secret_required" : null),
    render: () => <InstallFields t={t} form={form} values={values} change={change} />,
  };
}

export function InstallFields({ t, form, values, change }: { t: Translate; form: Assistant; values: InstallValues; change: (patch: Partial<InstallValues>) => void }) {
  const machines = useMachines();
  const offered = machines.data?.machines.filter((machine) => form.more.machines.some((candidate) => candidate.id === machine.id)) ?? [];
  const verdictOf = (id: string): AssistantMachine | undefined => form.more.machines.find((candidate) => candidate.id === id);
  const chosen = values.machine !== "" ? values.machine : form.more.machine;
  const greyed = verdictOf(chosen);
  const open = form.secrets.typed.filter((secret) => secret.open);
  const folded = form.secrets.typed.filter((secret) => !secret.open);
  return (
    <>
      <div className="grid-2">
        <Field label={t("catalog.field_project")} htmlFor="install-project" help={form.project.fixed ? t("catalog.fixed_in_base") : undefined}>
          <Input
            id="install-project"
            list="install-projects"
            value={shown(values.project, form.project.value)}
            onChange={(event) => change({ project: event.target.value })}
            disabled={form.project.fixed}
            maxLength={24}
            autoComplete="off"
          />
          <datalist id="install-projects">
            {form.project.choices.map((choice) => (
              <option key={choice} value={choice} />
            ))}
          </datalist>
        </Field>
        <Field label={t("catalog.field_environment")} htmlFor="install-environment">
          <Input
            id="install-environment"
            list="install-environments"
            value={shown(values.environment, form.environment.value)}
            onChange={(event) => change({ environment: event.target.value })}
            disabled={form.environment.fixed}
            maxLength={24}
            autoComplete="off"
          />
          <datalist id="install-environments">
            {form.environment.choices.map((choice) => (
              <option key={choice} value={choice} />
            ))}
          </datalist>
        </Field>
      </div>
      <Field label={t("catalog.field_address")} htmlFor="install-address">
        <Input id="install-address" mono value={shown(values.address, form.address.value)} onChange={(event) => change({ address: event.target.value })} autoComplete="off" />
      </Field>
      {form.address.required && shown(values.address, form.address.value).trim() === "" && <Note tone="warn">{t("catalog.address_needed")}</Note>}
      {form.address.value !== "" && <Checkbox label={t("catalog.no_index")} checked={form.address.no_index} disabled onChange={() => undefined} />}
      <Field label={t("catalog.field_secrets")}>
        <span className="stack gap-8">
          {form.secrets.drawn.length > 0 && <span className="secondary">{t("catalog.secrets_drawn", form.secrets.drawn.join(", "))}</span>}
          {open.map((secret) => (
            <SecretInput key={secret.name} name={secret.name} required values={values} change={change} t={t} />
          ))}
          {folded.length > 0 && (
            <Fold label={t("catalog.optional_secrets")} initiallyOpen={false}>
              {folded.map((secret) => (
                <SecretInput key={secret.name} name={secret.name} required={false} values={values} change={change} t={t} />
              ))}
            </Fold>
          )}
        </span>
      </Field>
      <Fold label={t("service.more_settings")} initiallyOpen={false}>
        <Field label={t("catalog.service_name")} htmlFor="install-name" help={t("catalog.service_name_help")}>
          <Input id="install-name" mono value={shown(values.name, form.more.service_name)} onChange={(event) => change({ name: event.target.value })} maxLength={63} autoComplete="off" />
        </Field>
        {form.more.choose_machine && (
          <Field label={t("catalog.machine_choice")} htmlFor="install-machine">
            <MachineSelect id="install-machine" icon="server" machines={offered} fit={(machine) => (verdictOf(machine.id) === undefined ? null : machineFit(t, verdictOf(machine.id) as AssistantMachine))} value={chosen} onChange={(machine) => change({ machine })} />
          </Field>
        )}
        <span className="secondary">{t("catalog.folder_line", form.folder)}</span>
      </Fold>
      {greyed !== undefined && !greyed.usable && (
        <Note tone="warn">
          <p>{t(greyed.reason)}</p>
          {greyed.fix !== null && <LockedAction fix={greyed.fix} />}
        </Note>
      )}
    </>
  );
}

function SecretInput({ name, required, values, change, t }: { name: string; required: boolean; values: InstallValues; change: (patch: Partial<InstallValues>) => void; t: Translate }) {
  return (
    <Field label={name} htmlFor={`install-secret-${name}`} help={required ? t("catalog.secret_typed_required") : undefined}>
      <Input
        id={`install-secret-${name}`}
        mono
        type="password"
        autoComplete="new-password"
        value={values.secrets[name] ?? ""}
        onChange={(event) => change({ secrets: { ...values.secrets, [name]: event.target.value } })}
        required={required}
      />
    </Field>
  );
}
