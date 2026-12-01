import { expect, test } from "@playwright/test";

import { label } from "./support/catalog";

// Les captures de HC-COUNTS (docs/projet/refonte-ux/captures/HC-COUNTS-*.png) :
// la tuile des non rangés sur la liste Projets, avant (E2E_PHASE=avant) et
// après (E2E_PHASE=apres) que les compteurs du menu ne lisent plus les
// propositions. Données fictives seulement. Hors `make ci` :
// `E2E_CAPTURES=1 npm run e2e`.
test.skip(process.env.E2E_CAPTURES !== "1", "captures demandées par E2E_CAPTURES=1");

const folder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url);
const phase = process.env.E2E_PHASE === "avant" ? "avant" : "apres";

for (const theme of ["light", "dark"] as const) {
  test(`tuile des non rangés ${phase} ${theme}`, async ({ page }) => {
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.clock.setFixedTime(new Date("2026-09-12T12:00:00Z"));
    await page.goto("/projets");
    const name = label("project.unfiled").split(" ").slice(1).join(" ");
    await expect(page.locator("main a.tile-name", { hasText: name })).toBeVisible();
    await page.screenshot({ path: new URL(`HC-COUNTS-tuile-${phase}-${theme === "light" ? "clair" : "sombre"}.png`, folder).pathname });
  });
}
