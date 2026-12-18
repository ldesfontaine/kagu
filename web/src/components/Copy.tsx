import { type CopyState, useCopy } from "../hooks/useCopy";
import { useT } from "../i18n/context";
import { joinPasteText } from "../lib/machines";
import { Button } from "./Button";

const labels: Record<CopyState, string> = {
  idle: "machine.copy",
  copied: "machine.copied",
  failed: "machine.copy_failed",
};

// label : le libellé au repos, quand « Copier » ne dit pas assez (« Copier la référence »).
export function CopyButton({ text, ghost = false, label }: { text: string; ghost?: boolean; label?: string }) {
  const t = useT();
  const { state, copy } = useCopy();
  return (
    <Button variant={ghost ? "ghost" : "secondary"} small onClick={() => copy(text)}>
      {state === "idle" && label !== undefined ? label : t(labels[state])}
    </Button>
  );
}

// Un texte en mono avec son bouton pour le copier. `lines` : plusieurs
// commandes, une par ligne, que le bloc fait défiler plutôt que de les couper.
// `short` : dans une carte étroite, le texte tient sur une ligne, tronqué ;
// `title` le donne entier à l'infobulle. `copy` : ce que le bouton copie,
// quand c'est plus que le texte montré (CommandLine et son jeton).
export function TokenBox({ value, lines = false, short = false, title, copy = value }: { value: string; lines?: boolean; short?: boolean; title?: string; copy?: string }) {
  return (
    <div className={short ? "token-box token-box-short" : "token-box"} title={title}>
      {lines ? <pre className="mono">{value}</pre> : <code className="mono">{value}</code>}
      <CopyButton text={copy} />
    </div>
  );
}

// Une commande à copier (G-16). `token` : la seconde ligne du collage,
// qu'un seul bouton copie après la commande sans qu'elle se montre dans le
// bloc (Ajouter une machine, R-B1-10) : join la lit sur le terminal, jamais
// dans la commande ; l'écran montre le jeton à part.
export function CommandLine({ command, token }: { command: string; token?: string }) {
  return <TokenBox value={command} copy={token === undefined ? command : joinPasteText({ command, token })} />;
}

// Une liste de valeurs, chacune avec son bouton : on les colle une à une dans
// un champ de recherche d'ailleurs.
export function CopyList({ values }: { values: string[] }) {
  return (
    <ul className="copy-list">
      {values.map((value) => (
        <li key={value} className="token-box">
          <code className="mono">{value}</code>
          <CopyButton text={value} />
        </li>
      ))}
    </ul>
  );
}
