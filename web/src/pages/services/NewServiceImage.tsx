import { useState } from "react";
import { useNavigate } from "react-router";

import { deployService, saveDeclaredService, useProjects, useProposedPort, type DeclaredService } from "../../api/directory";
import { useMachines } from "../../api/machines";
import { Button } from "../../components/Button";
import { Fold } from "../../components/Disclosure";
import { Failure } from "../../components/Failure";
import { Field, Input, Textarea } from "../../components/Field";
import { MachineSelect } from "../../components/MachineSelect";
import { PasteEnvModal } from "../../components/PasteEnvModal";
import { ModalForm } from "../../components/ModalForm";
import { ServiceFileEditor } from "../../components/ServiceFileEditor";
import { useAction } from "../../hooks/useAction";
import { useFileReference, useT } from "../../i18n/context";
import { emptyServiceForm, emptyUnitForm, serviceRequestOf, withFirstDataPath } from "../../lib/directory";
import { servicePath, showsMachine } from "../../lib/hierarchy";
import {
  afterDeploy,
  canDeployImage,
  composeFieldsOfSettings,
  declareThenDeploy,
  defaultServiceName,
  filesOfSettings,
  imageFieldError,
  memoryFieldError,
  noMoreSettings,
  placementOf,
  secretsOfSettings,
  splitImage,
  type DeclaredAndDeployed,
  type MoreSettings,
} from "../../lib/newServiceImage";
import type { PasteChanges } from "../../lib/dotenv";
import { mainEnvironmentOf } from "../../lib/projects";
import { replaceWithReference, variableNameFor } from "../../lib/serviceFiles";

