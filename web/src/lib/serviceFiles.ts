import type { FileRequest, ServiceFile, ServiceRequest } from "../api/directory";

// Les fichiers de configuration d'un service, côté écran (D4) : ce que le
// serveur juge (le nom, le chemin, les bornes, les références) il le refuse ;
// ici, seulement ce que l'éditeur fait avant d'envoyer.

// Le nom d'un fichier se tire de son chemin : le dernier segment. Le serveur
// juge le nom obtenu.
export function fileNameOf(path: string): string {
  const segments = path.trim().split("/");
  return segments[segments.length - 1] ?? "";
}

export function fileKeyOf(file: Pick<ServiceFile, "unit" | "name">): string {
  return `${file.unit}/${file.name}`;
}

// Une ligne qui ressemble à un secret : un nom qui dit password, secret, token
// ou key, suivi de « = » ou « : » et d'une valeur (06 §4.6). La valeur qui est
// déjà une référence ne l'est plus.
const secretLinePattern = /^\s*["']?([A-Za-z0-9_.-]*(?:password|passwd|secret|token|key)[A-Za-z0-9_.-]*)["']?\s*[=:]\s*(\S.*)$/i;

export interface SecretLine {
  // À partir de 1, comme le numéro de la marge.
  line: number;
  // Le nom tel qu'écrit dans le fichier.
  key: string;
}

export function secretLinesOf(text: string, reference: string): SecretLine[] {
  const [referenceStart = ""] = reference.split("%s");
  const found: SecretLine[] = [];
  text.split("\n").forEach((line, index) => {
    const match = secretLinePattern.exec(line);
    if (match?.[1] !== undefined && match[2] !== undefined && !match[2].includes(referenceStart)) {
      found.push({ line: index + 1, key: match[1] });
    }
  });
  return found;
}

// Le nom proposé pour la variable d'une ligne : la clé en capitales, ses
// séparateurs en « _ ». Un nom pris prend « _2 », « _3 »… Le serveur juge le
// nom (lettres, chiffres et « _ », sans chiffre en tête).
export function variableNameFor(key: string, taken: readonly string[]): string {
  const base = key.toUpperCase().replace(/[^A-Z0-9]+/g, "_").replace(/^_+|_+$/g, "");
  const name = /^[0-9]/.test(base) ? `_${base}` : base;
  const start = name === "" ? "SECRET" : name;
  let candidate = start;
  for (let suffix = 2; taken.includes(candidate); suffix++) {
    candidate = `${start}_${suffix}`;
  }
  return candidate;
}

// La ligne dont la valeur devient la référence : « password = abc » devient
// « password = {{kagu:PASSWORD}} ». Le reste du texte ne bouge pas.
export function replaceWithReference(text: string, line: number, reference: string, name: string): string {
  const lines = text.split("\n");
  const current = lines[line - 1];
  const match = current === undefined ? null : secretLinePattern.exec(current);
  if (current === undefined || match?.[2] === undefined) {
    return text;
  }
  lines[line - 1] = current.slice(0, current.length - match[2].length) + reference.replace("%s", name);
  return lines.join("\n");
}

// Le corps de l'enregistrement : la demande du service, où l'unité du fichier
// porte tous ses fichiers. Chacun part avec l'empreinte lue (le serveur refuse
// la modification d'un fichier qui a changé) ; le fichier modifié porte son
// nouveau contenu et l'empreinte du texte sur lequel l'édition est partie, non
// celle de la dernière liste lue (R-D4-7), un fichier retiré n'y est plus. Un
// fichier nouveau n'a rien lu : son empreinte est vide.
export function withFiles(request: ServiceRequest, unitName: string, files: readonly ServiceFile[], edit: FileEdit): ServiceRequest {
  const sent: FileRequest[] = files
    .filter((file) => file.unit === unitName && !(edit.kind === "remove" && file.name === edit.name))
    .map((file) => ({
      name: file.name,
      path: file.path,
      content: edit.kind === "change" && file.name === edit.name ? edit.content : file.content,
      read_sha256: edit.kind === "change" && file.name === edit.name ? edit.readSha256 : file.sha256,
    }));
  if (edit.kind === "add") {
    sent.push({ name: edit.name, path: edit.path, content: edit.content, read_sha256: "" });
  }
  return { ...request, units: request.units.map((unit) => (unit.name === unitName ? { ...unit, files: sent } : unit)) };
}

// L'empreinte retenue pour un fichier : celle du premier caractère tapé ; une
// liste relue ensuite ne la change pas (R-D4-7).
export function rememberRead(reads: Readonly<Record<string, string>>, key: string, currentSha256: string): Record<string, string> {
  return key in reads ? { ...reads } : { ...reads, [key]: currentSha256 };
}

export type FileEdit =
  | { kind: "change"; name: string; content: string; readSha256: string }
  | { kind: "add"; name: string; path: string; content: string }
  | { kind: "remove"; name: string };
