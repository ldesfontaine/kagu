import { useResource, type Resource } from "../hooks/useResource";

// La liste « à traiter » (R-G1-11) : le serveur la range en groupes par genre,
// l'écran l'affiche telle quelle, sans la trier, la regrouper, la filtrer ni
// la compléter. C'est la même
// qu'un agent IA lira par son jeton. Elle se relit sur les demandes, les
// machines et les alertes (topicsOf).

// Les genres de l'étape 5, puis ceux de l'état d'un service (étape 6) ; les
// étapes suivantes en ajoutent. address_bad : une adresse au verdict rouge ;
// address_unmigrated : un service dont la public_url n'a pas d'adresse ;
// address_on_interface : une adresse sur l'hôte de l'interface.
export type AttentionKind =
  | "request_pending"
  | "machine_offline"
  | "alert_open"
  | "deploy_failed"
  | "rolled_back"
  | "awaiting_decision"
  | "stopped_by_error"
  | "variable_missing"
  | "address_bad"
  | "address_unmigrated"
  | "address_on_interface";

export interface AttentionLine {
  kind: AttentionKind;
  // Ce que la ligne désigne : « verb_request », « machine », « address »,
  // « service », ou le type de l'objet d'une alerte (« probe »…).
  object: { type: string; id: string; name: string };
  since: string;
  // L'écran où se fait le geste.
  screen: string;
  // Le genre de l'alerte d'une ligne alert_open (« probe_password_removed ») :
  // son titre est alert.kind_<genre>. Absent des autres genres.
  alert_kind?: string;
  // L'adresse du dossier de diagnostic de l'objet (G1) ; absente des genres
  // dont l'objet n'en a pas encore (aujourd'hui, seule machine_offline).
  diagnosis?: string;
}

// Les lignes d'un genre ; un genre sans ligne n'a pas de groupe.
export interface AttentionGroup {
  kind: AttentionKind;
  lines: AttentionLine[];
}

export interface AttentionResponse {
  groups: AttentionGroup[];
}

export function useAttention(): Resource<AttentionResponse> {
  return useResource<AttentionResponse>("/api/attention");
}