// « Nouveau service › Une image » : quatre champs (image, port, projet,
// environnement) et « Déployer ». Le reste est sous « Plus de réglages ». La
// machine ne se demande que s'il y en a plusieurs (R-OBJ-10) ; Projet et
// Environnement se montrent toujours, préremplis. Ce qui n'est pas tapé se
// déduit : rien n'est recopié dans l'état avant la première frappe.
// initialImage : le champ part de cette saisie (les tests de rendu).
export function NewServiceImage({ initialImage = "" }: { initialImage?: string }) {
  const t = useT();
  const reference = useFileReference();
  const navigate = useNavigate();
  const action = useAction();
  const machines = useMachines().data?.machines ?? [];
  const projectsData = useProjects().data;
  const projects = projectsData?.projects ?? [];
  const [typedMachine, setMachine] = useState("");
  const [image, setImage] = useState(initialImage);
  const [containerPort, setContainerPort] = useState("");
  const [typedName, setName] = useState<string | null>(null);
  const [typedProject, setProject] = useState<string | null>(null);
  const [typedEnvironment, setEnvironment] = useState<string | null>(null);
  const [dataPath, setDataPath] = useState("");
  const [more, setMore] = useState(noMoreSettings);

  const machineID = typedMachine !== "" ? typedMachine : (machines[0]?.id ?? "");
  const proposedPort = useProposedPort(machineID);
  const proposed = proposedPort.data;
  const name = typedName ?? defaultServiceName;
  const projectName = typedProject ?? name;
  const existingProject = projects.find((project) => project.name === projectName.trim());
  const environmentName = typedEnvironment ?? mainEnvironmentOf(existingProject ?? { environments: [] })?.name ?? projectsData?.main_environment_name ?? "";
  const imageError = imageFieldError(image);
  const memoryError = memoryFieldError(more.memory);
  const closeLater = () => void navigate("/services", { replace: true });
  const canDeploy = canDeployImage({ image, containerPort, proposalRead: proposed !== null, proposalFailed: proposedPort.error !== null }) && memoryError === null;
  const hostPort = proposed === null || proposed.via_proxy ? 0 : proposed.host_port;

  // pasted : un .env collé que « Appliquer et déployer » donne au geste ; ses
  // valeurs de secret partent dans le déploiement et ne sont gardées nulle part.
  const deploy = (pasted?: PasteChanges) => {
    action.run(() => declareAndDeploy(pasted), {
      topic: "directory",
      onDone: (outcome) => {
        const next = afterDeploy(outcome);
        void navigate(servicePath(next.serviceID), { replace: true, state: next.state });
      },
    });
  };

  // La déclaration puis le déploiement ; le projet neuf et l'environnement
  // absent sont créés par le serveur, dans la transaction de la déclaration.
  // Une déclaration réussie dont le déploiement échoue mène à la fiche, avec
  // l'erreur : le service existe, un second clic se heurterait à son nom.
  function declareAndDeploy(pasted?: PasteChanges): Promise<DeclaredAndDeployed<DeclaredService>> {
    const settings = pasted === undefined ? more : { ...more, pasted };
    return declareThenDeploy(
      () => declare(settings),
      (serviceID) => deployService(serviceID, false, pasted?.secretValues ?? null, ""),
    );
  }

  async function declare(settings: MoreSettings): Promise<DeclaredService> {
    const placement = placementOf(existingProject, projectName.trim(), environmentName.trim());
    const form = emptyServiceForm();
    const { image: imageName, version } = splitImage(image);
    const filedFiles = filesOfSettings(settings, reference);
    form.machineID = machineID;
    form.name = name;
    form.composeProject = name;
    const unit = emptyUnitForm();
    form.units = [
      {
        ...unit,
        name,
        image: imageName,
        version,
        ports: publishedPort(hostPort, containerPort),
        dataMounts: withFirstDataPath([], dataPath),
        compose: { ...unit.compose, ...composeFieldsOfSettings(settings) },
        files: filedFiles.files,
      },
    ];
    form.variables = [...secretsOfSettings(settings), ...filedFiles.secrets];
    return saveDeclaredService(undefined, { ...serviceRequestOf(form), ...placement });
  }

  return (
    <ModalForm
      title={t("service.new_image_title")}
      onClose={closeLater}
      dirty={image !== "" || containerPort !== ""}
      wide
      onSubmit={() => deploy()}
      submitLabel={t("service.deploy")}
      submitIcon="plus"
      busy={action.busy}
      canSubmit={canDeploy}
      error={action.error}
    >
      <p className="secondary">{t("service.new_image_subtitle")}</p>
      <Field
        label={t("directory.unit_image_label")}
        htmlFor="new-service-image"
        help={imageError === null ? t("service.image_example") : `${t(imageError)} ${t("service.image_example")}`}
      >
        <Input
          id="new-service-image"
          mono
          type="text"
          value={image}
          onChange={(event) => setImage(event.target.value)}
          placeholder={t("directory.unit_image_placeholder")}
          maxLength={512}
          autoComplete="off"
          autoFocus
          required
        />
      </Field>
      <Field label={t("service.port_label")} htmlFor="new-service-port" help={t("service.port_help")}>
        <Input
          id="new-service-port"
          mono
          type="text"
          inputMode="numeric"
          value={containerPort}
          onChange={(event) => setContainerPort(event.target.value)}
          placeholder={t("service.port_placeholder")}
          autoComplete="off"
          required
        />
      </Field>
      <Failure error={proposedPort.error} />
      {proposed !== null && (
        <PortOnly hostPort={proposed.host_port} viaProxy={proposed.via_proxy} machineName={showsMachine(machines.length) ? machineNameOf(machines, machineID) : null} />
      )}
      {showsMachine(machines.length) && (
        <Field label={t("directory.machine_label")} htmlFor="new-service-machine" tip={t("directory.machine_tip")}>
          <MachineSelect id="new-service-machine" icon="server" machines={machines} value={machineID} onChange={setMachine} />
        </Field>
      )}
      <div className="grid-2">
        <Field label={t("directory.projects_label")} htmlFor="new-service-project">
          <Input id="new-service-project" mono type="text" value={projectName} onChange={(event) => setProject(event.target.value)} maxLength={24} autoComplete="off" required />
        </Field>
        <Field label={t("project.environment_label")} htmlFor="new-service-environment">
          <Input id="new-service-environment" mono type="text" value={environmentName} onChange={(event) => setEnvironment(event.target.value)} maxLength={16} autoComplete="off" required />
        </Field>
      </div>
      <Fold label={t("service.more_settings")} initiallyOpen={false}>
        <Field label={t("directory.name_label")} htmlFor="new-service-name" help={t("directory.name_help")}>
          <Input id="new-service-name" mono type="text" value={name} onChange={(event) => setName(event.target.value)} maxLength={21} autoComplete="off" required />
        </Field>
        <Field label={t("directory.data_path_label")} htmlFor="new-service-data" tip={t("directory.data_path_tip")}>
          <Input
            id="new-service-data"
            mono
            type="text"
            value={dataPath}
            onChange={(event) => setDataPath(event.target.value)}
            placeholder={t("directory.data_path_placeholder")}
            maxLength={255}
            autoComplete="off"
          />
        </Field>
        <Field label={t("service.variables_label")} htmlFor="new-service-variables" help={t("service.variables_help")}>
          <Textarea
            id="new-service-variables"
            mono
            rows={4}
            value={more.variables}
            onChange={(event) => setMore({ ...more, variables: event.target.value })}
            placeholder={t("service.variables_placeholder")}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
          />
        </Field>
        <PastedVariables
          unitName={name}
          pasted={more.pasted}
          busy={action.busy}
          canDeploy={canDeploy}
          onPaste={(pasted) => setMore({ ...more, pasted })}
          onPasteAndDeploy={deploy}
        />
        <Field label={t("service.health_label")} htmlFor="new-service-health" help={t("service.health_help")}>
          <Input
            id="new-service-health"
            mono
            type="text"
            value={more.health}
            onChange={(event) => setMore({ ...more, health: event.target.value })}
            placeholder={t("service.health_placeholder")}
            autoComplete="off"
          />
        </Field>
        <div className="grid-2">
          <Field
            label={t("service.memory_label")}
            htmlFor="new-service-memory"
            help={memoryError === null ? t("service.memory_help") : `${t(memoryError)} ${t("service.memory_help")}`}
          >
            <Input
              id="new-service-memory"
              mono
              type="text"
              inputMode="numeric"
              value={more.memory}
              onChange={(event) => setMore({ ...more, memory: event.target.value })}
              placeholder={t("service.memory_placeholder")}
              autoComplete="off"
            />
          </Field>
          <Field label={t("service.command_label")} htmlFor="new-service-command" help={t("service.command_help")}>
            <Input
              id="new-service-command"
              mono
              type="text"
              value={more.command}
              onChange={(event) => setMore({ ...more, command: event.target.value })}
              placeholder={t("service.command_placeholder")}
              autoComplete="off"
            />
          </Field>
        </div>
        <Field label={t("files.tab")} htmlFor="new-service-file-path" help={t("files.path_help")}>
          <Input
            id="new-service-file-path"
            mono
            type="text"
            value={more.file.path}
            onChange={(event) => setMore({ ...more, file: { ...more.file, path: event.target.value } })}
            placeholder="/etc/nginx/nginx.conf"
            maxLength={255}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
          />
        </Field>
        {more.file.path.trim() !== "" && (
          <ServiceFileEditor
            label={t("files.content_label")}
            value={more.file.content}
            onChange={(content) => setMore({ ...more, file: { ...more.file, content } })}
            onReplace={(line, key) => {
              const secret = variableNameFor(key, [...secretsOfSettings(more).map((variable) => variable.name), ...more.file.secrets]);
              setMore({ ...more, file: { ...more.file, content: replaceWithReference(more.file.content, line, reference, secret), secrets: [...more.file.secrets, secret] } });
            }}
          />
        )}
        <Button to="/services/annuaire/nouveau" icon="plus">
          {t("service.declare_present")}
        </Button>
      </Fold>
    </ModalForm>
  );
}

