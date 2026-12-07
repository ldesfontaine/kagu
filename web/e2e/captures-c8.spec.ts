import { expect, test } from "@playwright/test";

import { label } from "./support/catalog";

// La capture de C8 (docs/projet/refonte-ux/captures/C8-propositions-question-*.png) :
// la question des propositions pour une image d'un registre local, avec le
// nom du service en texte courant. Les données fictives portent le projet
// Compose « essai » (service app, image 127.0.0.1:5000/essai/app:1.0). Hors
// `make ci` : `E2E_CAPTURES=1 npm run e2e`.
test.skip(process.env.E2E_CAPTURES !== "1", "captures demandées par E2E_CAPTURES=1");

for (const theme of ["light", "dark"] as const) {
  test(`question du registre local ${theme}`, async ({ page }) => {
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/services");
    const proposals = page.locator("main table:not(:has(tr.svc-project))").first();
    const row = proposals.locator("tr", { hasText: "Projet Compose essai" });
    await row.getByRole("button", { name: label("gap.accept"), exact: true }).click();
    const question = page.getByRole("group", { name: label("directory.registry_local_question") });
    await expect(question).toBeVisible();
    const folder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url);
    await page.screenshot({ path: new URL(`C8-propositions-question-${theme === "light" ? "clair" : "sombre"}.png`, folder).pathname });
  });
}
