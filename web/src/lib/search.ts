import type { DeclaredService, Project } from "../api/directory";
import type { Machine } from "../api/machines";
import { projectTarget, servicePath, showsEnvironments } from "./hierarchy";

// La recherche de la barre (06 §1.1) : un nom tapé trouve un service, un
// projet, une machine. Chaque résultat dit où il est (`ghost — blog`),
// l'environnement en plus quand le projet en a plusieurs, la machine à
// partir de la deuxième (R-OBJ-10).

export type SearchKind = "services" | "projects" | "machines";

export interface SearchHit {
  key: string;
  name: string;
  where: string;
  to: string;
}

export interface SearchGroup {
  kind: SearchKind;
  hits: SearchHit[];
}

// Ce que la recherche lit : les projets de la liste Projets pour les
// trouver, tous les projets pour nommer celui d'un service.
export interface SearchSources {
  services: readonly DeclaredService[];
  projects: readonly Project[];
  shownProjects: readonly Project[];
  machines: readonly Pick<Machine, "id" | "name">[];
  // showMachine : la machine se nomme (useShowsMachine).
  showMachine: boolean;
}

// Cinq résultats par sorte au plus : la suite se lit dans la recherche à plat.
const hitsPerGroup = 5;

export function matchesName(name: string, query: string): boolean {
  return name.toLowerCase().includes(query.trim().toLowerCase());
}

// Les résultats groupés par sorte, les sortes vides omises ; une requête
// vide ne cherche rien. unfiled : le mot d'un service rangé nulle part.
export function searchGroups(query: string, sources: SearchSources, unfiled: string): SearchGroup[] {
  if (query.trim() === "") {
    return [];
  }
  const projects = new Map(sources.projects.map((project) => [project.id, project]));
  const services = sources.services
    .filter((service) => matchesName(service.name, query))
    .map((service) => {
      const where = [placeOf(service, projects.get(service.project_id), unfiled)];
      if (sources.showMachine) {
        where.push(service.machine_name);
      }
      return { key: service.id, name: service.name, where: where.join(" · "), to: servicePath(service.id) };
    });
  const shownProjects = sources.shownProjects
    .filter((project) => matchesName(project.name, query))
    .map((project) => ({ key: project.id, name: project.name, where: "", to: projectTarget(project) }));
  const machines = sources.machines
    .filter((machine) => matchesName(machine.name, query))
    .map((machine) => ({ key: machine.id, name: machine.name, where: "", to: `/machines/${encodeURIComponent(machine.id)}` }));
  const groups: SearchGroup[] = [
    { kind: "services", hits: services.slice(0, hitsPerGroup) },
    { kind: "projects", hits: shownProjects.slice(0, hitsPerGroup) },
    { kind: "machines", hits: machines.slice(0, hitsPerGroup) },
  ];
  return groups.filter((group) => group.hits.length > 0);
}

// Où un service est rangé : son projet, et son environnement si le projet en
// a plusieurs ; « non rangé » sinon.
function placeOf(service: DeclaredService, project: Project | undefined, unfiled: string): string {
  if (project === undefined) {
    return unfiled;
  }
  const environment = project.environments.find((candidate) => candidate.id === service.environment_id);
  return showsEnvironments(project) && environment !== undefined ? `${project.name} › ${environment.name}` : project.name;
}

// La recherche à plat, pour tous les services de ce nom.
export function flatSearchPath(query: string): string {
  return `/services?q=${encodeURIComponent(query.trim())}`;
}
