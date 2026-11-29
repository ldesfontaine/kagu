import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// E05-10, R-C1-14 : la page « docs » a gardé à la mise à jour les composants
// qu'elle montrait (figés par la migration des environnements). Disponibilité
// › Pages › docs le dit et offre « Revenir aux composants automatiques » ; le
// geste confirmé, la page montre un composant par service du projet (bookstack).
// Avec E2E_CAPTURES=1, il laisse la capture de la page figée
// (docs/projet/refonte-ux/captures/E05-10-*.png).

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";

test("une page figée le dit, et revient aux composants automatiques", async ({ page, findings }) => {
  findings.where = "/disponibilite/pages/… (docs)";
  await page.goto("/disponibilite/pages");
  await page.locator("main a.svc", { hasText: /^Documentation$/ }).click();
  await expect(page).toHaveURL(/\/disponibilite\/pages\/prj_[0-9a-f]+$/);

  const note = page.getByText(label("availability.frozen_note").replace("{product}", "Kagu"));
  await expect(note).toBeVisible();
  await expect(page.locator("main tbody tr")).toHaveCount(2);
  await expect(page.locator("main tbody").getByText(label("availability.frozen"))).toHaveCount(2);
  if (capturing) {
    await page.screenshot({ path: `${captureFolder}E05-10-page-figee-clair.png`, fullPage: true, animations: "disabled" });
  }

  await page.getByRole("button", { name: label("availability.back_to_automatic") }).click();
  const dialog = page.locator("dialog[open]");
  await expect(dialog).toContainText(label("availability.back_to_automatic_confirm").replace("%s", "2"));
  await dialog.getByRole("button", { name: label("availability.back_to_automatic") }).click();

  await expect(note).toHaveCount(0);
  await expect(page.getByText(label("availability.implicit_note"))).toBeVisible();
  const rows = page.locator("main tbody tr");
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("bookstack");
  await expect(rows).toContainText(label("availability.implicit"));
  findings.done.screens++;
  expect(findings.unknown()).toEqual([]);
});
