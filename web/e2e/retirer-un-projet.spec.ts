import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// Retirer un projet (E05-08, R-OBJ-11) : le geste se dit « Retirer », la fenêtre
// de confirmation aussi, et le projet part de la liste. Le projet est créé puis
// retiré ici : les autres parcours comptent les tuiles des données fictives.
test("retirer un projet : le menu, la question et le bouton disent Retirer", async ({ page, findings }) => {
  findings.where = "/projets";
  await page.goto("/projets");
  const created = await page.request.post("/api/directory/projects", { headers: { "Content-Type": "application/json" }, data: { name: "essai-retrait" } });
  expect(created.status(), await created.text()).toBe(201);
  await page.goto("/projets");

  await page.getByRole("button", { name: label("entity.more").replace("%s", "essai-retrait"), exact: true }).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem", { name: label("project.delete"), exact: true })).toBeVisible();
  await expect(menu.getByRole("menuitem", { name: "Supprimer" })).toHaveCount(0);
  await menu.getByRole("menuitem", { name: label("project.delete"), exact: true }).click();

  const dialog = page.locator("dialog[open]");
  await expect(dialog).toContainText(label("project.delete_confirm_none").replace("%s", "essai-retrait"));
  await expect(dialog.getByRole("button", { name: "Supprimer" })).toHaveCount(0);
  await dialog.getByRole("button", { name: label("project.delete"), exact: true }).click();

  await expect(page.locator("dialog[open]")).toHaveCount(0);
  await expect(page.locator("main a.tile-name", { hasText: /^essai-retrait$/ })).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});
