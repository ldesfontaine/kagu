import { useResource, type Resource } from "../hooks/useResource";
import { segment } from "./client";
import type { Step } from "../lib/steps";

// Le dossier de diagnostic (G1, schéma diagnosis/1) : ce que le serveur sait
// d'une machine ou d'un service, rendu tel quel par l'écran. L'état d'une
// information est dit par le serveur ; l'écran ne le recalcule pas.

export type InfoState = "observed" | "not_observed" | "withheld";

export interface DiagnosisField {
  state: InfoState;
  text?: string;
}

export interface DiagnosisOnline {
  state: string;
  signal: InfoState;
  last_signal_at?: string;
  age_seconds: number | null;
  fresh: boolean;
}

export interface DiagnosisOutputLine {
  at: string;
  stream: string;
  text: string;
  stripped: boolean;
}

export interface DiagnosisRun {
  id: string;
  kind: string;
  state: string;
  reason?: string;
  requested_by_label: string;
  requested_at: string;
  finished_at: string | null;
  output: { state: InfoState; lines: DiagnosisOutputLine[] };
}

export interface DiagnosisOrders {
  state: InfoState;
  runs: DiagnosisRun[];
}

export interface DiagnosisAlerts {
  state: InfoState;
  open: { id: number; kind: string; severity: string; object_kind: string; object_id: string; opened_at: string; acknowledged: boolean }[];
}

export interface DiagnosisCapture {
  unit: string;
  reason: string;
  captured_at: string;
  lines: string[];
  truncated: boolean;
  masking: string;
  stripped: boolean;
}

export interface ServiceDiagnosis {
  schema: string;
  subject: { id: string; name: string; machine_id: string; machine_name: string; mode: string };
  online: DiagnosisOnline;
  state: { state: InfoState; value?: string; busy: boolean };
  gesture: { state: string; run: DiagnosisRun | null; steps: Step[]; failure: DiagnosisRun | null };
  orders: DiagnosisOrders;
  version: { state: InfoState; number?: number; label?: string; release_state?: string; reason?: string; requested_at?: string; settled_at: string | null };
  health: { state: InfoState; units: { unit: string; state: string; health?: string; restart_count: number }[] };
  logs: { state: InfoState | "not_captured"; captures: DiagnosisCapture[] };
  variables_missing: { state: InfoState; names: string[] };
  address: { state: InfoState };
  backup: { state: InfoState };
  links: { state: InfoState };
  disk: { state: InfoState };
  alerts: DiagnosisAlerts;
  gaps: { state: InfoState; gap?: string };
  truncated: string[];
}

export interface MachineDiagnosis {
  schema: string;
  subject: {
    id: string;
    name: string;
    labels: { role: string };
    hostname: DiagnosisField;
    os: DiagnosisField;
    agent_version: DiagnosisField;
  };
  online: DiagnosisOnline;
  gesture: { state: string; run_id?: string; kind?: string; run_state?: string; since?: string; requested_by_label?: string };
  rights: { state: InfoState; set?: string; held: { name: string; until?: string }[]; unexercisable: { right: string; reason: string }[] };
  disk: { state: InfoState; fresh: boolean; full: boolean; mounts: { mount_point: string; used: number; free: number; total: number; used_percent: number; full: boolean }[] };
  maintenance: { state: string; pending: number | null; security: number | null; reboot_required: boolean | null };
  exposure: { state: InfoState; listening: number | null; unexplained: number | null };
  alerts: DiagnosisAlerts;
  gaps: { state: InfoState; services: { service_id: string; name: string; state: string }[]; undeclared: number };
  orders: DiagnosisOrders;
  truncated: string[];
}

export function useServiceDiagnosis(id: string | null): Resource<ServiceDiagnosis> {
  return useResource<ServiceDiagnosis>(id === null ? null : () => `/api/services/${segment(id)}/diagnosis`);
}

export function useMachineDiagnosis(id: string | null): Resource<MachineDiagnosis> {
  return useResource<MachineDiagnosis>(id === null ? null : () => `/api/machines/${segment(id)}/diagnosis`);
}
