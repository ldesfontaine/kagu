import { type InputHTMLAttributes, type ReactNode, type TextareaHTMLAttributes, useEffect, useRef } from "react";

import { FieldTip } from "./FieldTip";
import { Rich } from "./Rich";
import "./Field.scss";

// Un champ : étiquette, contrôle, aide. L'aide tient sur une ligne ; le
// détail, quand il sert vraiment, va dans tip, une info-bulle « ? » à côté
// de l'étiquette.
export function Field({
  label,
  htmlFor,
  help,
  tip,
  children,
}: {
  label: string;
  htmlFor?: string;
  help?: string | undefined;
  tip?: string;
  children: ReactNode;
}) {
  const caption = htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span className="field-label">{label}</span>;
  return (
    <div className="field">
      {tip === undefined ? (
        caption
      ) : (
        <span className="field-caption">
          {caption}
          <FieldTip text={tip} />
        </span>
      )}
      {children}
      {help !== undefined && <span className="field-help"><Rich text={help} /></span>}
    </div>
  );
}

export function Input({ mono = false, className, ...rest }: InputHTMLAttributes<HTMLInputElement> & { mono?: boolean }) {
  const classes = ["input"];
  if (mono) {
    classes.push("mono");
  }
  if (className) {
    classes.push(className);
  }
  return <input className={classes.join(" ")} {...rest} />;
}

export function Textarea({ mono = false, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement> & { mono?: boolean }) {
  return <textarea className={mono ? "input textarea mono" : "input textarea"} {...rest} />;
}

// Des cases à cocher côte à côte, chacune avec son libellé.
export function Checks({ children }: { children: ReactNode }) {
  return <div className="checks">{children}</div>;
}

// Une case a toujours un nom : `label`, montré à côté d'elle (du texte, ou
// plus riche : le libellé et sa phrase) ; `readLabel`, ce que lit un lecteur
// d'écran quand il diffère, ou quand la case est seule sur sa ligne, que la
// ligne nomme déjà.
type CheckboxName = { label: ReactNode; readLabel?: string } | { label?: undefined; readLabel: string };

// disabled : une case montrée pour ce qu'elle dit, qu'on ne change pas.
// indeterminate : une case qui couvre un ensemble dont une partie seulement
// est cochée ; cet état ne se pose que par le DOM. className : la mise en
// ligne de la case et de son libellé, propre à la page ; la case elle-même
// porte la classe `checkbox`, que la page règle sous sa className.
export function Checkbox({
  label,
  readLabel,
  checked,
  indeterminate = false,
  onChange,
  disabled = false,
  className,
}: CheckboxName & { checked: boolean; indeterminate?: boolean; onChange: (checked: boolean) => void; disabled?: boolean; className?: string }) {
  const box = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (box.current) {
      box.current.indeterminate = indeterminate;
    }
  }, [indeterminate]);
  return (
    <label className={className}>
      <input ref={box} type="checkbox" className="checkbox" checked={checked} disabled={disabled} aria-label={readLabel} onChange={(event) => onChange(event.target.checked)} />
      {label}
    </label>
  );
}

// Un interrupteur : un réglage qui vaut dès qu'on le bascule. Il n'a pas de
// libellé à côté de lui, la ligne qui le porte le nomme ; `label` est lu.
export function Toggle({ label, checked, onChange, disabled = false }: { label: string; checked: boolean; onChange: (checked: boolean) => void; disabled?: boolean }) {
  return <input type="checkbox" className="toggle" role="switch" checked={checked} disabled={disabled} aria-label={label} onChange={(event) => onChange(event.target.checked)} />;
}
