import { Outlet, useSearchParams } from "react-router";

import { useContainers } from "../api/containers";
import { useFilteredServices, useGaps, useProjects, useShownProjects, type ServicesFilter } from "../api/directory";
import { useMachines } from "../api/machines";
import { ActionButton } from "../components/ActionButton";
import { Card, Empty, EmptyCard } from "../components/Card";
import { DeclaredServiceTable } from "../components/DeclaredServiceTable";
import { Checkbox, Input } from "../components/Field";
import { Failure } from "../components/Failure";
import { MachineSelect } from "../components/MachineSelect";
import { PageHead } from "../components/PageHead";
import { Select } from "../components/Select";
import { useShowsMachine } from "../hooks/useShowsMachine";
import { useT } from "../i18n/context";
import { containersByService } from "../lib/containers";
import { directorySubtitle } from "../lib/directory";
import { gapsByService } from "../lib/gaps";
import { newServicePath, showsEnvironments } from "../lib/hierarchy";
import { matchesName } from "../lib/search";
import { Proposals } from "./services/Proposals";

// Les filtres de la recherche à plat, dans l'adresse : la recherche de la
// barre, la tuile des non rangés et un lien gardé y mènent.
const queryParam = "q";
const projectParam = "projet";
const environmentParam = "environnement";
const machineParam = "machine";
const unplacedParam = "non-range";

// La recherche à plat (06 §1.1) : « Services » n'est plus une entrée de la
// barre, la liste de tous les services déclarés devient celle-ci. Par nom,
// avec les filtres projet, environnement (quand le projet en a plusieurs),
// machine (à partir de la deuxième) et « non rangé » ; le filtre « non
// géré » attend le mode de D1 (T06-04). Le serveur filtre, l'écran ne garde
// que les noms. Ce qui tourne sans être déclaré passe en tête, en
// propositions, et, déplié sous chaque service, ce qui le porte.
export function Services() {
  const t = useT();
  const [params, setParams] = useSearchParams();
  const query = params.get(queryParam) ?? "";
  const filter: ServicesFilter = {
    machineID: params.get(machineParam) ?? "",
    projectID: params.get(projectParam) ?? "",
    environmentID: params.get(environmentParam) ?? "",
    unplaced: params.get(unplacedParam) === "1",
  };
  const services = useFilteredServices(filter);
  const shownProjects = useShownProjects();
  const projects = useProjects();
  const machines = useMachines();
  const showMachine = useShowsMachine();
  const gaps = useGaps({ machineID: filter.machineID, projectID: filter.projectID });
  const containers = useContainers();
  const shown = (services.data?.services ?? []).filter((service) => matchesName(service.name, query));
  const chosenProject = (projects.data?.projects ?? []).find((project) => project.id === filter.projectID);
  // Changer de projet oublie l'environnement : il était celui d'un autre.
  const change = (key: string, value: string) => {
    const next = new URLSearchParams(params);
    if (value === "") {
      next.delete(key);
    } else {
      next.set(key, value);
    }
    if (key === projectParam) {
      next.delete(environmentParam);
    }
    setParams(next, { replace: true });
  };
  const filtered = query !== "" || filter.projectID !== "" || filter.environmentID !== "" || filter.machineID !== "" || filter.unplaced;
  return (
    <>
      <PageHead
        title={t("nav.services")}
        subtitle={services.data ? directorySubtitle(t, shown.length) : ""}
        actions={
          <ActionButton route="POST /api/directory/services" icon="plus" to={newServicePath}>
            {t("directory.add")}
          </ActionButton>
        }
      />
      {gaps.error && <Failure error={gaps.error} />}
      {/* Un projet ne regroupe que du déclaré : il n'a pas de propositions à dire. */}
      {gaps.data && filter.projectID === "" && <Proposals groups={gaps.data.undeclared} />}
      {services.error && <Failure error={services.error} />}
      {containers.error && <Failure error={containers.error} />}
      {services.data && !filtered && shown.length === 0 && <EmptyCard icon="box" title={t("directory.empty_title")} text={t("directory.empty_text")} />}
      {services.data && (filtered || shown.length > 0) && (
        <Card className="scroll-x">
          <div className="table-bar">
            <span className="cluster">
              <Input type="search" aria-label={t("nav.search")} placeholder={t("search.placeholder_services")} value={query} onChange={(event) => change(queryParam, event.target.value)} />
              <Select
                aria-label={t("directory.col_projects")}
                value={filter.projectID}
                options={[{ value: "", label: t("directory.all_projects") }, ...(shownProjects.data?.projects ?? []).map((project) => ({ value: project.id, label: project.name }))]}
                onChange={(value) => change(projectParam, value)}
              />
              {chosenProject !== undefined && showsEnvironments(chosenProject) && (
                <Select
                  aria-label={t("project.environment_label")}
                  value={filter.environmentID}
                  options={[{ value: "", label: t("search.all_environments") }, ...chosenProject.environments.map((environment) => ({ value: environment.id, label: environment.name }))]}
                  onChange={(value) => change(environmentParam, value)}
                />
              )}
              {showMachine && (
                <MachineSelect
                  icon="server"
                  aria-label={t("directory.col_machine")}
                  machines={machines.data?.machines ?? []}
                  value={filter.machineID}
                  onChange={(value) => change(machineParam, value)}
                  noneLabel={t("services.all_machines")}
                />
              )}
              <Checkbox label={t("search.unplaced")} checked={filter.unplaced} onChange={(checked) => change(unplacedParam, checked ? "1" : "")} />
            </span>
          </div>
          {shown.length > 0 ? (
            <DeclaredServiceTable services={shown} projects={projects.data?.projects ?? []} gaps={gapsByService(gaps.data)} containers={containersByService(containers.data?.containers ?? [])} />
          ) : (
            <Empty text={t("directory.empty_filtered")} />
          )}
        </Card>
      )}
      {/* La fenêtre de l'adresse : déclarer un service. */}
      <Outlet />
    </>
  );
}
