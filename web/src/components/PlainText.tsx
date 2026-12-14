import "./PlainText.scss";

// Du texte venu d'ailleurs (une ligne de journal, une sortie de commande, un
// nom de machine) : posé comme texte, en chasse fixe, jamais interprété. Le
// balisage, les liens et les séquences d'échappement restent des caractères.
// source : d'où il vient, dit au-dessus (« journal du conteneur app »).
// Le seul rendu brut du front : LogViewer et les dossiers de diagnostic s'en
// servent (R-G1-4).
export function PlainText({ text, source, className }: { text: string; source?: string; className?: string }) {
  const body = <span className={className === undefined ? "plain-text mono" : `plain-text mono ${className}`}>{text}</span>;
  if (source === undefined) {
    return body;
  }
  return (
    <span className="plain-source">
      <span className="plain-source-label muted">{source}</span>
      {body}
    </span>
  );
}
