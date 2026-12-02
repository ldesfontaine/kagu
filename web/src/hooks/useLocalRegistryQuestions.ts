import { useRef, useState } from "react";

import { failureOf } from "../api/client";
import type { ServiceRequest } from "../api/directory";
import { asksLocalRegistry, withLocalRegistry } from "../lib/directory";

// Un envoi refusé faute d'accord sur le registre local (R-D1-16) : le corps
// tel qu'il est parti, et le nom que l'écran lui donne (vide dans l'assistant,
// qui n'en déclare qu'un).
export interface LocalRegistryQuestion {
  key: number;
  name: string;
  body: ServiceRequest;
}

// Envoie le corps ; refusé faute d'accord, il est remis à onRefused, puis
// l'erreur suit son cours : l'écran l'affiche, « Tout accepter » la trie.
export async function sendAsking<Result>(body: ServiceRequest, save: (body: ServiceRequest) => Promise<Result>, onRefused: (body: ServiceRequest) => void): Promise<Result> {
  try {
    return await save(body);
  } catch (failure) {
    if (asksLocalRegistry(failureOf(failure))) {
      onRefused(body);
    }
    throw failure;
  }
}

// La réponse à une question. « Confirmer » renvoie le même corps, avec
// l'accord, sans rien relire ; la question se retire quand le renvoi est
// fini : la suivante ne s'ouvre pas pendant une écriture. « Annuler » la
// retire, rien n'est écrit.
export function answerQuestion(
  question: LocalRegistryQuestion,
  confirmed: boolean,
  resend: (body: ServiceRequest, settled: () => void) => void,
  remove: (question: LocalRegistryQuestion) => void,
): void {
  if (!confirmed) {
    remove(question);
    return;
  }
  resend(withLocalRegistry(question.body), () => remove(question));
}

export type LocalRegistryQuestions = ReturnType<typeof useLocalRegistryQuestions>;

// Les questions du registre local d'un écran : une à la fois, dans l'ordre
// des refus. resend est l'écriture de l'écran (sa relecture, sa navigation) ;
// elle appelle settled une fois finie, réussie ou non.
export function useLocalRegistryQuestions(resend: (body: ServiceRequest, settled: () => void) => void) {
  const [queue, setQueue] = useState<LocalRegistryQuestion[]>([]);
  const lastKey = useRef(0);
  const current = queue[0] ?? null;
  const remove = (question: LocalRegistryQuestion) => setQueue((questions) => questions.filter((item) => item.key !== question.key));
  const ask = (name: string, body: ServiceRequest) => {
    lastKey.current += 1;
    const key = lastKey.current;
    setQueue((questions) => [...questions, { key, name, body }]);
  };
  return {
    current,
    // Un geste nouveau : les questions d'un geste passé n'ont plus d'objet.
    clear: () => setQueue([]),
    send: <Result>(name: string, body: ServiceRequest, save: (body: ServiceRequest) => Promise<Result>) => sendAsking(body, save, (refused) => ask(name, refused)),
    confirm: () => {
      if (current !== null) {
        answerQuestion(current, true, resend, remove);
      }
    },
    cancel: () => {
      if (current !== null) {
        answerQuestion(current, false, resend, remove);
      }
    },
  };
}
