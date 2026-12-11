import { useState, type ReactNode } from "react";

import { deleteEnvironment, fetchEnvironmentDeletePlan, type Environment } from "../../api/directory";
import { DeletePlanDialog } from "../../components/DeletePlanDialog";
import type { MenuAction } from "../../components/MoreMenu";
import { useT } from "../../i18n/context";

// Le geste de l'environnement choisi sur la page du projet : le retirer, avec
// son plan. Le principal n'en a pas : le serveur le refuse (R-C1-1), l'écran
// ne le propose pas.
export function useEnvironmentGestures(environment: Environment | undefined, onRemoved: () => void): { actions: MenuAction[]; dialog: ReactNode } {
  const t = useT();
  const [removing, setRemoving] = useState(false);
  if (environment === undefined || environment.main) {
    return { actions: [], dialog: null };
  }
  const close = () => setRemoving(false);
  const dialog = removing && (
    <DeletePlanDialog
      question={t("project.environment_delete_confirm", environment.name)}
      confirmLabel={t("environment.delete")}
      loadPlan={() => fetchEnvironmentDeletePlan(environment.id)}
      perform={() => deleteEnvironment(environment.id)}
      topic="all"
      onDone={() => {
        close();
        onRemoved();
      }}
      onClose={close}
    />
  );
  return { actions: [{ label: t("environment.delete"), danger: true, onSelect: () => setRemoving(true) }], dialog };
}
