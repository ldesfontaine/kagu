import { useCounts } from "../api/counts";
import { showsMachine } from "../lib/hierarchy";

// Une machine se nomme-t-elle à l'écran ? Le compte est celui du serveur
// (/api/counts) ; tant qu'il n'est pas lu, on se tait plutôt que d'inventer.
export function useShowsMachine(): boolean {
  return showsMachine(useCounts().data?.machines.total ?? 0);
}
