import { Navigate, useParams, useSearchParams } from "react-router";

import { useFilteredServices, useProject, type Environment, type Project } from "../api/directory";
import { ActionButton } from "../components/ActionButton";
import { Breadcrumb } from "../components/Breadcrumb";
import { Empty } from "../components/Card";
import { Choice } from "../components/Choice";
import { Failure } from "../components/Failure";
import { Loaded } from "../components/Loaded";
import { MoreMenu } from "../components/MoreMenu";
import { PageHead } from "../components/PageHead";
import { Tile, TileGrid } from "../components/Tile";
import { useShowsMachine } from "../hooks/useShowsMachine";
import { useT } from "../i18n/context";
import { newServicePath, projectHasPage, projectTarget, projectsPath, servicePath, showsEnvironments } from "../lib/hierarchy";
import { mainEnvironmentOf } from "../lib/projects";
import { useEnvironmentGestures } from "./projects/environmentGestures";
import { useProjectGestures } from "./projects/projectGestures";

// La page d'un projet (06 §4.5) : elle n'existe que s'il a plusieurs
// services ou plusieurs environnements ; sinon l'adresse ouvre son seul
// service (R-C1-10).
export function ProjectPage() {
  const { id = "" } = useParams();
  const project = useProject(id);
  return <Loaded resource={project}>{(data) => (projectHasPage(data) ? <ProjectView project={data} /> : <Navigate replace to={projectTarget(data)} />)}</Loaded>;
}

// L'en-tête, le sélecteur d'environnement s'il y en a plusieurs (le choix
// reste dans l'adresse, pour que le fil d'un service y ramène), puis les
// tuiles des services de l'environnement choisi.
function ProjectView({ project }: { project: Project }) {
  const t = useT();
  const gestures = useProjectGestures(project);
  const [params, setParams] = useSearchParams();
  const environment = chosenEnvironment(project, params.get("environnement") ?? "");
  const environmentGestures = useEnvironmentGestures(environment, () => setParams({}, { replace: true }));
  return (
    <>
      <Breadcrumb crumbs={[{ label: t("nav.projects"), to: projectsPath }, { label: project.name }]} />
      <PageHead
        title={project.name}
        subtitle={project.title}
        actions={
          <>
            <ActionButton route="POST /api/directory/services" icon="plus" to={newServicePath}>
              {t("project.new_service")}
            </ActionButton>
            <MoreMenu actions={[...gestures.actions, ...environmentGestures.actions]} />
          </>
        }
      />
      {showsEnvironments(project) && environment !== undefined && (
        <Choice
          label={t("project.environment_label")}
          name="project-environment"
          choices={project.environments.map((candidate) => candidate.name)}
          value={environment.name}
          text={(name) => name}
          onChange={(name) => setParams({ environnement: name }, { replace: true })}
        />
      )}
      {environment !== undefined && <EnvironmentServices environment={environment} named={showsEnvironments(project)} />}
      {gestures.dialog}
      {environmentGestures.dialog}
    </>
  );
}

// L'environnement de l'adresse, sinon le principal.
function chosenEnvironment(project: Project, name: string): Environment | undefined {
  return project.environments.find((candidate) => candidate.name === name) ?? mainEnvironmentOf(project) ?? project.environments[0];
}

// Une tuile par service : sa machine dans le pied à partir de la deuxième
// machine (R-OBJ-10), jamais une tuile groupée (R-C1-5). Vide, il ne dit
// « environnement » que si le projet en nomme plusieurs.
function EnvironmentServices({ environment, named }: { environment: Environment; named: boolean }) {
  const t = useT();
  const showMachine = useShowsMachine();
  const services = useFilteredServices({ machineID: "", projectID: "", environmentID: environment.id, unplaced: false });
  if (services.error) {
    return <Failure error={services.error} />;
  }
  const list = services.data?.services ?? [];
  if (services.data !== null && list.length === 0) {
    return <Empty icon="box" text={t(named ? "project.environment_empty" : "project.services_empty")} />;
  }
  return (
    <TileGrid>
      {list.map((service) => (
        <Tile
          key={service.id}
          to={servicePath(service.id)}
          icon="box"
          name={service.name}
          line={service.title !== "" ? service.title : t(`directory.origin_${service.origin}`)}
          foot={showMachine ? <span>{service.machine_name}</span> : undefined}
        />
      ))}
    </TileGrid>
  );
}
