import type { DeclaredService } from "../api/directory";
import { useT } from "../i18n/context";
import { Pill } from "./Pill";

// Ce que le service est, en pastille : « Serveur web / proxy », « SSO »… Le
// serveur rend la catégorie affichée. Un type connu se distingue d'une
// application au premier coup d'œil.
export function CategoryPill({ service }: { service: Pick<DeclaredService, "category_shown"> }) {
  const t = useT();
  const category = service.category_shown;
  return (
    <Pill tone={category === "application" ? "neutral" : "accent"} dot={false}>
      {t(`directory.category_${category}`)}
    </Pill>
  );
}
