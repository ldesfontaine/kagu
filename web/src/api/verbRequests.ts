import { useResource, type Resource } from "../hooks/useResource";
import type { ModelAdds } from "./catalog";
import { api } from "./client";
import { route } from "./routes";

// Les demandes de verbe à confirmation : un jeton d'API a demandé un geste qui
// ne se défait pas (supprimer une machine). Rien n'est fait tant que
// l'opérateur n'a pas confirmé. Elles se relisent sur leur sujet du direct.

export interface VerbRequest {
  id: string;
  // L'identifiant du verbe du registre, « machine.delete ».
  verb: string;
  // L'objet visé, avec son nom à l'instant de la demande.
  object: { id: string; name: string };
  token_name: string;
  // Pour qui le jeton dit appeler ; vide si mcp-maison ne l'a pas dit.
  on_behalf_of: string;
  // Le verbe efface quelque chose (retirer, supprimer) : le serveur le dit, la
  // demande a sa couleur.
  erases: boolean;
  // Les champs que le jeton a envoyés, tels que la confirmation les rejouera
  // (machine.delete : keep_history).
  body: Record<string, unknown>;
  // Les champs du corps que le registre déclare, dans sa langue et son ordre ;
  // vide pour un verbe que le registre ne connaît plus (le corps brut se montre).
  fields: { name: string; label: string; value: string }[];
  // Pour service.declare, ce que la confirmation changerait, classé par le
  // serveur ; null pour un autre verbe, ou un corps qui ne se lit pas.
  declaration: Declaration | null;
  // Pour catalog.install, « Ce que ça ajoute » du modèle demandé, calculé à
  // la lecture ; null sinon, ou si le modèle n'existe plus.
  adds: ModelAdds | null;
  created_at: string;
  expires_at: string;
}

// Ce qu'une déclaration demandée change, contre celle en base : redefines
// change ce que le service exécute (l'écran le montre en tête, en rouge),
// safe est le reste.
export interface Declaration {
  redefines: DeclarationField[];
  safe: DeclarationField[];
  files: DeclarationFile[];
}

// Un fichier que la demande ajoute, change ou retire, avec ses deux contenus
// entiers (texte brut, venu du jeton ; vide du côté qui n'existe pas) et les
// noms de secrets qu'il cite. La différence ligne à ligne se calcule ici.
export interface DeclarationFile {
  unit: string;
  name: string;
  path: string;
  change: "added" | "changed" | "removed";
  before: string;
  after: string;
  refs: string[];
}

// Un champ, nommé comme dans le corps (« units[web].image »), et ses deux
// valeurs, vides quand il n'existe que d'un côté.
export interface DeclarationField {
  field: string;
  before: string;
  after: string;
  // Les octets que la borne du serveur a cachés de chaque valeur ; absents
  // quand rien n'est coupé.
  before_cut?: number;
  after_cut?: number;
}

export interface VerbRequestsResponse {
  requests: VerbRequest[];
}

export function useVerbRequests(): Resource<VerbRequestsResponse> {
  return useResource<VerbRequestsResponse>("/api/verb-requests");
}

// Confirmer rejoue le geste : la réponse est celle de la route du geste (un
// refus 409 porte son plan).
export async function confirmVerbRequest(id: string): Promise<void> {
  return api.send(route("POST /api/verb-requests/{id}/actions/confirm", { id }));
}

export async function rejectVerbRequest(id: string): Promise<void> {
  return api.send(route("POST /api/verb-requests/{id}/actions/reject", { id }));
}
