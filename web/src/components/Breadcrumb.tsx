import { Link } from "react-router";

import { useT } from "../i18n/context";
import type { Crumb } from "../lib/hierarchy";
import "./Breadcrumb.scss";

// Le fil d'une fiche (06 §1.2) : l'appelant ne donne que les niveaux qui ont
// plus d'un élément (R-OBJ-10, lib/hierarchy) ; le fil ne replie rien
// lui-même.
export function Breadcrumb({ crumbs }: { crumbs: readonly Crumb[] }) {
  const t = useT();
  return (
    <nav className="breadcrumb" aria-label={t("nav.breadcrumb")}>
      <ol>
        {crumbs.map((crumb, index) => (
          <li key={`${index}-${crumb.label}`}>
            {index === crumbs.length - 1 ? (
              <span aria-current="page">{crumb.label}</span>
            ) : crumb.to === undefined ? (
              <span>{crumb.label}</span>
            ) : (
              <Link to={crumb.to}>{crumb.label}</Link>
            )}
          </li>
        ))}
      </ol>
    </nav>
  );
}
