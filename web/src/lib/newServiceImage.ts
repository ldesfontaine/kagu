import type { Project, ServiceRequest } from "../api/directory";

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
