import { useState } from "react";

import { useCatalog } from "../api/catalog";
import type { Category } from "../api/directory";
import { Choice } from "../components/Choice";
import { Failure } from "../components/Failure";
import { PageHead } from "../components/PageHead";
import { useT } from "../i18n/context";
import { modelsInCategory } from "../lib/catalog";
import { CatalogGrid } from "./catalog/CatalogGrid";

// Catalogue (06 §4.7) : la grille des modèles, filtrée par les catégories que
// le serveur rend ; l'écran n'en recopie aucune. Une lecture : rien n'est écrit.
export function CatalogPage() {
  const t = useT();
  const catalog = useCatalog();
  const [category, setCategory] = useState<Category | "">("");
  const models = catalog.data?.models ?? [];
  const choices: (Category | "")[] = ["", ...(catalog.data?.categories ?? [])];
  return (
    <>
      <PageHead title={t("nav.catalog")} subtitle={t("catalog.intro")} />
      <Failure error={catalog.error} />
      {catalog.data && (
        <>
          <Choice
            label={t("catalog.filter_label")}
            name="catalog-category"
            choices={choices}
            value={category}
            text={(choice) => (choice === "" ? t("catalog.filter_all") : t(`directory.category_${choice}`))}
            count={(choice) => modelsInCategory(models, choice).length}
            onChange={setCategory}
          />
          <CatalogGrid models={modelsInCategory(models, category)} />
        </>
      )}
    </>
  );
}
