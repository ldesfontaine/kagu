import { useResource, type Resource } from "../hooks/useResource";

// « Premiers pas » (06 §4.3) : le serveur dit les lignes, si chacune est
// faite et où se fait son geste ; l'écran les affiche telles quelles. La
// liste est vide quand tout est fait. Elle se relit sur les machines, les
// sauvegardes, les ordres et l'annuaire (topicsOf).

// « Donner un domaine de base » s'ajoutera avec le domaine de base (D5).
type FirstStep = "followed" | "backup" | "deploy" | "totp";

export interface FirstStepLine {
  step: FirstStep;
  done: boolean;
  screen: string;
}

export interface FirstStepsResponse {
  steps: FirstStepLine[];
}

export function useFirstSteps(): Resource<FirstStepsResponse> {
  return useResource<FirstStepsResponse>("/api/first-steps");
}
