import { useState } from "react";

import { failureOf, type ApiError } from "../api/client";
import { fetchProposal, ignoreObservation, saveDeclaredService, unignoreObservation, type IgnoreKey } from "../api/directory";
import { useRefresh } from "../api/refresh";
import { acceptanceOf, asksLocalRegistry } from "../lib/directory";
import { useAction } from "./useAction";
import { useLocalRegistryQuestions, type LocalRegistryQuestions } from "./useLocalRegistryQuestions";

// Une proposition à accepter : son conteneur, et le nom que l'écran lui donne.
export interface AcceptTarget {
  containerID: string;
  name: string;
}

// Ce que « Tout accepter » a fait : il n'y a pas de route groupée, chaque
// acceptation passe ou est refusée seule, l'écran dit lesquelles. Un refus
// faute d'accord sur le registre local n'est pas dans refused : il attend sa
// question.
export interface AcceptAllResult {
  total: number;
  accepted: number;
  refused: { name: string; error: ApiError }[];
}

// Accepte les propositions une à une, dans l'ordre : aucune ne s'arrête sur
// le refus d'une autre.
export async function acceptEach(targets: AcceptTarget[], acceptOne: (target: AcceptTarget) => Promise<unknown>): Promise<AcceptAllResult> {
  let accepted = 0;
  const refused: AcceptAllResult["refused"] = [];
  for (const target of targets) {
    try {
      await acceptOne(target);
      accepted += 1;
    } catch (failure) {
      const error = failureOf(failure);
      if (!asksLocalRegistry(error)) {
        refused.push({ name: target.name, error });
      }
    }
  }
  return { total: targets.length, accepted, refused };
}

// Accepte une proposition : la relit à l'instant d'écrire et l'envoie par
// send, qui garde le corps pour la question du registre local s'il est
// refusé faute d'accord.
export async function acceptProposal(target: AcceptTarget, send: LocalRegistryQuestions["send"]): Promise<unknown> {
  const body = acceptanceOf(await fetchProposal(target.containerID));
  return send(target.name, body, (sent) => saveDeclaredService(undefined, sent));
}

// Les gestes d'une proposition, pour la liste de Services comme pour la
// fiche d'un conteneur : accepter, ignorer, ne plus ignorer. Accepter relit la
// proposition à l'instant d'écrire puis l'envoie par le chemin unique de la
// déclaration ; si elle a changé entre-temps (ignorée ou déclarée ailleurs),
// le serveur refuse, l'erreur s'affiche et la liste se relit. Une image d'un
// registre local pose la question, comme dans l'assistant ; « Confirmer »
// renvoie le corps déjà envoyé, sans relire la proposition.
export function useProposalActions() {
  const { refresh } = useRefresh();
  const action = useAction();
  // Relire après un refus aussi : c'est le cas où la liste était périmée.
  const options = { onSettled: () => refresh("directory") };
  const [all, setAll] = useState<AcceptAllResult | null>(null);
  const question = useLocalRegistryQuestions((body, settled) =>
    action.run(() => saveDeclaredService(undefined, body), {
      onSettled: () => {
        refresh("directory");
        settled();
      },
    }),
  );
  const acceptOne = (target: AcceptTarget) => acceptProposal(target, question.send);
  return {
    accept: (target: AcceptTarget) => {
      question.clear();
      action.run(() => acceptOne(target), options);
    },
    acceptAll: (targets: AcceptTarget[]) => {
      setAll(null);
      question.clear();
      action.run(() => acceptEach(targets, acceptOne), { ...options, onDone: setAll });
    },
    all,
    question,
    ignore: (key: IgnoreKey) => action.run(() => ignoreObservation(key), options),
    stopIgnoring: (key: IgnoreKey) => action.run(() => unignoreObservation(key), options),
    busy: action.busy,
    error: action.error,
  };
}
