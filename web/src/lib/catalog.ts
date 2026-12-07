import type { AddsLevel, CatalogModel } from "../api/catalog";
import type { Category } from "../api/directory";
import type { Tone } from "./tone";

// Le ton de la pastille d'une ressource demandée : le serveur juge le niveau,
// l'écran ne choisit que la couleur (R-D6-9). Seul « over » est rouge, et rien
// de cela ne bloque une action.
const levelTones: Record<AddsLevel, Tone> = { none: "neutral", fits: "ok", tight: "warn", over: "danger", unknown: "neutral" };

export function levelTone(level: AddsLevel): Tone {
  return levelTones[level];
}

// Les modèles que le filtre garde : tous, ou ceux d'une catégorie.
export function modelsInCategory(models: readonly CatalogModel[], category: Category | ""): CatalogModel[] {
  return category === "" ? [...models] : models.filter((model) => model.category === category);
}
