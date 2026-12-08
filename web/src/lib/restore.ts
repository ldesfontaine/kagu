import { childPath } from "./fileExplorer";

// La restauration d'un chemin d'un instantané : toujours À CÔTÉ de l'original,
// dans <chemin>.restaure-<AAAAMMJJ-HHMMSS>. L'écran montre ce chemin exact
// avant de confirmer et envoie le même horodatage : ce qu'on lit est ce qui
// s'écrit (agentwire.RestoreDestination).
const restoreSuffix = ".restaure-";

// L'horodatage d'une restauration : AAAAMMJJ-HHMMSS, à l'heure du navigateur.
export function restoreStamp(at: Date): string {
  const pad = (value: number, width = 2) => String(value).padStart(width, "0");
  return `${pad(at.getFullYear(), 4)}${pad(at.getMonth() + 1)}${pad(at.getDate())}-${pad(at.getHours())}${pad(at.getMinutes())}${pad(at.getSeconds())}`;
}

export function restoreDestination(path: string, stamp: string): string {
  return `${path}${restoreSuffix}${stamp}`;
}

// Ce qu'une sélection restaure : le seul nom coché, sinon le dossier ouvert
// (jamais la racine : « tout l'instantané » ne se restaure pas d'un clic).
// null : rien à restaurer, ou plusieurs noms (un à la fois).
export function restoreSourcePath(folder: string, names: readonly string[]): string | null {
  if (names.length > 1) {
    return null;
  }
  const [name] = names;
  if (name !== undefined) {
    return childPath(folder, name);
  }
  return folder === "/" ? null : folder;
}

// Ce que l'essai de restauration (R-E3-20) a retrouvé d'une partie du service :
// un dossier (fichiers, octets), un volume (octets), un export de base
// (octets, et s'il est complet : sa dernière ligne est celle que l'outil écrit
// en finissant ; « unchecked » pour une archive sans texte à lire). La source
// l'écrit en une ligne de sortie par partie (edge/agent, examine) ; cette
// fonction est le seul endroit qui les relit.
export type TrialFinding =
  | { kind: "folder"; files: number; bytes: number }
  | { kind: "volume"; name: string; bytes: number }
  | { kind: "database"; name: string; bytes: number; complete: "yes" | "no" | "unchecked" };

const folderLine = /^trial folder files=(\d+) bytes=(\d+)$/;
const volumeLine = /^trial volume (\S+) bytes=(\d+)$/;
const databaseLine = /^trial database (\S+) bytes=(\d+) complete=(yes|no|unchecked)$/;

export function trialFindings(lines: readonly { line: string }[]): TrialFinding[] {
  const findings: TrialFinding[] = [];
  for (const { line } of lines) {
    const folder = folderLine.exec(line);
    const volume = volumeLine.exec(line);
    const database = databaseLine.exec(line);
    if (folder !== null) {
      findings.push({ kind: "folder", files: Number(folder[1]), bytes: Number(folder[2]) });
    } else if (volume !== null) {
      findings.push({ kind: "volume", name: volume[1] ?? "", bytes: Number(volume[2]) });
    } else if (database !== null) {
      findings.push({ kind: "database", name: database[1] ?? "", bytes: Number(database[2]), complete: database[3] as "yes" | "no" | "unchecked" });
    }
  }
  return findings;
}
