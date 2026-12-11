import { useState, type ReactNode } from "react";

import { deleteProject, fetchProjectDeletePlan, type Project } from "../../api/directory";
import { DeletePlanDialog } from "../../components/DeletePlanDialog";
import type { MenuAction } from "../../components/MoreMenu";
import { useT, type Translate } from "../../i18n/context";
import { projectsPath } from "../../lib/hierarchy";
import { publicAddressOf } from "../../lib/projects";
import { publicPagePath } from "../../lib/status";
import { NewEnvironment } from "./NewEnvironment";

// Les gestes d'un projet (06 §4.5) : le modifier, y ajouter un environnement,
// ouvrir sa page publique, le retirer. Ils vont au menu de sa tuile et de sa page ; quand sa page
// n'existe pas, au menu de la fiche de son seul service (R-C1-10).
export function useProjectGestures(project: Project): { actions: MenuAction[]; dialog: ReactNode } {
  const t = useT();
  const [removing, setRemoving] = useState(false);
  const [adding, setAdding] = useState(false);
  const actions: MenuAction[] = [
    { label: t("project.edit_title"), to: `${projectsPath}/${encodeURIComponent(project.id)}/modifier` },
    { label: t("project.environment_add"), onSelect: () => setAdding(true) },
  ];
  if (project.publication !== null) {
    actions.push({ label: t("project.status_page"), to: publicPagePath(project.id) });
  }
  actions.push({ label: t("project.delete"), danger: true, onSelect: () => setRemoving(true) });
  const adder = adding && <NewEnvironment projectID={project.id} onClose={() => setAdding(false)} />;
  const remover = removing && (
    <DeletePlanDialog
      question={deleteConfirm(t, project)}
      confirmLabel={t("project.delete")}
      loadPlan={() => fetchProjectDeletePlan(project.id)}
      perform={() => deleteProject(project.id)}
      topic="all"
      onDone={() => setRemoving(false)}
      onClose={() => setRemoving(false)}
    />
  );
  return {
    actions,
    dialog: (
      <>
        {adder}
        {remover}
      </>
    ),
  };
}

// Ce que le retrait coûte, dit avant de le faire : les services quittent le
// projet et redeviennent non rangés ; sa page publique part avec lui.
function deleteConfirm(t: Translate, project: Project): string {
  if (project.publication !== null) {
    return t("project.delete_confirm_published", project.name, publicAddressOf(project.publication.slug));
  }
  switch (project.service_ids.length) {
    case 0:
      return t("project.delete_confirm_none", project.name);
    case 1:
      return t("project.delete_confirm_one", project.name);
    default:
      return t("project.delete_confirm", project.service_ids.length, project.name);
  }
}
