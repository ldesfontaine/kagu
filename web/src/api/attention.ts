import { useResource, type Resource } from "../hooks/useResource";

// La liste « à traiter » (R-G1-11) : le serveur la range, l'écran l'affiche
// telle quelle, sans la trier, la filtrer ni la compléter. C'est la même
// qu'un agent IA lira par son jeton. Elle se relit sur les demandes, les
// machines et les alertes (topicsOf).

// Les genres de l'étape 5 ; les étapes suivantes en ajoutent.
export type AttentionKind = "request_pending" | "machine_offline" | "alert_open";

export interface AttentionLine {
  kind: AttentionKind;
  // Ce que la ligne désigne : « verb_request », « machine », ou le type de
  // l'objet d'une alerte (« probe »…).
  object: { type: string; id: string; name: string };
  since: string;
  // L'écran où se fait le geste.
  screen: string;
}

export interface AttentionResponse {
  lines: AttentionLine[];
}

export function useAttention(): Resource<AttentionResponse> {
  return useResource<AttentionResponse>("/api/attention");
}
