import type { CatalogModel } from "../../api/catalog";
import { Empty } from "../../components/Card";
import { TileGrid } from "../../components/Tile";
import { useT } from "../../i18n/context";
import { ModelCard } from "./ModelCard";

// La grille du catalogue : une carte par modèle. Vide, elle dit d'où vient le
// catalogue.
export function CatalogGrid({ models }: { models: readonly CatalogModel[] }) {
  const t = useT();
  if (models.length === 0) {
    return <Empty icon="grid" text={t("catalog.empty")} />;
  }
  return (
    <TileGrid>
      {models.map((model) => (
        <ModelCard key={model.name} model={model} />
      ))}
    </TileGrid>
  );
}
