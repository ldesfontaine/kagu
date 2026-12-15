import { useResource, type Resource } from "../hooks/useResource";

// La table des gestes (R-G2-5) : le registre d'A4 tel que le serveur le rend,
// à chaque lecture. Le front n'en tient aucune liste. Chemin sans sujet du
// direct : relu à l'ouverture de la page.

export interface Gesture {
  id: string;
  // Le libellé, dans la langue du serveur.
  label: string;
  // Ce que le geste vise (machine, service…) ; vide s'il n'en vise aucun.
  object: string;
  // 0 lire, 1 agir, 2 agir à confirmer, 3 interface seulement, 4 root.
  level: number;
  // Un jeton peut le porter.
  token: boolean;
  // Le verbe des niveaux 1 et 2 ; vide sinon.
  verb: string;
  // La route lisible par jeton du niveau 0 ; null sinon.
  route: { method: string; path: string } | null;
  // Le droit de la machine qu'il demande ; vide s'il n'en demande aucun.
  right: string;
  // Pourquoi un geste fermé aux jetons l'est (niveaux 3 et 4) : la clé et sa phrase.
  reason: string;
  reason_text: string;
}

export interface GesturesResponse {
  gestures: Gesture[];
}

export function useGestures(): Resource<GesturesResponse> {
  return useResource<GesturesResponse>("/api/gestures");
}
