import { errorKey, failureOf, type ApiError } from "../api/client";
import type { FileRequest, Project, SecretVariable, ServiceRequest, UnitComposeFields } from "../api/directory";
import type { PasteChanges } from "./dotenv";
import { fileNameOf } from "./serviceFiles";
import { declaredSecret, pastedSecret } from "./variables";

// « Nouveau service › Une image » : ce que le serveur ne rend pas, l'écran le
// juge avant l'envoi. Le serveur garde ses refus (directory.version_latest,
// directory.version_invalid) ; le champ les annonce par les mêmes clés.

// Le nom d'un service neuf, tant que l'opérateur n'en a pas tapé un.
export const defaultServiceName = "app";

// Coupe « ghcr.io/moi/app:1.4 » en image et version : la version suit le
// dernier « : » du dernier segment (le « : » d'un registre « localhost:5000 »
// n'en est pas une).
export function splitImage(text: string): { image: string; version: string } {
  const trimmed = text.trim();
  const cut = trimmed.lastIndexOf(":");
  if (cut < 0 || trimmed.indexOf("/", cut) >= 0) {
    return { image: trimmed, version: "" };
  }
  return { image: trimmed.slice(0, cut), version: trimmed.slice(cut + 1) };
}

// La clé du refus que le champ annonce, ou null : un champ vide ne crie pas
// avant la saisie.
export function imageFieldError(text: string): string | null {
  if (text.trim() === "") {
    return null;
  }
  const { version } = splitImage(text);
  if (version.toLowerCase() === "latest") {
    return "directory.version_latest";
  }
  return version === "" ? "directory.version_invalid" : null;
}

// « Déployer » attend la réponse du port proposé : sans elle, un service sans
// proxy partirait sans port publié. Une erreur de lecture bloque l'envoi.
export function canDeployImage(fields: { image: string; containerPort: string; proposalRead: boolean; proposalFailed: boolean }): boolean {
  return fields.image.trim() !== "" && imageFieldError(fields.image) === null && fields.containerPort.trim() !== "" && fields.proposalRead && !fields.proposalFailed;
}

// Où le service se range : l'environnement du projet qui existe ; absent, le
// serveur le crée avec la déclaration, et le projet de même. L'écran ne juge
// pas : il dit ce qu'il a lu.
export type Placement = Pick<ServiceRequest, "environment_id" | "new_environment" | "new_project">;

export function placementOf(project: Project | undefined, projectName: string, environmentName: string): Placement {
  if (project === undefined) {
    return { environment_id: "", new_project: { name: projectName, environment: environmentName } };
  }
  const found = project.environments.find((environment) => environment.name === environmentName);
  if (found !== undefined) {
    return { environment_id: found.id };
  }
  return { environment_id: "", new_environment: { project_id: project.id, name: environmentName } };
}

// Ce que « Déployer » a fait : la déclaration est écrite, le déploiement a
// réussi ou son erreur est gardée. Une déclaration réussie dont le déploiement
// échoue n'est pas un échec de l'écran : le service existe, un second clic se
// heurterait à son nom.
export interface DeclaredAndDeployed<Service extends { id: string }> {
  saved: Service;
  deployError: ApiError | null;
}

export async function declareThenDeploy<Service extends { id: string }>(
  declare: () => Promise<Service>,
  deploy: (serviceID: string) => Promise<unknown>,
): Promise<DeclaredAndDeployed<Service>> {
  const saved = await declare();
  try {
    await deploy(saved.id);
    return { saved, deployError: null };
  } catch (failure) {
    return { saved, deployError: failureOf(failure) };
  }
}

// Où mener après « Déployer » : la fiche du service, avec la clé du refus du
// déploiement quand il a échoué (l'état de navigation ne porte que du texte).
export function afterDeploy(outcome: DeclaredAndDeployed<{ id: string }>): { serviceID: string; state: { deployFailure: string } | undefined } {
  return { serviceID: outcome.saved.id, state: outcome.deployError === null ? undefined : { deployFailure: errorKey(outcome.deployError) } };
}

// La clé du refus que l'écran d'avant a laissée à la fiche, ou null.
export function deployFailureOf(state: unknown): string | null {
  if (typeof state === "object" && state !== null && "deployFailure" in state && typeof state.deployFailure === "string") {
    return state.deployFailure;
  }
  return null;
}

