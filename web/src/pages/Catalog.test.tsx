import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { CatalogList, CatalogModel } from "../api/catalog";
import { CatalogPage } from "./Catalog";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

let list: CatalogList = { categories: [], models: [] };

vi.mock("../api/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/catalog")>()),
  useCatalog: () => ({ data: list, error: null, reload: () => {} }),
}));

function model(over: Partial<CatalogModel>): CatalogModel {
  return { name: "nextcloud", version: 5, title: "Nextcloud", summary: "Vos fichiers.", category: "files", nature: "application", source: "release", icon: "", ...over };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <CatalogPage />
    </MemoryRouter>,
  );
}

// La grille : une carte par modèle, « officiel » ou « importé », le filtre des
// catégories que l'API rend, avec le compte de chacune.
test("la grille montre une carte par modèle et le filtre rendu par l'API", () => {
  list = {
    categories: ["files", "web", "tools", "security"],
    models: [model({}), model({ name: "mon-outil", title: "Mon outil", category: "tools", source: "import" })],
  };
  const page = render();
  expect(page).toContain("Nextcloud");
  expect(page).toContain("catalog.source_release");
  expect(page).toContain("Mon outil");
  expect(page).toContain("catalog.source_import");
  expect(page).toContain("/catalogue/mon-outil");
  expect(page).toContain("catalog.filter_all");
  for (const category of ["files", "web", "tools", "security"]) {
    expect(page).toContain(`directory.category_${category}`);
  }
  expect(page).not.toContain("directory.category_sso");
});

// Un modèle importé est un texte de tiers : son titre et son résumé sortent en
// texte, jamais en HTML.
test("le titre d'un modèle importé s'affiche en texte brut", () => {
  list = { categories: ["tools"], models: [model({ source: "import", title: "<img src=x onerror=alert(1)>", summary: "<b>gras</b>" })] };
  const page = render();
  expect(page).not.toContain("<img src=x");
  expect(page).not.toContain("<b>gras</b>");
  expect(page).toContain("&lt;img src=x onerror=alert(1)&gt;");
});

// Une carte importée : la pastille « importé », ses textes en brut, et rien
// qui la fasse passer pour officielle.
test("une carte importée porte la pastille importé et ses textes en brut", () => {
  list = { categories: ["tools"], models: [model({ name: "mon-outil", source: "import", category: "tools", title: "Mon <i>outil</i>", summary: "Un <a href=\"x\">lien</a>" })] };
  const page = render();
  expect(page).toContain("catalog.source_import");
  expect(page).not.toContain("catalog.source_release");
  expect(page).not.toContain("<i>outil</i>");
  expect(page).not.toContain("<a href");
  expect(page).toContain("Mon &lt;i&gt;outil&lt;/i&gt;");
});

test("un catalogue vide dit d'où viennent les modèles", () => {
  list = { categories: ["files", "web", "tools", "security"], models: [] };
  expect(render()).toContain("catalog.empty");
});
