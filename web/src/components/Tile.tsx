import type { ReactNode } from "react";
import { Link } from "react-router";

import { useT } from "../i18n/context";
import type { StateTone } from "../lib/tone";
import { Meter } from "./Card";
import { Icon, type IconName } from "./Icon";
import { MoreMenu, type MenuAction } from "./MoreMenu";
import "./Tile.scss";

// Un fait se lit en mono (une adresse, une version) ; `mono: false` pour
// une phrase (« il y a 12 s »).
interface TileFact {
  label: string;
  value: ReactNode;
  mono?: boolean;
  // Sur toute la largeur de la tuile : une phrase ou une pastille avec son détail.
  wide?: boolean;
}

interface TileMeter {
  label: string;
  value: ReactNode;
  percent: number;
  tone?: StateTone | undefined;
}

// La zone visuelle en tête d'une tuile (G-3) : le dessin au centre sur un fond
// pointillé, le type en haut à gauche ; l'état de la tuile va en haut à droite.
interface TileHead {
  drawing: ReactNode;
  type: ReactNode;
}

// La tuile « Ajouter » qui termine la grille (G-4) : un geste, une phrase.
interface TileAdd {
  action: ReactNode;
  text: string;
}

// La grille des tuiles : des colonnes de 250 px au moins, autant que la
// largeur en tient, une seule sur un téléphone (G-2). `add` la termine ; une
// grille vide n'a qu'elle.
export function TileGrid({ children, add }: { children?: ReactNode; add?: TileAdd | undefined }) {
  return (
    <div className="tile-grid">
      {children}
      {add !== undefined && (
        <div className="tile tile-add">
          {add.action}
          <span className="tile-add-text">{add.text}</span>
        </div>
      )}
    </div>
  );
}

// La tuile d'un objet (G-1, G-3) : une tête facultative, le nom et une ligne,
// deux à quatre faits en mono, des mini-jauges au besoin, un pied d'une ligne.
// Toute la tuile mène à la fiche : le lien du nom s'étire sur elle, ce qui
// garde un vrai lien (Ctrl-clic, clavier) sans mettre le bouton « … » dans un
// lien. Sans `to`, un objet qui n'a pas de fiche (une VM que nulle machine
// enrôlée ne porte) : le nom est du texte, la tuile n'est pas cliquable.
// `attention` : l'objet demande l'opérateur, la tuile prend deux colonnes.
// `children` : ce qui suit les jauges (la confirmation d'un geste, son avancement).
export function Tile({
  to,
  head,
  icon,
  name,
  line,
  state,
  attention = false,
  facts = [],
  meters = [],
  actions = [],
  foot,
  children,
}: {
  to?: string;
  head?: TileHead;
  icon?: IconName;
  name: string;
  line: string;
  state?: ReactNode;
  attention?: boolean;
  facts?: TileFact[];
  meters?: TileMeter[];
  actions?: MenuAction[];
  foot?: ReactNode;
  children?: ReactNode;
}) {
  const t = useT();
  return (
    <article className={attention ? "card tile is-attention" : "card tile"}>
      {head !== undefined && (
        <div className="tile-head">
          <span className="tile-corner start">{head.type}</span>
          {state !== undefined && <span className="tile-corner end">{state}</span>}
          {head.drawing}
        </div>
      )}
      <div className="tile-body">
        <div className={icon === undefined ? "tile-top" : "tile-top with-icon"}>
          {icon !== undefined && (
            <span className="tile-icon">
              <Icon name={icon} />
            </span>
          )}
          {to === undefined ? (
            <span className="tile-name">{name}</span>
          ) : (
            <Link className="tile-name linked" to={to}>
              {name}
            </Link>
          )}
          <span className="tile-sub">
            <span className="tile-line">{line}</span>
            {head === undefined && state}
          </span>
          {actions.length > 0 && <MoreMenu actions={actions} label={t("entity.more", name)} />}
        </div>
        {facts.length > 0 && (
          <dl className="tile-facts">
            {facts.map((fact) => (
              <div key={fact.label} className={fact.wide === true ? "wide" : undefined}>
                <dt>{fact.label}</dt>
                <dd className={fact.mono === false ? undefined : "mono"}>{fact.value}</dd>
              </div>
            ))}
          </dl>
        )}
        {meters.length > 0 && (
          <div className="tile-meters">
            {meters.map((meter) => (
              <div className="tile-meter" key={meter.label}>
                <span className="tile-meter-label">
                  <span>{meter.label}</span>
                  <span className="mono">{meter.value}</span>
                </span>
                <Meter percent={meter.percent} tone={meter.tone} />
              </div>
            ))}
          </div>
        )}
        {children !== undefined && <div className="tile-extra">{children}</div>}
      </div>
      {foot !== undefined && <div className="tile-foot">{foot}</div>}
    </article>
  );
}
