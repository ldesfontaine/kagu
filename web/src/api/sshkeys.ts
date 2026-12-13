import { useResource, type Resource } from "../hooks/useResource";
import { api, segment } from "./client";
import { route } from "./routes";

// Les clés SSH autorisées que les agents relèvent, en lecture seule. Sujet du
// direct : « machines », que topicsOf devine du chemin.

export type SSHState = "read" | "none" | "denied" | "unsafe" | "too_large";

// Une clé : jamais le contenu du fichier, seulement son empreinte, son type,
// un commentaire borné et les noms d'options reconnus.
export interface SSHKey {
  file: string;
  fingerprint: string;
  type: string;
  bits: number;
  comment: string;
  options: string[];
  // L'empreinte est dans la liste des clés reconnues, sur toutes les machines
  // (R-E2-4) : le serveur le dit, l'écran ne le recalcule pas.
  recognized: boolean;
}

export interface SSHAccount {
  name: string;
  uid: number;
  state: SSHState;
  // Les clés au-delà de la borne n'ont pas été gardées.
  truncated: boolean;
  // Les lignes écartées (invalides, type inconnu).
  ignored: number;
  keys: SSHKey[];
}

// Le relevé d'une machine. reported_at est null tant que l'agent n'a rien dit.
export interface SSHReport {
  machine_id: string;
  machine_name: string;
  reported_at: string | null;
  truncated: boolean;
  accounts: SSHAccount[];
}

export interface SSHMatrixResponse {
  machines: SSHReport[];
}

export function useMachineSSHKeys(machineID: string): Resource<SSHReport> {
  return useResource<SSHReport>(() => `/api/machines/${segment(machineID)}/ssh-keys`);
}

export function useSSHKeyMatrix(): Resource<SSHMatrixResponse> {
  return useResource<SSHMatrixResponse>("/api/ssh-keys");
}

// « Reconnaître » : l'empreinte est reconnue sur toutes les machines, sous ce nom.
export async function recogniseKey(fingerprint: string, label: string): Promise<void> {
  return api.send(route("PUT /api/ssh-keys/known/{fingerprint}", { fingerprint }), { label });
}

// « Ne plus reconnaître » : la clé est de nouveau signalée.
export async function forgetKey(fingerprint: string): Promise<void> {
  return api.send(route("DELETE /api/ssh-keys/known/{fingerprint}", { fingerprint }));
}
