// La différence ligne à ligne de deux textes : un rendu, pas une règle (le
// serveur rend les deux contenus entiers, l'écran les compare).

export interface DiffLine {
  kind: "same" | "added" | "removed";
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

// Au-delà de ce nombre de cellules (lignes avant × lignes après, une fois
// le début et la fin communs écartés), la table n'est pas construite : le
// temps et la mémoire d'un jeton qui propose un gros fichier ne doivent pas
// bloquer la carte.
const MAX_DIFF_CELLS = 4_000_000;

// Les lignes communes du début et de la fin se pairent sans table ; la plus
// longue suite commune ne se cherche que dans ce qui reste, et seulement si
// elle tient dans MAX_DIFF_CELLS, sinon « avant » entier puis « après » entier.
export function diffLines(before: string, after: string): DiffLine[] {
  const old = linesOf(before);
  const next = linesOf(after);
  let head = 0;
  while (head < old.length && head < next.length && old[head] === next[head]) {
    head++;
  }
  let tail = 0;
  while (tail < old.length - head && tail < next.length - head && old[old.length - 1 - tail] === next[next.length - 1 - tail]) {
    tail++;
  }
  const middle = diffMiddle(old.slice(head, old.length - tail), next.slice(head, next.length - tail));
  return [
    ...old.slice(0, head).map((text): DiffLine => ({ kind: "same", text })),
    ...middle,
    ...old.slice(old.length - tail).map((text): DiffLine => ({ kind: "same", text })),
  ];
}

function diffMiddle(old: string[], next: string[]): DiffLine[] {
  if ((old.length + 1) * (next.length + 1) > MAX_DIFF_CELLS) {
    return [
      ...old.map((text): DiffLine => ({ kind: "removed", text })),
      ...next.map((text): DiffLine => ({ kind: "added", text })),
    ];
  }
  const width = next.length + 1;
  const common = new Uint32Array((old.length + 1) * width);
  for (let i = old.length - 1; i >= 0; i--) {
    for (let j = next.length - 1; j >= 0; j--) {
      common[i * width + j] =
        old[i] === next[j] ? common[(i + 1) * width + j + 1]! + 1 : Math.max(common[(i + 1) * width + j]!, common[i * width + j + 1]!);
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
    } else if (i < old.length && (j === next.length || common[(i + 1) * width + j]! >= common[i * width + j + 1]!)) {
      diff.push({ kind: "removed", text: old[i]! });
      i++;
    } else {
      diff.push({ kind: "added", text: next[j]! });
      j++;
    }
  }
  return diff;
}
