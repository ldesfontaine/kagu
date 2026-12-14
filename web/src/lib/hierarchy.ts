import type { DeclaredService, Project } from "../api/directory";
import type { Translate } from "../i18n/context";

// Un segment du fil : un lien vers la page d'un niveau, ou du texte quand ce
// niveau n'a pas de page à ouvrir. Le dernier est la page où l'on est.
export interface Crumb {
  label: string;
  to?: string;
}

// R-OBJ-10 (06 §1.2, §1.3) : un niveau qui n'a qu'un élément ne se montre
// pas. Seul lieu qui décide de ce qui se replie : le mot d'environnement,
// la machine, la page d'un projet, les segments du fil d'Ariane. Les listes
// Projets et Machines, elles, restent toujours : c'est par elles qu'on
// ajoute.

export const projectsPath = "/projets";

// Le catalogue, et la fiche d'un de ses modèles.
export const catalogPagePath = "/catalogue";

export function modelPagePath(name: string): string {
  return `${catalogPagePath}/${encodeURIComponent(name)}`;
}

// L'assistant d'un modèle : la fenêtre de sa fiche.
export function modelInstallPath(name: string): string {
  return `${modelPagePath(name)}/installer`;
}

// « Nouveau service › Une image » : la porte de tout nouveau service.
export const newServicePath = "/services/nouveau";

// La liste des services non rangés : la recherche à plat, filtrée.
export const unfiledPath = "/services?non-range=1";

export function servicePath(serviceID: string): string {
  return `/services/annuaire/${encodeURIComponent(serviceID)}`;
}

// La page d'un projet, ouverte sur un environnement quand il en a plusieurs.
export function projectPagePath(projectID: string, environmentName = ""): string {
  const path = `${projectsPath}/${encodeURIComponent(projectID)}`;
  return environmentName === "" ? path : `${path}?environnement=${encodeURIComponent(environmentName)}`;
}

// Un environnement se nomme (sélecteur, fil, filtre) seulement quand le
// projet en a plusieurs : avec un seul, ni sélecteur ni nom de principal.
export function showsEnvironments(project: { environments: readonly unknown[] }): boolean {
  return project.environments.length > 1;
}

// Une machine se nomme (puce, pied de tuile, question, filtre) seulement à
// partir de la deuxième.
export function showsMachine(machineCount: number): boolean {
  return machineCount > 1;
}

// La page d'un projet n'existe que s'il a plusieurs services ou plusieurs
// environnements ; un projet d'un seul service ouvre ce service. Un projet
// vide garde sa page : c'est là qu'on lui ajoute un service ou qu'on le
// retire.
export function projectHasPage(project: Pick<Project, "service_ids" | "environments">): boolean {
  return project.service_ids.length !== 1 || showsEnvironments(project);
}

// Où mène un projet : sa page, ou son seul service.
export function projectTarget(project: Pick<Project, "id" | "service_ids" | "environments">): string {
  const only = project.service_ids[0];
  return projectHasPage(project) || only === undefined ? projectPagePath(project.id) : servicePath(only);
}

// Le fil d'un service, le même quel que soit le chemin pris (machine,
// recherche, accueil) : `Projets › <projet> › <environnement> › <service>`.
// La machine n'en est jamais un segment. Le projet se tait quand il n'a que
// ce service et en porte le nom ; il n'est un lien que s'il a sa page.
// L'environnement ne paraît qu'avec un second. Un service non rangé passe
// par la liste des non rangés. project absent : pas encore lu.
export function serviceCrumbs(
  t: Translate,
  service: Pick<DeclaredService, "name" | "environment_id">,
  project: Pick<Project, "id" | "name" | "service_ids" | "environments"> | undefined,
): Crumb[] {
  const crumbs: Crumb[] = [{ label: t("nav.projects"), to: projectsPath }];
  if (service.environment_id === "") {
    crumbs.push({ label: t("project.unfiled_crumb"), to: unfiledPath });
  } else if (project !== undefined) {
    const hasPage = projectHasPage(project);
    if (hasPage || project.name !== service.name) {
      crumbs.push(hasPage ? { label: project.name, to: projectPagePath(project.id) } : { label: project.name });
    }
    const environment = project.environments.find((candidate) => candidate.id === service.environment_id);
    if (showsEnvironments(project) && environment !== undefined) {
      crumbs.push({ label: environment.name, to: projectPagePath(project.id, environment.name) });
    }
  }
  crumbs.push({ label: service.name });
  return crumbs;
}
