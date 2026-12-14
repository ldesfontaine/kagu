import { useResource, type Resource } from "../hooks/useResource";
import { segment } from "./client";
import type { SSHReport } from "./sshkeys";

// Ce qui écoute sur une machine et les clés qui ouvrent ses comptes, en
// lecture seule. Sujet du direct : « machines », que topicsOf devine du chemin.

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
