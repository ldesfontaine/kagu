import { useEffect, type ReactNode } from "react";

import { useT } from "../i18n/context";
import "./ObjectHead.scss";

// L'en-tête d'un objet (G-5) : son dessin (Glyph), son nom, sa puce d'état,
// une ligne de faits (« VPS · Debian 12 »), les actions à droite. Une seule
// action principale par écran. Sans dessin ni puce, c'est l'en-tête d'une
// page (PageHead). Le titre de l'onglet suit le nom.
export function ObjectHead({ drawing, title, state, line, actions }: { drawing?: ReactNode; title: string; state?: ReactNode; line?: ReactNode; actions?: ReactNode }) {
  const t = useT();
  useEffect(() => {
    document.title = `${title} · ${t("app.name")}`;
  }, [title, t]);
  return (
    <header className="page-head">
      <div className="object-head-main">
        {drawing !== undefined && <span className="object-head-drawing">{drawing}</span>}
        <div>
          <div className="object-head-title">
            <h1>{title}</h1>
            {state}
          </div>
          {line !== undefined && line !== "" && <p className="sub">{line}</p>}
        </div>
      </div>
      <div className="actions">{actions}</div>
    </header>
  );
}