// « Plus de réglages » : ce que l'opérateur tape, en texte. Le serveur juge ce
// qui est valide (directory.env_invalid, health_invalid, command_invalid,
// memory_limit_invalid) ; ici seulement la forme : où couper le texte.
export interface MoreSettings {
  variables: string;
  // Ce qu'un .env collé a donné (R-D3-12) ; null : rien n'a été collé.
  pasted: PasteChanges | null;
  health: string;
  memory: string;
  command: string;
  // Un fichier de configuration (D4) : son chemin dans le conteneur, son
  // contenu, et les variables secrètes que « Remplacer par une variable » y a
  // citées.
  file: { path: string; content: string; secrets: string[] };
}

export const noMoreSettings: MoreSettings = { variables: "", pasted: null, health: "", memory: "", command: "", file: { path: "", content: "", secrets: [] } };

// Le fichier que la création déclare : sans chemin, aucun ; le nom se tire du
// chemin et le serveur le juge. Ses variables secrètes sont celles que le
// contenu cite encore (reference : le gabarit du serveur, « %s » : le nom).
export function filesOfSettings(settings: MoreSettings, reference: string): { files: FileRequest[]; secrets: SecretVariable[] } {
  const path = settings.file.path.trim();
  if (path === "") {
    return { files: [], secrets: [] };
  }
  const cited = settings.file.secrets.filter((name) => settings.file.content.includes(reference.replace("%s", name)));
  return { files: [{ name: fileNameOf(path), path, content: settings.file.content }], secrets: cited.map((name) => declaredSecret(name, false)) };
}

// Une variable par ligne ; une ligne vide ou « # » est passée. « NOM=valeur »
// est un réglage (l'env de l'unité, D3 §3) ; « NOM » seul est un secret : le
// service le déclare, sa valeur se pose sur la machine. Le serveur juge les noms.
export function variablesOf(text: string): { settings: Record<string, string>; secrets: string[] } {
  const settings: Record<string, string> = {};
  const secrets: string[] = [];
  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (trimmed === "" || trimmed.startsWith("#")) {
      continue;
    }
    const cut = trimmed.indexOf("=");
    if (cut < 0) {
      secrets.push(trimmed);
    } else {
      settings[trimmed.slice(0, cut).trim()] = trimmed.slice(cut + 1);
    }
  }
  return { settings, secrets };
}

// Les secrets que la saisie nomme, saisis et facultatifs (declaredSecret), puis
// ceux d'un .env collé : un nom dit des deux côtés vaut ce que le collage dit.
export function secretsOfSettings(settings: MoreSettings): SecretVariable[] {
  const typed = variablesOf(settings.variables).secrets.map((name) => declaredSecret(name, false));
  const pasted = (settings.pasted?.secrets ?? []).map((secret) => pastedSecret(secret, typed));
  return [...typed.filter((secret) => !pasted.some((other) => other.name === secret.name)), ...pasted];
}

// Une commande s'écrit en arguments séparés par des blancs : jamais passée au
// shell (le serveur refuse « $ »), donc pas de guillemets à comprendre.
export function argumentsOf(text: string): string[] {
  return text.split(/\s+/).filter((argument) => argument !== "");
}

// Les durées du contrôle de santé quand l'opérateur n'en dit pas : celles de
// Compose, dans les bornes que le serveur garde.
const defaultHealth = { interval: 30, timeout: 10, retries: 3, start_period: 0 };

// La limite de mémoire en Mio ; un texte qui n'est pas un entier est annoncé
// au champ par la clé du refus du serveur, qui garde ses bornes.
export function memoryFieldError(text: string): string | null {
  return text.trim() === "" || /^\d+$/.test(text.trim()) ? null : "directory.memory_limit_invalid";
}

export function composeFieldsOfSettings(settings: MoreSettings): Pick<UnitComposeFields, "command" | "memory_limit_mb" | "env" | "env_help" | "health"> {
  const health = argumentsOf(settings.health);
  return {
    command: argumentsOf(settings.command),
    memory_limit_mb: memoryFieldError(settings.memory) === null ? Number(settings.memory.trim() || "0") : 0,
    env: { ...variablesOf(settings.variables).settings, ...settings.pasted?.settings },
    env_help: { ...settings.pasted?.settingHelp },
    health: health.length === 0 ? null : { test: health, ...defaultHealth },
  };
}
