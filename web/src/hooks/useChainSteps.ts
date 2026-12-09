import { useEffect } from "react";

import type { RestorationSteps } from "../api/backups";
import { useResource } from "./useResource";

// Les étapes cochées d'une chaîne de gestes (une restauration en place, un
// retour aux données d'avant), relues tant que le serveur ne la dit pas finie :
// un maillon fait ne pousse pas toujours un signal de plus. null avant la
// première lecture.
export function useChainSteps(path: string): RestorationSteps | null {
  const steps = useResource<RestorationSteps>(() => path);
  const finished = steps.data?.finished ?? false;
  const { reload } = steps;
  useEffect(() => {
    if (finished) {
      return;
    }
    const timer = setInterval(reload, 2000);
    return () => clearInterval(timer);
  }, [finished, reload]);
  return steps.data;
}