// « Coller un .env » sous Variables : « Appliquer » remplit le formulaire
// (R-D3-12) ; rien ne part avant « Déployer ». « Appliquer et déployer » (quand
// le formulaire se déploie) déclare et déploie d'un geste : les valeurs de
// secret collées partent dans le déploiement, la page ne les garde pas.
function PastedVariables({
  unitName,
  pasted,
  busy,
  canDeploy,
  onPaste,
  onPasteAndDeploy,
}: {
  unitName: string;
  pasted: PasteChanges | null;
  busy: boolean;
  canDeploy: boolean;
  onPaste: (pasted: PasteChanges) => void;
  onPasteAndDeploy: (pasted: PasteChanges) => void;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <div>
      <Button onClick={() => setOpen(true)}>{t("variables.paste")}</Button>
      {pasted !== null && <p className="secondary">{t("variables.paste_applied", Object.keys(pasted.settings).length, pasted.secrets.length)}</p>}
      {open && (
        <PasteEnvModal
          units={[{ name: unitName, env: {} }]}
          variables={[]}
          busy={busy}
          onApply={(changes) => {
            onPaste(changes);
            setOpen(false);
          }}
          onApplyAndDeploy={canDeploy ? onPasteAndDeploy : undefined}
          onClose={() => setOpen(false)}
        />
      )}
    </div>
  );
}

// R-ADR-3 : sans proxy, un service n'est joignable que par son port publié ;
// l'écran dit celui que le serveur propose, sans le recalculer.
function PortOnly({ hostPort, viaProxy, machineName }: { hostPort: number; viaProxy: boolean; machineName: string | null }) {
  const t = useT();
  if (viaProxy) {
    return null;
  }
  if (hostPort === 0) {
    return <p className="secondary">{t("service.port_none_free")}</p>;
  }
  return <p className="secondary">{machineName === null ? t("service.port_only_alone", hostPort) : t("service.port_only", hostPort, machineName)}</p>;
}

function machineNameOf(machines: { id: string; name: string }[], machineID: string): string {
  return machines.find((machine) => machine.id === machineID)?.name ?? "";
}

// Le port publié « hôte:conteneur » ; sans port à publier (un proxy sert la
// machine, ou plus rien de libre), le port du conteneur seul : rien n'est publié.
function publishedPort(hostPort: number, containerPort: string): string {
  const port = containerPort.trim();
  return hostPort === 0 ? port : `${String(hostPort)}:${port}`;
}
