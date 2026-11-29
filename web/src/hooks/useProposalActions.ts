import { useState } from "react";

import { failureOf, type ApiError } from "../api/client";
import { fetchProposal, ignoreObservation, saveDeclaredService, unignoreObservation, type IgnoreKey } from "../api/directory";
import { useRefresh } from "../api/refresh";
import { acceptanceOf } from "../lib/directory";
import { useAction } from "./useAction";

// Une proposition à accepter : son conteneur, et le nom que l'écran lui donne.
export interface AcceptTarget {
  containerID: string;
  name: string;
}

// Ce que « Tout accepter » a fait : il n'y a pas de route groupée, chaque
// acceptation passe ou est refusée seule, l'écran dit lesquelles.
export interface AcceptAllResult {
  total: number;
  refused: { name: string; error: ApiError }[];
}

// Accepte les propositions une à une, dans l'ordre : aucune ne s'arrête sur
// le refus d'une autre.
export async function acceptEach(targets: AcceptTarget[], acceptOne: (containerID: string) => Promise<unknown>): Promise<AcceptAllResult> {
  const refused: AcceptAllResult["refused"] = [];
  for (const target of targets) {
    try {
      await acceptOne(target.containerID);
    } catch (failure) {
      refused.push({ name: target.name, error: failureOf(failure) });
    }
  }
  return { total: targets.length, refused };
}

// Les gestes d'une proposition, pour la liste de Services comme pour la
// fiche d'un conteneur : accepter, ignorer, ne plus ignorer. Accepter relit la
// proposition à l'instant d'écrire puis l'envoie par le chemin unique de la
// déclaration ; si elle a changé entre-temps (ignorée ou déclarée ailleurs),
// le serveur refuse, l'erreur s'affiche et la liste se relit.
export function useProposalActions() {
  const { refresh } = useRefresh();
  const action = useAction();
  // Relire après un refus aussi : c'est le cas où la liste était périmée.
  const options = { onSettled: () => refresh("directory") };
  const [all, setAll] = useState<AcceptAllResult | null>(null);
  const acceptOne = async (containerID: string) => saveDeclaredService(undefined, acceptanceOf(await fetchProposal(containerID)));
  return {
    accept: (containerID: string) => action.run(() => acceptOne(containerID), options),
    acceptAll: (targets: AcceptTarget[]) => {
      setAll(null);
      action.run(() => acceptEach(targets, acceptOne), { ...options, onDone: setAll });
    },
    all,
    ignore: (key: IgnoreKey) => action.run(() => ignoreObservation(key), options),
    stopIgnoring: (key: IgnoreKey) => action.run(() => unignoreObservation(key), options),
    busy: action.busy,
    error: action.error,
  };
}
