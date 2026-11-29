import { useState } from "react";
import { Outlet } from "react-router";

import { moveService, useDeclaredServices, usePlacementChoices, useShownProjects, type DeclaredService, type PlacementChoice, type ShownProject } from "../api/directory";
import { ActionButton } from "../components/ActionButton";
import { Button } from "../components/Button";
import { Card, CardBody, CardHeader } from "../components/Card";
import { Choice } from "../components/Choice";
import { Failure } from "../components/Failure";
import { PageHead } from "../components/PageHead";
import { SectionHead } from "../components/SectionHead";
import { Tile, TileGrid } from "../components/Tile";
import { useAction } from "../hooks/useAction";
import { useShowsMachine } from "../hooks/useShowsMachine";
import { useT } from "../i18n/context";
import { counted } from "../lib/counted";
import { projectTarget, projectsPath, showsEnvironments, unfiledPath } from "../lib/hierarchy";
import { placementDestination, validatePlacements } from "../lib/projects";
import { useProjectGestures } from "./projects/projectGestures";

// Projets, la première des deux portes (06 §4.4) : une tuile par projet,
// la tuile des non rangés en tête (R-OBJ-3), ceux du socle en dernier. Le
// serveur dit ce qui se montre (« socle » qui ne contient que le proxy n'y
// est pas). La liste reste avec un seul projet, et vide : c'est par elle
// qu'on ajoute (R-OBJ-10).
export function Projects() {
  const t = useT();
  const shown = useShownProjects();
  const services = useDeclaredServices();
  const byID = new Map((services.data?.services ?? []).map((service) => [service.id, service]));
  const all = shown.data?.projects ?? [];
  const ordinary = all.filter((project) => !project.base);
  const base = all.filter((project) => project.base);
  return (
    <>
      <PageHead
        title={t("nav.projects")}
        subtitle={t("project.intro")}
        actions={
          <ActionButton route="POST /api/directory/services" icon="plus" to="/services/annuaire/nouveau">
            {t("project.new_service")}
          </ActionButton>
        }
      />
      <PlacementChoices />
      {shown.error && <Failure error={shown.error} />}
      {shown.data && (
        <TileGrid
          add={{
            action: (
              <ActionButton route="POST /api/directory/projects" icon="plus" to={`${projectsPath}/nouveau`}>
                {t("project.add")}
              </ActionButton>
            ),
            text: all.length === 0 ? t("project.empty") : t("project.add_tile_text"),
          }}
        >
          {shown.data.unfiled > 0 && <Tile to={unfiledPath} icon="archive" name={counted(t, "project.unfiled", shown.data.unfiled)} line={t("project.unfiled_line")} attention />}
          {ordinary.map((project) => (
            <ProjectTile key={project.id} project={project} services={byID} />
          ))}
        </TileGrid>
      )}
      {base.length > 0 && (
        <section aria-labelledby="projects-base">
          <SectionHead id="projects-base" title={t("project.base_title")} text={t("project.base_text")} />
          <TileGrid>
            {base.map((project) => (
              <ProjectTile key={project.id} project={project} services={byID} />
            ))}
          </TileGrid>
        </section>
      )}
      {/* Les fenêtres de l'adresse : créer ou modifier un projet. */}
      <Outlet />
    </>
  );
}

// Une tuile de projet : ses services en une ligne, le nombre de services et,
// s'il en a plusieurs, d'environnements. Elle ouvre sa page, ou son seul
// service.
function ProjectTile({ project, services }: { project: ShownProject; services: ReadonlyMap<string, DeclaredService> }) {
  const t = useT();
  const gestures = useProjectGestures(project);
  const names = [...new Set(project.service_ids.flatMap((id) => services.get(id)?.name ?? []))];
  return (
    <>
      <Tile
        to={projectTarget(project)}
        icon="box"
        name={project.name}
        line={names.length > 0 ? names.join(", ") : project.title}
        actions={gestures.actions}
        foot={
          <>
            <span>{project.service_ids.length === 0 ? t("machines.tile_no_service") : counted(t, "machines.tile_services", project.service_ids.length)}</span>
            {showsEnvironments(project) && <span>{counted(t, "project.tile_environments", project.environments.length)}</span>}
          </>
        }
      />
      {gestures.dialog}
    </>
  );
}

// Le bandeau d'après la mise à jour : les services qui étaient dans plusieurs
// projets, chacun avec ses anciens projets et le proposé coché. « Valider »
// range un service dans le projet coché, « Tout valider » les range tous ; le
// bandeau part avec le dernier choix fait.
function PlacementChoices() {
  const t = useT();
  const choices = usePlacementChoices();
  const action = useAction();
  const [picked, setPicked] = useState<Record<string, string>>({});
  const all = choices.data?.choices ?? [];
  if (all.length === 0) {
    return null;
  }
  const validateAll = (
    <Button small variant="primary" icon="check" disabled={action.busy} onClick={() => action.run(() => validatePlacements(all, picked, moveService), { topic: "directory" })}>
      {t("placement.validate_all")}
    </Button>
  );
  return (
    <Card>
      <CardHeader title={all.length === 1 ? t("placement.title_one") : t("placement.title", all.length)} aside={validateAll} />
      <CardBody gap={8}>
        <Failure error={action.error} />
        {all.map((choice) => (
          <PlacementRow
            key={choice.service_id}
            choice={choice}
            picked={picked[choice.service_id] ?? choice.proposed_project}
            onPick={(name) => setPicked({ ...picked, [choice.service_id]: name })}
          />
        ))}
      </CardBody>
    </Card>
  );
}

function PlacementRow({ choice, picked, onPick }: { choice: PlacementChoice; picked: string; onPick: (name: string) => void }) {
  const t = useT();
  const action = useAction();
  const showMachine = useShowsMachine();
  const option = choice.options.find((candidate) => candidate.project_name === picked) ?? choice.options[0];
  return (
    <div className="cluster">
      <span className="stack gap-8">
        <b>
          {choice.service_name}
          {showMachine && <span className="secondary"> · {choice.machine_name}</span>}
        </b>
        <span className="secondary">{t("placement.former_projects", choice.former_projects.join(", "))}</span>
        {choice.former_name !== "" && <span className="secondary">{t("placement.renamed", choice.service_name, choice.former_name)}</span>}
        <Failure error={action.error} />
      </span>
      <Choice
        label={t("placement.choose", choice.service_name)}
        name={`placement-${choice.service_id}`}
        choices={choice.options.map((candidate) => candidate.project_name)}
        value={picked}
        text={(name) => name}
        onChange={onPick}
      />
      <Button
        small
        disabled={action.busy || option === undefined}
        onClick={() => option !== undefined && action.run(() => moveService(choice.service_id, placementDestination(option)), { topic: "directory" })}
      >
        {t("placement.validate")}
      </Button>
    </div>
  );
}
