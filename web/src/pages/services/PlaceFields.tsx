import { useState } from "react";

import type { DeclaredService, MoveDestination, Project } from "../../api/directory";
import { Field, Input } from "../../components/Field";
import { Select } from "../../components/Select";
import { useT } from "../../i18n/context";
import { showsEnvironments } from "../../lib/hierarchy";
import { mainEnvironmentOf } from "../../lib/projects";

// La valeur du choix « un projet nouveau », qu'aucun identifiant de projet ne
// porte.
const newProjectChoice = "";

// Le choix « Ranger dans… » : un projet qui existe et son environnement, ou
// le nom d'un projet à créer. Celui de « Ranger » et de « Prendre en main ».
interface PlaceChoice {
  projectID: string;
  setProjectID: (id: string) => void;
  projectName: string;
  setProjectName: (name: string) => void;
  project: Project | undefined;
  environmentID: string;
  setEnvironmentID: (id: string) => void;
  // null : rien de choisi encore (un projet nouveau sans nom).
  destination: MoveDestination | null;
  dirty: boolean;
}

export function usePlaceChoice(service: Pick<DeclaredService, "project_id" | "environment_id">, projects: Project[]): PlaceChoice {
  const [projectID, setProjectID] = useState(service.project_id !== "" ? service.project_id : (projects[0]?.id ?? newProjectChoice));
  const [projectName, setProjectName] = useState("");
  const [environmentID, setEnvironmentID] = useState(service.environment_id);
  const project = projects.find((candidate) => candidate.id === projectID);
  const chosenEnvironment = project?.environments.find((environment) => environment.id === environmentID) ?? (project && mainEnvironmentOf(project));
  return {
    projectID,
    setProjectID,
    projectName,
    setProjectName,
    project,
    environmentID: chosenEnvironment?.id ?? "",
    setEnvironmentID,
    destination: destinationOf(project, chosenEnvironment?.id, projectName.trim()),
    dirty: projectID !== service.project_id || projectName !== "",
  };
}

function destinationOf(project: Project | undefined, environmentID: string | undefined, projectName: string): MoveDestination | null {
  if (project === undefined) {
    return projectName === "" ? null : { project_name: projectName };
  }
  return environmentID === undefined ? null : { environment_id: environmentID };
}

// Les champs du choix ; l'environnement n'est demandé que si le projet en a
// plusieurs. idPrefix distingue les champs de deux formulaires.
export function PlaceFields({ choice, projects, idPrefix }: { choice: PlaceChoice; projects: Project[]; idPrefix: string }) {
  const t = useT();
  const projectOptions = [
    ...projects.map((candidate) => ({ value: candidate.id, label: candidate.name })),
    { value: newProjectChoice, label: t("directory.move_new_project") },
  ];
  const project = choice.project;
  return (
    <>
      <Field label={t("project.col_project")} htmlFor={`${idPrefix}-project`}>
        <Select id={`${idPrefix}-project`} value={choice.projectID} options={projectOptions} onChange={choice.setProjectID} />
      </Field>
      {project === undefined && (
        <Field label={t("project.name_label")} htmlFor={`${idPrefix}-project-name`} help={t("project.name_help")}>
          <Input
            id={`${idPrefix}-project-name`}
            mono
            type="text"
            value={choice.projectName}
            onChange={(event) => choice.setProjectName(event.target.value)}
            placeholder={t("project.name_placeholder")}
          />
        </Field>
      )}
      {project !== undefined && showsEnvironments(project) && (
        <Field label={t("project.environment_label")} htmlFor={`${idPrefix}-environment`}>
          <Select
            id={`${idPrefix}-environment`}
            value={choice.environmentID}
            options={project.environments.map((environment) => ({ value: environment.id, label: environment.name }))}
            onChange={choice.setEnvironmentID}
          />
        </Field>
      )}
    </>
  );
}
