import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Link } from "react-router";

import { Icon, type IconName } from "./Icon";
import "./Button.scss";

// link : du texte qui se suit d'un clic, sans quitter la page. tile : une
// carte entière qui s'ouvre d'un clic ; son contenu se met en colonne.
type Variant = "primary" | "secondary" | "ghost" | "danger" | "link" | "tile";

interface Props extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant;
  small?: boolean;
  icon?: IconName;
  // Avec `to`, le bouton est un lien : même dessin, navigation du routeur.
  to?: string;
  // Avec `href`, c'est un lien vers un fichier que le serveur sert : le
  // navigateur le télécharge, avec les identifiants qu'il a déjà pour l'interface.
  href?: string;
  download?: string;
  children?: ReactNode;
}

function classes(variant: Variant, small: boolean, iconOnly: boolean, extra: string | undefined): string {
  const list = ["btn", `btn-${variant}`];
  if (small) {
    list.push("btn-sm");
  }
  if (iconOnly) {
    list.push("btn-icon");
  }
  if (extra) {
    list.push(extra);
  }
  return list.join(" ");
}

// className s'ajoute au dessin du bouton, sans le remplacer : la place d'une
// carte dans sa page, son liseré.
export function Button({ variant = "secondary", small = false, icon, to, href, download, children, type = "button", className: extra, ...rest }: Props) {
  const className = classes(variant, small, icon !== undefined && children === undefined, extra);
  const content = (
    <>
      {icon && <Icon name={icon} />}
      {children}
    </>
  );
  // Un lien désactivé n'est plus un lien : un bouton grisé, qui ne mène nulle part.
  if (to !== undefined && !rest.disabled) {
    return (
      <Link className={className} to={to} title={rest.title} aria-label={rest["aria-label"]}>
        {content}
      </Link>
    );
  }
  if (href !== undefined && !rest.disabled) {
    return (
      <a className={className} href={href} download={download} title={rest.title} aria-label={rest["aria-label"]}>
        {content}
      </a>
    );
  }
  return (
    <button className={className} type={type} {...rest}>
      {content}
    </button>
  );
}
