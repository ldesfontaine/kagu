import { useResource, type Resource } from "../hooks/useResource";
import type { ModuleID } from "../lib/modules";
import type { AlertCounts } from "./alerts";

// Les compteurs de la barre latérale et de la vue d'ensemble, calculés par
// le serveur. Relus sur chaque sujet qui change un compteur
// (countedTopics), jamais sur les mesures.

// Les certificats vus par les sondes actives. expiring et expired sont
// disjoints ; soonest_expires_at est la plus proche échéance à venir, nulle
// quand il n'y en a aucune.
interface CertificateCounts {
  total: number;
  expiring: number;
  expired: number;
  soonest_expires_at: string | null;
}

// Un module de l'installation et s'il est configuré : au moins un objet existe.
export interface ModuleState {
  id: ModuleID;
  configured: boolean;
}

export interface Counts {
  machines: { total: number; online: number };
  // Les projets que la liste Projets montre (« socle » qui ne porte que le
  // proxy n'y est pas) : le serveur les compte.
  projects: number;
  jobs: { total: number; attention: number };
  // Les conteneurs qui vont mal, et ceux qui ont une image plus récente.
  // unknown : ceux dont la machine ne signale plus, ni actifs ni à traiter.
  containers: { total: number; attention: number; unknown: number; updates: number };
  probes: { total: number; attention: number };
  certificates: CertificateCounts;
  // Les incidents ouverts sur la page de statut.
  status: { open_incidents: number };
  // Les alertes ouvertes, et celles que personne n'a lues.
  alerts: AlertCounts;
  // Les modules de l'installation : ici et non dans la session, qui se lit une
  // fois, pour que le menu suive le premier objet créé.
  modules: ModuleState[];
  // Les demandes de verbe qui attendent une personne : la pastille de
  // l'entrée « Agents IA ».
  verb_requests: { pending: number };
}

export const countsPath = "/api/counts";

export function useCounts(): Resource<Counts> {
  return useResource<Counts>(countsPath);
}
