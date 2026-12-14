import type { DeclaredService, ShownProject } from "../../api/directory";
import { Tile } from "../../components/Tile";
import { useT } from "../../i18n/context";
import { counted } from "../../lib/counted";
import { projectTarget, showsEnvironments } from "../../lib/hierarchy";
import { useProjectGestures } from "./projectGestures";

// Une tuile de projet : ses services en une ligne, le nombre de services et,
// s'il en a plusieurs, d'environnements. Elle ouvre sa page, ou son seul
// service.
export function ProjectTile({ project, services }: { project: ShownProject; services: ReadonlyMap<string, DeclaredService> }) {
  const t = useT();
  const gestures = useProjectGestures(project);
  const warned = project.service_ids.some((id) => services.get(id)?.first_account?.warning === true);
  const names = [...new Set(project.service_ids.flatMap((id) => services.get(id)?.name ?? []))];
  return (
    <>
      <Tile
        to={projectTarget(project)}
        icon="box"
        name={project.name}
        line={names.length > 0 ? names.join(", ") : project.title}
        attention={warned}
        actions={gestures.actions}
        foot={
          <>
            <span>{project.service_ids.length === 0 ? t("machines.tile_no_service") : counted(t, "machines.tile_services", project.service_ids.length)}</span>
            {warned && <span>{t("catalog.first_account_warning")}</span>}
            {showsEnvironments(project) && <span>{counted(t, "project.tile_environments", project.environments.length)}</span>}
          </>
        }
      />
      {gestures.dialog}
    </>
  );
}
