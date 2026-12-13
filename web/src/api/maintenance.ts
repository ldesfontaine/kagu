import { useResource, type Resource } from "../hooks/useResource";
import { segment } from "./client";
import type { Lifecycle } from "./lifecycle";

// L'entretien d'une machine : ce que son agent a relevé des mises à jour du
// système, et l'état que ce relevé permet d'affirmer (E1). Lecture seule.
// Sujet du direct : « machines », que topicsOf devine du chemin.

// Aucun état ne dit « à jour » : un compte à zéro n'est qu'un compte.
export type MaintenanceState = "observed" | "not_observed" | "lists_stale";

export interface MaintenancePackage {
  name: string;
  from: string;
  to: string;
  security: boolean;
}

// Les comptes (pending, security) sont nuls tant que l'état n'est pas
// « observed » ; la liste des paquets est alors vide.
export interface Maintenance {
  machine_id: string;
  state: MaintenanceState;
  // Pourquoi apt n'a rien rendu : vide, ou une raison fermée du serveur.
  reason: "" | "timeout" | "apt_failed" | "unreadable";
  package_manager: string;
  pending: number | null;
  security: number | null;
  // Nul tant que le noyau n'a pas été lu.
  reboot_required: boolean | null;
  kernel_running: string;
  kernel_installed: string;
  lists_refreshed_at: string | null;
  collected_at: string | null;
  packages: MaintenancePackage[];
  // Présent seulement quand l'opérateur a activé la fin de support.
  lifecycle?: Lifecycle;
}

export function useMachineMaintenance(machineID: string): Resource<Maintenance> {
  return useResource<Maintenance>(() => `/api/machines/${segment(machineID)}/maintenance`);
}
