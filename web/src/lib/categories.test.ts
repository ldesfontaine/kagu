import { describe, expect, it } from "vitest";

import { categories } from "./directory";

// T08-01, R-D6-12 : la liste fermée du front suit celle du serveur
// (`directory.Categories()`), étendue de `files` et `tools`. Le front ne
// recalcule pas la catégorie d'un modèle : il affiche `category_shown`.
// Le test compare à du texte : le type `Category` change avec le code.
describe("categories", () => {
  it("lists the six categories of a service and the two of a model, once each", () => {
    const listed: readonly string[] = categories;
    const wanted = ["web", "sso", "database", "security", "monitoring", "application", "files", "tools"];
    expect([...listed].sort()).toEqual([...wanted].sort());
  });
});
