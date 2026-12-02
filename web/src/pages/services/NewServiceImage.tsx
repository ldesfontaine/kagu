import { useState } from "react";
import { useNavigate } from "react-router";

import { deployService, saveDeclaredService, saveProject, useProjects, useProposedPort, type DeclaredService, type Project, type ServiceRequest } from "../../api/directory";
import { useMachines } from "../../api/machines";
import { Button } from "../../components/Button";
import { Fold } from "../../components/Disclosure";
import { Failure } from "../../components/Failure";
import { Field, Input } from "../../components/Field";
import { MachineSelect } from "../../components/MachineSelect";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { emptyServiceForm, emptyUnitForm, serviceRequestOf } from "../../lib/directory";
import { servicePath, showsMachine } from "../../lib/hierarchy";
import { canDeployImage, defaultServiceName, imageFieldError, placementOf, splitImage } from "../../lib/newServiceImage";
import { mainEnvironmentOf } from "../../lib/projects";

// « Nouveau service › Une image » : quatre champs (image, port, projet,
// environnement) et « Déployer ». Le reste est sous « Plus de réglages ». La
// machine ne se demande que s'il y en a plusieurs (R-OBJ-10) ; Projet et
// Environnement se montrent toujours, préremplis. Ce qui n'est pas tapé se
// déduit : rien n'est recopié dans l'état avant la première frappe.
// initialImage : le champ part de cette saisie (les tests de rendu).
export function NewServiceImage({ initialImage = "" }: { initialImage?: string }) {
  const t = useT();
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

  const machineID = typedMachine !== "" ? typedMachine : (machines[0]?.id ?? "");
  const proposedPort = useProposedPort(machineID);
  const proposed = proposedPort.data;
  const name = typedName ?? defaultServiceName;
  const projectName = typedProject ?? name;
  const existingProject = projects.find((project) => project.name === projectName.trim());
  const environmentName = typedEnvironment ?? mainEnvironmentOf(existingProject ?? { environments: [] })?.name ?? projectsData?.main_environment_name ?? "";
  const imageError = imageFieldError(image);
  const closeLater = () => void navigate("/services", { replace: true });
  const hostPort = proposed === null || proposed.via_proxy ? 0 : proposed.host_port;

  const deploy = () => {
    action.run(() => declareAndDeploy(), {
      topic: "directory",
      onDone: (saved) => void navigate(servicePath(saved.id), { replace: true }),
    });
  };

  // Le projet puis le service, puis le déploiement ; un projet neuf est créé
  // avec son environnement, un environnement absent d'un projet qui existe
  // l'est par le serveur, avec la déclaration.
  async function declareAndDeploy(): Promise<DeclaredService> {
    const placement = await placementIn(existingProject, projectName.trim(), environmentName.trim());
    const form = emptyServiceForm();
    const { image: imageName, version } = splitImage(image);
    form.machineID = machineID;
    form.name = name;
    form.composeProject = name;
    form.units = [{ ...emptyUnitForm(), name, image: imageName, version, ports: publishedPort(hostPort, containerPort), dataPath }];
    const saved = await saveDeclaredService(undefined, { ...serviceRequestOf(form), ...placement });
    await deployService(saved.id, false, null);
    return saved;
  }

  return (
    <ModalForm
      title={t("service.new_image_title")}
      onClose={closeLater}
      dirty={image !== "" || containerPort !== ""}
      wide
      onSubmit={deploy}
      submitLabel={t("service.deploy")}
      submitIcon="plus"
      busy={action.busy}
      canSubmit={canDeployImage({ image, containerPort, proposalRead: proposed !== null, proposalFailed: proposedPort.error !== null })}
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
        <Button to="/services/annuaire/nouveau" icon="plus">
          {t("service.declare_present")}
        </Button>
      </Fold>
    </ModalForm>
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

// Où ranger le service : l'environnement du projet qui existe (créé par le
// serveur s'il manque), ou le principal d'un projet créé ici.
async function placementIn(existing: Project | undefined, projectName: string, environmentName: string): Promise<Pick<ServiceRequest, "environment_id" | "new_environment">> {
  if (existing === undefined) {
    const created = await saveProject(undefined, { name: projectName, title: "", environment: environmentName, publication: null });
    return { environment_id: mainEnvironmentOf(created)?.id ?? "" };
  }
  return placementOf(existing, environmentName);
}
