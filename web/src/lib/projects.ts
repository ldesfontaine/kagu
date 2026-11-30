import type { Environment, MoveDestination, PlacementOption, Project, ProjectRequest } from "../api/directory";

// Un projet et sa page publique, côté formulaire. Le formulaire est aussi le
// corps de l'enregistrement : le serveur remplace le projet entier, sa
// publication comprise, et un projet non publié n'envoie pas de page.

export interface ProjectFormValues {
  name: string;
  title: string;
  // Le nom du principal : à la création seulement (R-C1-1).
  environment: string;
  published: boolean;
  slug: string;
  announcement: string;
  language: string;
}

// La langue d'une page neuve est celle de l'interface ; le principal porte
// le nom que le serveur rend (main_environment_name), celui qu'il prend quand
// rien n'est tapé.
export function emptyProjectForm(language: string, mainEnvironmentName: string): ProjectFormValues {
  return { name: "", title: "", environment: mainEnvironmentName, published: false, slug: "", announcement: "", language };
}

export function projectFormOf(project: Project): ProjectFormValues {
  const publication = project.publication;
  return {
    name: project.name,
    title: project.title,
    environment: mainEnvironmentOf(project)?.name ?? "",
    published: publication !== null,
    slug: publication?.slug ?? "",
    announcement: publication?.announcement ?? "",
    language: publication?.language ?? "",
  };
}

export function projectRequestOf(values: ProjectFormValues): ProjectRequest {
  return {
    name: values.name,
    title: values.title,
    environment: values.environment,
    publication: values.published ? { slug: values.slug, announcement: values.announcement, language: values.language } : null,
  };
}

// L'adresse que le serveur donnerait à un projet qu'on publie : son nom, dont
// les tirets bas deviennent des tirets (un slug n'en admet pas).
export function slugSuggestionOf(name: string): string {
  return name.trim().replace(/_/g, "-");
}

// L'environnement principal, celui que le serveur dit tel : un service rangé
// dans le projet y entre.
export function mainEnvironmentOf(project: Pick<Project, "environments">): Environment | undefined {
  return project.environments.find((environment) => environment.main);
}

// Le nom d'un projet dans une liste : son titre, sinon son nom.
export function projectLabel(project: Pick<Project, "name" | "title">): string {
  return project.title !== "" ? project.title : project.name;
}

// L'adresse publique, sans l'hôte : c'est le chemin qui distingue les pages.
export function publicAddressOf(slug: string): string {
  return `/statut/${slug}`;
}

// Ranger dans un projet proposé : son principal s'il existe, sinon le projet
// se crée du même geste.
export function placementDestination(option: PlacementOption): MoveDestination {
  return option.environment_id !== "" ? { environment_id: option.environment_id } : { project_name: option.project_name };
}

// « Tout valider » : chaque service va dans le projet coché, l'un après
// l'autre ; picked dit le projet coché d'un service, le proposé sinon.
export async function validatePlacements(
  choices: { service_id: string; options: PlacementOption[] }[],
  picked: Record<string, string>,
  move: (serviceID: string, to: MoveDestination) => Promise<unknown>,
): Promise<void> {
  for (const choice of choices) {
    const option = choice.options.find((candidate) => candidate.project_name === picked[choice.service_id]) ?? choice.options[0];
    if (option !== undefined) {
      await move(choice.service_id, placementDestination(option));
    }
  }
}
