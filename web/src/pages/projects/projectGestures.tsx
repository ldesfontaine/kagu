import { useState, type ReactNode } from "react";

import { deleteProject, fetchProjectDeletePlan, type Project } from "../../api/directory";
import { DeletePlanDialog } from "../../components/DeletePlanDialog";
import type { MenuAction } from "../../components/MoreMenu";
import { useT, type Translate } from "../../i18n/context";
import { projectsPath } from "../../lib/hierarchy";
import { publicAddressOf } from "../../lib/projects";
import { publicPagePath } from "../../lib/status";

// Les gestes d'un projet (06 §4.5) : le modifier, ouvrir sa page publique,
// le retirer. Ils vont au menu de sa tuile et de sa page ; quand sa page
// n'existe pas, au menu de la fiche de son seul service (R-C1-10).
export function useProjectGestures(project: Project): { actions: MenuAction[]; dialog: ReactNode } {
  const t = useT();
  const [removing, setRemoving] = useState(false);
  const actions: MenuAction[] = [{ label: t("project.edit_title"), to: `${projectsPath}/${encodeURIComponent(project.id)}/modifier` }];
  if (project.publication !== null) {
    actions.push({ label: t("project.status_page"), to: publicPagePath(project.id) });
  }
  actions.push({ label: t("project.delete"), danger: true, onSelect: () => setRemoving(true) });
  const dialog = removing && (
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
  return { actions, dialog };
}

// Ce que la suppression coûte, dit avant de la faire : les services quittent
// le projet, ils restent dans l'annuaire ; sa page publique part avec lui.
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
