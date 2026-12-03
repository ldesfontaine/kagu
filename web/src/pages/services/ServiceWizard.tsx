import { useEffect, useMemo, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";

import {
  saveDeclaredService,
  useAddressProposal,
  useDeclaredService,
  useGaps,
  useProjects,
  useProposal,
  type DeclaredService,
  type Origin,
  type Project,
  type ProposalSource,
} from "../../api/directory";
import { useMachines, type Machine } from "../../api/machines";
import { Button } from "../../components/Button";
import { Fold } from "../../components/Disclosure";
import { Failure } from "../../components/Failure";
import { ConfirmInline } from "../../components/ConfirmInline";
import { Checkbox, Checks, Field, Input } from "../../components/Field";
import { MachineSelect } from "../../components/MachineSelect";
import { Modal } from "../../components/Modal";
import { ProposedAddress } from "../../components/ProposedAddress";
import { EnumSelect, Select } from "../../components/Select";
import { Wizard, type WizardStep } from "../../components/Wizard";
import { useAction } from "../../hooks/useAction";
import { useForm } from "../../hooks/useForm";
import { useLocalRegistryQuestions } from "../../hooks/useLocalRegistryQuestions";
import { useT, type Translate } from "../../i18n/context";
import {
  capabilities,
  categories,
  emptyServiceForm,
  emptyUnitForm,
  firstDataPath,
  hasAdvancedUnitValues,
  hasBlankFirstFolder,
  natures,
  origins,
  serviceFormStart,
  serviceRequestOf,
  toggled,
  unitSummary,
  updatePolicies,
  withFirstDataPath,
  type ServiceFormValues,
  type UnitFormValues,
} from "../../lib/directory";
import { isFormModified } from "../../lib/modal";
import { showsMachine } from "../../lib/hierarchy";
import { mainEnvironmentOf } from "../../lib/projects";
import { editBeforeAcceptPath, proposalsOf } from "../../lib/gaps";
import { ContainerChoice } from "./ContainerChoice";
import { NewProject } from "./NewProject";
import "./ServiceWizard.scss";

// « Déclarer un service » : la fenêtre de la liste des services, à l'adresse
// /services/annuaire/nouveau, ou de la fiche du service, à
// /services/annuaire/:id/modifier. Elle commence par le choix d'un conteneur
// que la machine montre (ContainerChoice) ; « saisir à la main » ouvre
// l'assistant vide. Trois étapes : l'identité (sur quelle machine il tourne,
// ce qu'il est, d'où, ce qu'il fournit s'il sert les autres), ses unités (les
// réglages techniques sous « Avancé »), ses projets, facultatifs. En
// édition, l'assistant s'ouvre sur le récapitulatif et remplace le service
// entier ; une unité gardée garde son identifiant, une unité retirée est
// supprimée. Le serveur valide et répond par la clé du refus.
//
// Avec ?machine=&unit=, il part de l'unité systemd que la machine a relevée
// (un binaire) : le nom et l'unité sont remplis, le port reste à dire.
//
// Avec ?container=, l'assistant part de ce que le serveur propose pour ce
// conteneur : une déclaration nouvelle d'un service Compose (ou d'un conteneur
// seul). C'est le choix du conteneur, ou « Modifier avant d'accepter » ;
// « Accepter » écrit la même proposition sans passer par ici. Rien n'est
// écrit tant que l'opérateur n'a pas validé.
export function ServiceWizard() {
  const { id } = useParams();
  const isEditing = id !== undefined;
  const params = useSearchParams()[0];
  const container = params.get("container") ?? "";
  const unit = params.get("unit") ?? "";
  const machineParam = params.get("machine") ?? "";
  // Un lien direct vers une étape de la modification : « Déclarer le port ».
  const startAt = params.get("etape") ?? undefined;
  const source: ProposalSource | null = container !== "" ? { container } : unit !== "" && machineParam !== "" ? { machine: machineParam, unit } : null;
  const t = useT();
  const navigate = useNavigate();
  const machines = useMachines();
  const projects = useProjects();
  const existing = useDeclaredService(id ?? null);
  const proposal = useProposal(source);
  const detected = useGaps(isEditing ? null : { machineID: "", projectID: "" });
  const [typedByHand, setTypedByHand] = useState(false);

  // Tant que la proposition n'est ni arrivée ni refusée, on ne remplit pas :
  // l'assistant ne partirait pas du bon côté. start ne change qu'avec ce
  // qu'il lit : l'effet de remplissage ne se relance pas à chaque rendu.
  const awaitingProposal = source !== null && proposal.data === null && proposal.error === null;
  const empty = useMemo(emptyServiceForm, []);
  const start = useMemo(() => serviceFormStart(existing.data, proposal.data), [existing.data, proposal.data]);
  // start est déjà une valeur de formulaire (serviceFormStart), ou null pour attendre.
  const form = useForm(empty, isEditing || source !== null ? { source: start, fill: (values: ServiceFormValues) => values } : null);
  const { values, change } = form;
  const action = useAction();

  // À défaut de choix, la première machine de la liste : le sélecteur n'a
  // pas d'option vide, il montrerait une machine sans l'avoir choisie.
  // Un lien « Déclarer » qui nomme la machine (?machine=) la garde, et la
  // proposition en attente n'est pas écrasée par ce repli.
  const named = machines.data?.machines.find((machine) => machine.id === machineParam);
  const first = named ?? machines.data?.machines[0];
  useEffect(() => {
    if (!isEditing && !awaitingProposal && values.machineID === "" && first !== undefined) {
      change("machineID", first.id);
    }
  }, [isEditing, awaitingProposal, first, values.machineID]);

  const listPath = isEditing ? `/services/annuaire/${id}` : "/services";
  const close = () => void navigate(listPath, { replace: true });

  // Sans conteneur choisi ni saisie à la main, la première chose est de
  // choisir parmi ce que les machines montrent ; rien à choisir, l'assistant
  // s'ouvre vide.
  const candidates = proposalsOf(detected.data?.undeclared ?? []);
  const isChoosing = !isEditing && source === null && !typedByHand && (detected.data === null ? detected.error === null : candidates.some((group) => group.adoptable));
  const accepting = source !== null && proposal.error === null;
  // Une proposition refusée laisse un assistant vide, comme sans conteneur.
  const ready = !isChoosing && (form.isFilled || (!isEditing && !awaitingProposal));
  const base = start ?? { ...empty, machineID: first?.id ?? "" };

  const write = (perform: () => Promise<DeclaredService>, settled?: () => void) => {
    action.run(perform, {
      topic: "directory",
      onDone: (saved) => void navigate(`/services/annuaire/${saved.id}`, { replace: true }),
      ...(settled !== undefined && { onSettled: settled }),
    });
  };
  // Un refus faute d'accord sur le registre local ouvre la question ;
  // « Confirmer » renvoie le corps déjà envoyé, avec l'accord.
  const question = useLocalRegistryQuestions((body, settled) => write(() => saveDeclaredService(id, body), settled));
  const save = () => {
    question.clear();
    const body = serviceRequestOf(values);
    write(() => question.send("", body, (sent) => saveDeclaredService(id, sent)));
  };
  const submitLabel = isEditing ? t("directory.save") : t("directory.create");

  // L'adresse que le serveur propose sous le domaine de base de la machine
  // (R-D5-6) ; l'écran ne la compose pas. Un projet tout juste créé se lit
  // d'abord : rien ne part tant que la liste ne le connaît pas.
  const placedIn = projects.data?.projects.find((project) => project.environments.some((environment) => environment.id === values.environmentID));
  const placementKnown = values.environmentID === "" || placedIn !== undefined;
  const addressProposal = useAddressProposal(
    ready && placementKnown && values.machineID !== "" && values.name !== ""
      ? { machineID: values.machineID, projectID: placedIn?.id ?? "", environmentID: values.environmentID, name: values.name }
      : null,
  );
  const proposedHost = addressProposal.data?.host ?? null;

  const header = heading(t, isEditing, accepting, unit !== "");
  return (
    <Modal title={header.title} onClose={close} dirty={ready && isFormModified(values, base)} wide>
      <p className="secondary">{header.subtitle}</p>
      {existing.error && <Failure error={existing.error} />}
      {proposal.error && <Failure error={proposal.error} />}
      {isChoosing && detected.data !== null && (
        <ContainerChoice
          groups={detected.data.undeclared}
          machines={machines.data?.machines ?? []}
          onPick={(containerID) => void navigate(editBeforeAcceptPath(containerID), { replace: true })}
          onManual={() => setTypedByHand(true)}
        />
      )}
      {ready && (
        <Wizard
          steps={stepsOf(t, form, machines.data?.machines ?? [], projects.data?.projects ?? [], projects.data?.main_environment_name ?? "", proposedHost)}
          mode={isEditing ? "edit" : "create"}
          startAt={startAt}
          onSubmit={save}
          submitLabel={submitLabel}
          submitIcon={isEditing ? "check" : "plus"}
          busy={action.busy}
          error={action.error}
          errorAside={
            question.current !== null && (
              <ConfirmInline key={question.current.key} asking question={t("directory.registry_local_question")} onConfirm={question.confirm} onCancel={question.cancel} disabled={action.busy}>
                {submitLabel}
              </ConfirmInline>
            )
          }
        />
      )}
    </Modal>
  );
}

// Le titre dit si l'on déclare, modifie, ou accepte (en le relisant) un conteneur que la
// machine montre.
function heading(t: Translate, isEditing: boolean, accepting: boolean, fromUnit: boolean) {
  if (accepting && fromUnit) {
    return { title: t("directory.accept_unit_title"), subtitle: t("directory.accept_unit_subtitle") };
  }
  if (accepting) {
    return { title: t("gap.accept_title"), subtitle: t("gap.accept_subtitle") };
  }
  return isEditing
    ? { title: t("directory.edit_title"), subtitle: t("directory.edit_subtitle") }
    : { title: t("directory.new_title"), subtitle: t("directory.new_subtitle") };
}

type ServiceForm = ReturnType<typeof useForm<ServiceFormValues, ServiceFormValues>>;

function stepsOf(
  t: Translate,
  form: ServiceForm,
  machines: Pick<Machine, "id" | "name" | "kind">[],
  projects: Pick<Project, "id" | "name" | "environments">[],
  mainEnvironmentName: string,
  proposedHost: string | null,
): WizardStep[] {
  const { values, change } = form;

  const changeUnit = <Key extends keyof UnitFormValues>(index: number, key: Key, value: UnitFormValues[Key]) => {
    change("units", values.units.map((unit, position) => (position === index ? { ...unit, [key]: value } : unit)));
  };
  const addUnit = () => change("units", [...values.units, emptyUnitForm()]);
  const removeUnit = (index: number) => {
    change("units", values.units.filter((_, position) => position !== index));
  };

  return [
    {
      id: "identity",
      title: t("directory.step_identity"),
      render: () => (
        <>
          <div className="grid-2">
            <Field label={t("directory.name_label")} htmlFor="service-name" help={t("directory.name_help")} tip={t("directory.name_tip")}>
              <Input
                id="service-name"
                mono
                type="text"
                value={values.name}
                onChange={(event) => change("name", event.target.value)}
                placeholder={t("directory.name_placeholder")}
                maxLength={21}
                autoComplete="off"
                autoFocus
                required
              />
            </Field>
            <Field label={t("directory.title_label")} htmlFor="service-title" tip={t("directory.title_tip")}>
              <Input id="service-title" type="text" value={values.title} onChange={(event) => change("title", event.target.value)} maxLength={80} autoComplete="off" />
            </Field>
          </div>
          {/* Une seule machine : elle est prise d'office, la question ne se pose pas (R-OBJ-10). */}
          {showsMachine(machines.length) && (
            <Field label={t("directory.machine_label")} htmlFor="service-machine" tip={t("directory.machine_tip")}>
              <MachineSelect id="service-machine" icon="server" machines={machines} value={values.machineID} onChange={(machineID) => change("machineID", machineID)} />
            </Field>
          )}
          <Field label={t("directory.category_label")} htmlFor="service-category" tip={t("directory.category_tip")}>
            <Select
              id="service-category"
              value={values.category}
              options={[{ value: "", label: t("directory.category_auto") }, ...categories.map((category) => ({ value: category, label: t(`directory.category_${category}`) }))]}
              onChange={(category) => change("category", categories.find((known) => known === category) ?? "")}
            />
          </Field>
          <div className="grid-2">
            <Field label={t("directory.nature_label")} htmlFor="service-nature" tip={t("directory.nature_tip")}>
              <EnumSelect id="service-nature" value={values.nature} values={natures} labelKey="directory.nature_" onChange={(nature) => change("nature", nature)} />
            </Field>
            <Field label={t("directory.origin_label")} htmlFor="service-origin" tip={t("directory.origin_tip")}>
              <EnumSelect id="service-origin" value={values.origin} values={origins} labelKey="directory.origin_" onChange={(origin) => change("origin", origin)} />
            </Field>
          </div>
          {values.origin === "compose" && (
            <Field label={t("directory.compose_project_label")} htmlFor="service-compose" tip={t("directory.compose_project_tip")}>
              <Input
                id="service-compose"
                mono
                type="text"
                value={values.composeProject}
                onChange={(event) => change("composeProject", event.target.value)}
                placeholder={t("directory.compose_project_placeholder")}
                maxLength={63}
                autoComplete="off"
                required
              />
            </Field>
          )}
          {values.nature === "infra" && (
            <Field label={t("directory.provides_label")} tip={t("directory.provides_tip")}>
              <Checks>
                {capabilities.map((capability) => (
                  <Checkbox
                    key={capability}
                    label={t(`directory.provides_${capability}`)}
                    checked={values.provides.includes(capability)}
                    onChange={() => change("provides", toggled(values.provides, capability))}
                  />
                ))}
              </Checks>
            </Field>
          )}
        </>
      ),
      summary: () => [
        { label: t("directory.name_label"), value: values.name, mono: true },
        { label: t("directory.title_label"), value: values.title === "" ? "—" : values.title },
        ...(showsMachine(machines.length) ? [{ label: t("directory.machine_label"), value: machines.find((machine) => machine.id === values.machineID)?.name ?? "—" }] : []),
        { label: t("directory.category_label"), value: values.category === "" ? t("directory.category_auto") : t(`directory.category_${values.category}`) },
        { label: t("directory.nature_label"), value: t(`directory.nature_${values.nature}`) },
        { label: t("directory.origin_label"), value: values.origin === "compose" ? `${t("directory.origin_compose")} · ${values.composeProject}` : t(`directory.origin_${values.origin}`) },
        ...(values.nature === "infra" ? [{ label: t("directory.provides_label"), value: values.provides.length === 0 ? "—" : values.provides.map((capability) => t(`directory.provides_${capability}`)).join(", ") }] : []),
      ],
    },
    {
      id: "units",
      title: t("directory.step_units"),
      // Un premier dossier vidé devant d'autres : le refus est celui du serveur.
      validate: () => (values.origin !== "binary" && values.units.some((unit) => hasBlankFirstFolder(unit.dataMounts)) ? "directory.data_path_invalid" : null),
      render: () => (
        <>
          <p className="secondary">{t(values.origin === "compose" ? "directory.units_help_compose" : "directory.units_help")}</p>
          <div className="units">
            {values.units.map((unit, index) => (
              <UnitEditor
                key={index}
                index={index}
                unit={unit}
                origin={values.origin}
                canRemove={values.units.length > 1}
                change={(key, value) => changeUnit(index, key, value)}
                remove={() => removeUnit(index)}
              />
            ))}
            <div className="cluster">
              <Button icon="plus" onClick={addUnit}>
                {t("directory.unit_add")}
              </Button>
            </div>
          </div>
        </>
      ),
      summary: () => values.units.map((unit, index) => ({ label: t("directory.unit_number", index + 1), value: unitSummary(unit, values.origin), mono: true })),
    },
    {
      id: "projects",
      title: t("directory.step_projects"),
      render: () => (
        <>
          <p className="secondary">{t("directory.projects_help")}</p>
          <p className="secondary">{t("directory.projects_optional")}</p>
          {projects.length === 0 ? (
            <p className="secondary">{t("directory.projects_none_here")}</p>
          ) : (
            <Field label={t("directory.projects_label")} htmlFor="service-project">
              <Select
                id="service-project"
                value={values.environmentID}
                options={[
                  { value: "", label: t("directory.projects_none_choice") },
                  ...projects.map((project) => ({ value: mainEnvironmentOf(project)?.id ?? "", label: project.name })),
                ]}
                onChange={(environmentID) => change("environmentID", environmentID)}
              />
            </Field>
          )}
          <NewProject mainEnvironmentName={mainEnvironmentName} onCreated={(project) => change("environmentID", mainEnvironmentOf(project)?.id ?? "")} />
          <ProposedAddress host={proposedHost} machineID={values.machineID} />
        </>
      ),
      summary: () => [
        {
          label: t("directory.projects_label"),
          value: projects.find((project) => project.environments.some((environment) => environment.id === values.environmentID))?.name ?? "—",
        },
      ],
    },
  ];
}

// Une unité : le champ qui la retrouve parmi ce que la machine montre
// dépend de l'origine du service, le conteneur ou l'unité systemd. Un
// binaire n'a pas d'image. Version, ports, dossier de données, empreinte et
// politique de mise à jour sont sous « Avancé ».
function UnitEditor({
  index,
  unit,
  origin,
  canRemove,
  change,
  remove,
}: {
  index: number;
  unit: UnitFormValues;
  origin: Origin;
  canRemove: boolean;
  change: <Key extends keyof UnitFormValues>(key: Key, value: UnitFormValues[Key]) => void;
  remove: () => void;
}) {
  const t = useT();
  const prefix = `unit-${String(index)}`;
  // Le port d'un binaire est ce que le relevé systemd ne dit pas : il se
  // demande à côté de l'unité, pas sous « Avancé ». Pour un conteneur, il
  // vient de la détection et reste un réglage fin.
  const portsField = (
    <Field label={t("directory.unit_ports_label")} htmlFor={`${prefix}-ports`} help={t("directory.unit_ports_help")}>
      <Input
        id={`${prefix}-ports`}
        mono
        type="text"
        value={unit.ports}
        onChange={(event) => change("ports", event.target.value)}
        placeholder={t("directory.unit_ports_placeholder")}
        autoComplete="off"
      />
    </Field>
  );
  return (
    <div className="unit-card">
      <div className="unit-head">
        <b>{t("directory.unit_number", index + 1)}</b>
        {canRemove && (
          <Button small variant="ghost" icon="x" onClick={remove}>
            {t("directory.unit_remove")}
          </Button>
        )}
      </div>
      <div className="grid-2">
        <Field label={t(origin === "compose" ? "directory.unit_name_compose_label" : "directory.unit_name_label")} htmlFor={`${prefix}-name`} help={t(origin === "compose" ? "directory.unit_name_compose_help" : "directory.unit_name_help")}>
          <Input id={`${prefix}-name`} mono type="text" value={unit.name} onChange={(event) => change("name", event.target.value)} maxLength={63} autoComplete="off" required />
        </Field>
        {origin !== "binary" && (
          <Field label={t("directory.unit_image_label")} htmlFor={`${prefix}-image`} help={t("directory.unit_image_help")}>
            <Input
              id={`${prefix}-image`}
              mono
              type="text"
              value={unit.image}
              onChange={(event) => change("image", event.target.value)}
              placeholder={t("directory.unit_image_placeholder")}
              maxLength={512}
              autoComplete="off"
              required
            />
          </Field>
        )}
        {origin === "container" && (
          <Field label={t("directory.unit_container_label")} htmlFor={`${prefix}-container`} help={t("directory.unit_container_help")}>
            <Input id={`${prefix}-container`} mono type="text" value={unit.containerName} onChange={(event) => change("containerName", event.target.value)} maxLength={255} autoComplete="off" required />
          </Field>
        )}
        {origin === "binary" && (
          <Field label={t("directory.unit_systemd_label")} htmlFor={`${prefix}-systemd`} help={t("directory.unit_systemd_help")}>
            <Input
              id={`${prefix}-systemd`}
              mono
              type="text"
              value={unit.systemdUnit}
              onChange={(event) => change("systemdUnit", event.target.value)}
              placeholder={t("directory.unit_systemd_placeholder")}
              maxLength={257}
              autoComplete="off"
              required
            />
          </Field>
        )}
        {origin === "binary" && portsField}
      </div>
      <Fold label={t("wizard.advanced")} initiallyOpen={hasAdvancedUnitValues(unit, origin)}>
        <div className="grid-2">
          <Field label={t("directory.unit_version_label")} htmlFor={`${prefix}-version`} help={t("directory.unit_version_help")}>
            <Input id={`${prefix}-version`} mono type="text" value={unit.version} onChange={(event) => change("version", event.target.value)} maxLength={128} autoComplete="off" />
          </Field>
          {origin !== "binary" && portsField}
        </div>
        {origin !== "binary" && (
          <>
            <Field
              label={t("directory.data_path_label")}
              htmlFor={`${prefix}-data`}
              tip={t("directory.data_path_tip")}
              help={hasBlankFirstFolder(unit.dataMounts) ? t("directory.data_path_invalid") : undefined}
            >
              <Input
                id={`${prefix}-data`}
                mono
                type="text"
                value={firstDataPath(unit.dataMounts)}
                onChange={(event) => change("dataMounts", withFirstDataPath(unit.dataMounts, event.target.value))}
                placeholder={t("directory.data_path_placeholder")}
                maxLength={255}
                autoComplete="off"
              />
            </Field>
            <div className="grid-2">
              <Field label={t("directory.unit_digest_label")} htmlFor={`${prefix}-digest`} help={t("directory.unit_digest_help")}>
                <Input id={`${prefix}-digest`} mono type="text" value={unit.digest} onChange={(event) => change("digest", event.target.value)} maxLength={71} autoComplete="off" />
              </Field>
              {/* La politique ne vaut que pour un conteneur : un binaire se suit. */}
              <Field label={t("directory.update_policy_label")} htmlFor={`${prefix}-policy`}>
                <EnumSelect id={`${prefix}-policy`} value={unit.updatePolicy} values={updatePolicies} labelKey="update.policy_" onChange={(policy) => change("updatePolicy", policy)} />
              </Field>
            </div>
          </>
        )}
      </Fold>
    </div>
  );
}
