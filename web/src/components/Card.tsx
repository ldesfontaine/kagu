import type { ReactNode } from "react";
import { Link } from "react-router";

import type { StateTone } from "../lib/tone";
import { Icon, type IconName } from "./Icon";
import { Rich } from "./Rich";
import "./Card.scss";

// Les cartes se distinguent par un trait, jamais par une ombre.
export function Card({ className, children }: { className?: string | undefined; children: ReactNode }) {
  return <section className={className ? `card ${className}` : "card"}>{children}</section>;
}

export function CardHeader({ title, aside }: { title: string; aside?: ReactNode }) {
  return (
    <div className="card-h">
      <span className="card-t">{title}</span>
      {aside !== undefined && <span className="card-s">{aside}</span>}
    </div>
  );
}

export function CardBody({ gap, children }: { gap?: 8 | 10 | 12 | 16 | 24; children: ReactNode }) {
  return <div className={gap ? `card-b gap-${gap}` : "card-b"}>{children}</div>;
}

// packed : la valeur suit l'étiquette au lieu d'aller au bord, pour une liste
// de détails dans une cellule étroite.
export function KeyValue({ label, value, mono = false, packed = false }: { label: string; value: ReactNode; mono?: boolean; packed?: boolean }) {
  return (
    <div className={packed ? "kv kv-packed" : "kv"}>
      <span className="k">{label}</span>
      <span className={mono ? "mono" : undefined}>{value}</span>
    </div>
  );
}

// Un chiffre clé : étiquette avec icône, valeur, une ligne de contexte. to :
// la tuile entière mène à la liste qu'elle compte ; une tuile qui chiffre sans
// mener nulle part est un défaut (audit G2). FactStrip en range quatre.
export interface StatFact {
  icon: IconName;
  label: string;
  value: ReactNode;
  unit?: string | undefined;
  foot: ReactNode;
  to?: string;
}

// Chiffre clé, avec une jauge optionnelle. La variante compacte sert une bande
// de chiffres en tête de page : la valeur à gauche, l'étiquette et le contexte
// l'un sous l'autre à côté, sans jauge.
export function Stat({
  icon,
  label,
  value,
  unit,
  meter,
  foot,
  compact = false,
  wideFoot = false,
  wrap = false,
  to,
}: StatFact & {
  meter?: ReactNode;
  compact?: boolean;
  // Compacte, avec le pied sur toute la largeur de la tuile, sous le chiffre :
  // pour un pied long (« 39 % utilisée, swap 0 o / 2 Go »).
  wideFoot?: boolean;
  // Compacte, l'étiquette et le pied passent à la ligne au lieu d'être
  // tronqués, et le chiffre monte au-dessus quand la tuile est étroite : une
  // bande où aucun libellé n'est coupé (DS 03b).
  wrap?: boolean;
}) {
  const classes = ["card-b", "stat"];
  if (compact) {
    classes.push("stat-compact");
  }
  if (compact && wideFoot) {
    classes.push("stat-wide-foot");
  }
  if (compact && wrap) {
    classes.push("stat-wrap");
  }
  const tile = (
    <Card className={compact && wrap ? "stat-wrap-box" : undefined}>
      <div className={classes.join(" ")}>
        <span className="label">
          <Icon name={icon} />
          <span>{label}</span>
        </span>
        <span className="stat-value">
          {value}
          {unit !== undefined && <small>{unit}</small>}
        </span>
        {!compact && meter}
        <span className="foot">{foot}</span>
      </div>
    </Card>
  );
  return to === undefined ? (
    tile
  ) : (
    <Link className="stat-link" to={to}>
      {tile}
    </Link>
  );
}

// Jauge : le remplissage est un attribut SVG, pas un style en ligne, pour
// rester dans la CSP.
export function Meter({ percent, tone }: { percent: number; tone?: StateTone | undefined }) {
  return (
    <svg className={tone ? `meter meter-${tone}` : "meter"} width="100%" height="6" aria-hidden="true">
      <rect className="meter-track" width="100%" height="6" rx="3" />
      <rect className="meter-fill" width={`${percent}%`} height="6" rx="3" />
    </svg>
  );
}

export function Empty({
  icon,
  title,
  text,
  action,
}: {
  icon?: IconName | undefined;
  title?: string | undefined;
  text: string;
  action?: ReactNode;
}) {
  return (
    <div className="empty">
      {icon && (
        <span className="empty-icon">
          <Icon name={icon} />
        </span>
      )}
      {title !== undefined && <h2>{title}</h2>}
      <p>
        <Rich text={text} />
      </p>
      {action}
    </div>
  );
}

// L'état vide compact d'une liste : une phrase et l'action principale, sur
// une ligne. Pour une liste qui se remplit d'un geste ; Empty garde l'icône
// et le titre pour un écran entier à expliquer.
export function EmptyLine({ text, action }: { text: string; action?: ReactNode }) {
  return (
    <div className="empty-line">
      <p>
        <Rich text={text} />
      </p>
      {action}
    </div>
  );
}

// Une liste vide : une carte qui ne porte que son message. Ce qui le
// complète (une commande à copier) va en enfant, sous lui.
export function EmptyCard({
  icon,
  title,
  text,
  action,
  children,
}: {
  icon?: IconName | undefined;
  title?: string | undefined;
  text: string;
  action?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <Card>
      <Empty icon={icon} title={title} text={text} action={action} />
      {children}
    </Card>
  );
}

// Une phrase du catalogue passe par Rich : ses renvois de menu sont des liens.
// neutral : une information qui n'attend aucun geste, ni bonne ni mauvaise.
export function Note({ tone, children }: { tone: StateTone | "neutral"; children: ReactNode }) {
  return <div className={`note note-${tone}`}>{typeof children === "string" ? <Rich text={children} /> : children}</div>;
}
