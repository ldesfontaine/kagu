import { diffLines } from "../lib/lineDiff";
import "./LineDiff.scss";

const linePrefix = { same: " ", added: "+", removed: "-" } as const;

// La différence ligne à ligne de deux textes, en texte brut : les lignes
// retirées en rouge, les ajoutées en vert. Le serveur rend les deux textes
// entiers, l'écran les compare (lib/lineDiff).
export function LineDiff({ before, after }: { before: string; after: string }) {
  return (
    <pre className="line-diff">
      {diffLines(before, after).map((line, index) => (
        <span key={index} className={`line-diff-${line.kind}`}>
          {`${linePrefix[line.kind]} ${line.text}`}
        </span>
      ))}
    </pre>
  );
}
