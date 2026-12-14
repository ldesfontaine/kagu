import "./ModelIcon.scss";
import { useState } from "react";

// L'icône d'un modèle (R-D6-15) : une balise <img> et rien d'autre, sur
// l'adresse de l'interface que l'API donne (un SVG n'y exécute rien). Une image
// qui ne charge pas laisse l'initiale du titre : la tuile ne reste jamais vide.
export function ModelIcon({ icon, title }: { icon: string; title: string }) {
  const [failed, setFailed] = useState(false);
  if (icon === "" || failed) {
    return (
      <span className="model-icon model-initial" aria-hidden="true">
        {Array.from(title)[0]?.toUpperCase() ?? ""}
      </span>
    );
  }
  return <img className="model-icon" src={icon} alt="" width={48} height={48} onError={() => setFailed(true)} />;
}
