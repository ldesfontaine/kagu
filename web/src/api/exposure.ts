import { useResource, type Resource } from "../hooks/useResource";
import { api, segment } from "./client";
import { route } from "./routes";
import type { SSHReport } from "./sshkeys";

// Ce qui écoute sur une machine et les clés qui ouvrent ses comptes ; les
// trois gestes de niveau 3 (R-E2-5) en bas. Sujet du direct : « machines », que topicsOf devine du chemin.

export type PortReach = "loopback" | "any" | "address";

// Par quoi un port est expliqué ; « expected » : marqué attendu par
// l'opérateur ; « unexplained » : rien ne l'explique.
export type ExplanationKind = "service" | "docker" | "product" | "expected" | "unexplained";

// La note n'est remplie que pour « expected » : texte brut.
interface PortExplanation {
  kind: ExplanationKind;
  service_id: string;
  service_name: string;
  note: string;
}

// Un port à l'écoute. Le verdict est toujours « écoute » : Kagu ne voit pas le
// pare-feu. `account` vient d'un fichier de la machine : texte brut.
export interface ListeningPort {
  port: number;
  protocol: "tcp" | "udp";
  reach: PortReach;
  account: string;
  verdict: "listening";
  explained_by: PortExplanation;
  first_seen_at: string;
  seen_count: number;
  collected_at: string;
}

export interface MachineExposure {
  machine_id: string;
  // Faux : le dernier rapport ne portait pas les ports ; `ports` est vide ou
  // celui d'un relevé plus ancien (collected_at).
  ports_observed: boolean;
  ports: ListeningPort[];
  ssh: SSHReport;
}

export function useMachineExposure(machineID: string): Resource<MachineExposure> {
  return useResource<MachineExposure>(() => `/api/machines/${segment(machineID)}/exposure`);
}

// « C'est attendu » : le port n'est plus signalé ; la note est facultative.
export async function markPortExpected(machineID: string, port: number, protocol: ListeningPort["protocol"], note: string): Promise<void> {
  return api.send(
    route("PUT /api/machines/{id}/expected-ports/{proto}/{port}", {
      id: machineID,
      proto: protocol,
      port: String(port),
    }),
    { note },
  );
}

// « Plus attendu » : le port est de nouveau signalé.
export async function unmarkPortExpected(machineID: string, port: number, protocol: ListeningPort["protocol"]): Promise<void> {
  return api.send(
    route("DELETE /api/machines/{id}/expected-ports/{proto}/{port}", {
      id: machineID,
      proto: protocol,
      port: String(port),
    }),
  );
}

// « Tout marquer attendu » : la requête nomme ce que l'écran a montré
// (« 9100/tcp », des empreintes) ; le serveur ne marque que cela.
export async function acceptAllExposure(machineID: string, note: string, ports: string[], fingerprints: string[]): Promise<void> {
  return api.send(route("POST /api/machines/{id}/exposure/accept-all", { id: machineID }), { note, ports, fingerprints });
}
