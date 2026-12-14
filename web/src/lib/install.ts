import type { Assistant, AssistantMachine, AssistantQuery, InstallRequest } from "../api/catalog";
import type { Translate } from "../i18n/context";
import { machineAgentPath, type Unfit } from "./rights";

// L'assistant d'un modèle (D6 §5) : ce que la personne a changé des champs
// préremplis. null : elle n'y a pas touché, le serveur dit la valeur (le
// projet, « production », l'adresse, le nom) et l'écran l'affiche sans la
// recalculer (une règle, un côté).
export interface InstallValues {
  project: string | null;
  environment: string | null;
  address: string | null;
  name: string | null;
  // Vide : la machine que le serveur propose.
  machine: string;
  // Les secrets saisis, par nom ; jamais lus d'avance. Après l'installation,
  // le navigateur les garde en mémoire seule (lib/heldSecrets) jusqu'au
  // « Déployer ».
  secrets: Record<string, string>;
}

export const untouchedInstall: InstallValues = { project: null, environment: null, address: null, name: null, machine: "", secrets: {} };

// Ce que la personne a changé de ce qui se relit au serveur : le projet,
// l'environnement et la machine changent le nom, l'adresse et le dossier.
export function queryOf(values: InstallValues): AssistantQuery {
  return { machine: values.machine, project: values.project, environment: values.environment };
}

// La valeur montrée : ce qui a été tapé, sinon ce que le serveur a dit.
export function shown(typed: string | null, served: string): string {
  return typed ?? served;
}

// Les secrets que la personne a remplis ; un champ vide n'est pas un secret.
export function filledSecrets(values: InstallValues): Record<string, string> {
  const secrets: Record<string, string> = {};
  for (const [name, value] of Object.entries(values.secrets)) {
    if (value !== "") {
      secrets[name] = value;
    }
  }
  return secrets;
}

// Le corps de catalog.install : un champ qu'on n'a pas touché part vide,
// « sans y toucher » ; seuls les secrets remplis partent.
export function installRequestOf(model: string, assistant: Assistant, values: InstallValues): InstallRequest {
  const secrets = filledSecrets(values);
  return {
    model,
    model_digest: assistant.model_digest,
    machine_id: values.machine !== "" ? values.machine : assistant.more.machine,
    project: values.project ?? "",
    environment: values.environment ?? "",
    address: values.address ?? "",
    name: values.name ?? "",
    secrets,
  };
}

// La machine choisie, ou celle que le serveur propose.
export function chosenMachine(assistant: Assistant, values: InstallValues): AssistantMachine | undefined {
  const id = values.machine !== "" ? values.machine : assistant.more.machine;
  return assistant.more.machines.find((machine) => machine.id === id);
}

// Pourquoi une machine est grisée, et où aller : la raison est la clé du refus
// que le serveur a jugé (la même qu'à l'écriture), le lien celui qui y remédie.
export function machineFit(t: Translate, machine: AssistantMachine): Unfit | null {
  if (machine.usable) {
    return null;
  }
  const reason = t(machine.reason);
  if (machine.fix?.right !== undefined) {
    return { reason, link: { to: machineAgentPath(machine.id, { name: machine.fix.right }), label: t("machine.grant_right") } };
  }
  if (machine.reason === "deploy.agent_too_old") {
    return { reason, link: { to: machineAgentPath(machine.id), label: t("catalog.machine_update_agent") } };
  }
  return { reason, link: { to: `/machines/${machine.id}`, label: t("machine.fit_open") } };
}

// Les secrets requis qu'on n'a pas remplis : l'installation les refuserait.
export function missingSecrets(assistant: Assistant, values: InstallValues): string[] {
  return assistant.secrets.typed.filter((secret) => secret.required && (values.secrets[secret.name] ?? "").trim() === "").map((secret) => secret.name);
}
