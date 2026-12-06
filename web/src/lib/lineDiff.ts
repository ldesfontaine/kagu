// La différence ligne à ligne de deux textes : un rendu, pas une règle (le
// serveur rend les deux contenus entiers, l'écran les compare).

export type DiffLineKind = "same" | "added" | "removed";

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
}

// Un texte se lit ligne par ligne ; le saut final ne fait pas de ligne vide,
// le texte vide n'a aucune ligne.
function linesOf(text: string): string[] {
  if (text === "") {
    return [];
  }
  const lines = text.split(/\r?\n/);
  if (lines[lines.length - 1] === "") {
    lines.pop();
  }
  return lines;
}

// La plus longue suite commune des lignes, en tableau de tailles ; les
// fichiers déclarés tiennent en 64 Kio, la table reste petite.
export function diffLines(before: string, after: string): DiffLine[] {
  const old = linesOf(before);
  const next = linesOf(after);
  const common: number[][] = Array.from({ length: old.length + 1 }, () => new Array<number>(next.length + 1).fill(0));
  for (let i = old.length - 1; i >= 0; i--) {
    for (let j = next.length - 1; j >= 0; j--) {
      common[i]![j] = old[i] === next[j] ? common[i + 1]![j + 1]! + 1 : Math.max(common[i + 1]![j]!, common[i]![j + 1]!);
    }
  }
  const diff: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < old.length || j < next.length) {
    if (i < old.length && j < next.length && old[i] === next[j]) {
      diff.push({ kind: "same", text: old[i]! });
      i++;
      j++;
    } else if (i < old.length && (j === next.length || common[i + 1]![j]! >= common[i]![j + 1]!)) {
      diff.push({ kind: "removed", text: old[i]! });
      i++;
    } else {
      diff.push({ kind: "added", text: next[j]! });
      j++;
    }
  }
  return diff;
}
