import { useDeclaredServices, useProjects, useShownProjects } from "../api/directory";
import { useMachines } from "../api/machines";
import { useT } from "../i18n/context";
import { searchGroups, type SearchGroup } from "../lib/search";
import { useShowsMachine } from "./useShowsMachine";

// Les résultats de la recherche de la barre. Rien ne se lit tant que rien
// n'est tapé ; null tant que les listes ne sont pas toutes lues.
export function useSearchGroups(query: string): SearchGroup[] | null {
  const t = useT();
  const wanted = query.trim() !== "";
  const services = useDeclaredServices(wanted);
  const projects = useProjects(wanted);
  const shown = useShownProjects(wanted);
  const machines = useMachines(wanted);
  const showMachine = useShowsMachine();
  if (!wanted) {
    return [];
  }
  if (services.data === null || projects.data === null || shown.data === null || machines.data === null) {
    return null;
  }
  return searchGroups(
    query,
    {
      services: services.data.services,
      projects: projects.data.projects,
      shownProjects: shown.data.projects,
      machines: machines.data.machines,
      showMachine,
    },
    t("project.unfiled_word"),
  );
}
