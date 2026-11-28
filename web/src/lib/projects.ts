import type { Environment, Project, ProjectRequest } from "../api/directory";
import type { Translate } from "../i18n/context";

// Un projet et sa page publique, côté formulaire. Le formulaire est aussi le
// corps de l'enregistrement : le serveur remplace le projet entier, sa
// publication comprise, et un projet non publié n'envoie pas de page.

// Le nom du principal qu'on propose ; le serveur prend le même quand rien
// n'est tapé.
export const mainEnvironmentName = "production";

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

// La langue d'une page neuve est celle de l'interface.
export function emptyProjectForm(language: string): ProjectFormValues {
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

export function projectsSubtitle(t: Translate, count: number): string {
  if (count === 0) {
    return t("project.subtitle_none");
  }
  return count === 1 ? t("project.subtitle_one") : t("project.subtitle", count);
}
