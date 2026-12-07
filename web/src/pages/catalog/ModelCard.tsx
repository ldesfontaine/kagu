import type { CatalogModel } from "../../api/catalog";
import { Pill } from "../../components/Pill";
import { Tile } from "../../components/Tile";
import { useT } from "../../i18n/context";
import { modelPagePath } from "../../lib/hierarchy";

// La carte d'un modèle : son titre et son résumé en texte brut (un modèle
// importé est un texte de tiers), « officiel » ou « importé », sa catégorie et
// sa version. Toute la carte mène à la fiche.
export function ModelCard({ model }: { model: CatalogModel }) {
  const t = useT();
  return (
    <Tile
      to={modelPagePath(model.name)}
      icon="grid"
      name={model.title}
      line={model.summary}
      state={<Pill tone={model.source === "release" ? "accent" : "neutral"}>{t(`catalog.source_${model.source}`)}</Pill>}
      facts={[{ label: t("catalog.filter_label"), value: t(`directory.category_${model.category}`), mono: false }]}
      foot={t("catalog.card_version", model.version)}
    />
  );
}
