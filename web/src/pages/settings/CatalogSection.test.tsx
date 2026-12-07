import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { CatalogImport } from "../../api/catalog";
import { ImportPreview } from "./CatalogSection";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que l'écran demande.
vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ language: "fr" }),
}));

function preview(over: Partial<CatalogImport>): CatalogImport {
  return { hash: "sha256:abc", imported: false, models: [], refusals: [], ...over };
}

test("chaque modèle qui entrerait porte la marque « importé », un modèle déjà là ne la porte pas", () => {
  const markup = renderToStaticMarkup(
    <ImportPreview
      preview={preview({
        models: [
          { name: "alpha", version: 1, title: "Alpha", outcome: "added" },
          { name: "beta", version: 2, title: "Beta", outcome: "unchanged" },
        ],
      })}
    />,
  );
  expect(markup.match(/catalog\.import_mark/g)).toHaveLength(1);
  expect(markup).toContain("catalog.import_unchanged");
});

test("le titre d'un modèle de tiers s'affiche en texte, jamais en HTML", () => {
  const markup = renderToStaticMarkup(<ImportPreview preview={preview({ models: [{ name: "alpha", version: 1, title: "<img src=x onerror=alert(1)>", outcome: "added" }] })} />);
  expect(markup).not.toContain("<img");
  expect(markup).toContain("&lt;img");
});

test("un modèle refusé dit sa ligne ; un refus d'image ou de nom se lit par sa clé", () => {
  const markup = renderToStaticMarkup(
    <ImportPreview
      preview={preview({
        refusals: [
          { model: "gamma", line: 12, key: "manifest.type_invalid" },
          { model: "proxy", line: 0, key: "catalog.name_official" },
          { model: "delta", line: 0, key: "catalog.icon_svg" },
        ],
      })}
    />,
  );
  expect(markup).toContain("catalog.import_refused_reading(12|manifest.type_invalid)");
  expect(markup).toContain("catalog.name_official");
  expect(markup).toContain("catalog.icon_svg");
  expect(markup).toContain("catalog.import_nothing");
});
