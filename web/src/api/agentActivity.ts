import { useResource, type Resource } from "../hooks/useResource";
import type { AuditEvent } from "./audit";

// Ce que les jetons ont fait, lu dans l'audit par le serveur (G2) : une ligne
// du journal et, quand l'objet touché est une machine ou un service, l'adresse
// de son dossier de diagnostic et sa fiche.
export interface AgentActivityLine extends AuditEvent {
  diagnosis?: string;
  screen?: string;
}

export interface AgentActivity {
  lines: AgentActivityLine[];
  // Le curseur de la page suivante ; null quand il n'y en a plus.
  next_before: number | null;
}

function agentActivityPath(token: string, before: number | null): string {
  const params = new URLSearchParams();
  if (token !== "") {
    params.set("token", token);
  }
  if (before !== null) {
    params.set("before", String(before));
  }
  const query = params.toString();
  return query === "" ? "/api/agents/activity" : `/api/agents/activity?${query}`;
}

export function useAgentActivity(token: string, before: number | null): Resource<AgentActivity> {
  return useResource<AgentActivity>(agentActivityPath(token, before));
}
