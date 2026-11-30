import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// FIX-E0511 : la fiche d'un service (06 §4.6) sur les données fictives : la
// bande de faits, les onglets Vue et Journaux, le journal lisible à 390 px.
// Avec E2E_CAPTURES=1, elle laisse les captures à 390 et 1440 px
// (docs/projet/refonte-ux/captures/FIX-E0511-*.png).

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";

// recettes : deux conteneurs sur une machine en ligne, de quoi choisir et lire un journal.
async function openService(page: Page, width: number, name = "recettes"): Promise<void> {
  await page.setViewportSize({ width, height: width < 600 ? 844 : 900 });
  await page.goto("/services");
  await page.locator("main").getByRole("link", { name: new RegExp(`^${name}(\\s|$)`) }).first().click();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
}

// Le serveur de démonstration n'a pas d'agent qui sert un flux : le journal lui
// est donné ici, quelques lignes puis la fin, dont une longue comme celles d'un vrai conteneur.
async function serveLogs(page: Page): Promise<void> {
  const lines = [
    { at: "2026-09-12T11:58:01Z", stream: "stdout", text: "listening on :8080" },
    { at: "2026-09-12T11:58:07Z", stream: "stderr", text: "warn: cache cold, rebuilding the index for 4 collections (this can take a moment on a small machine)" },
    { at: "2026-09-12T11:59:30Z", stream: "stdout", text: "GET /api/recipes?limit=20 200 12ms" },
  ];
  const body = lines.map((line) => `event: line\ndata: ${JSON.stringify(line)}\n\n`).join("") + "event: end\ndata: {}\n\n";
  await page.route("**/logs/stream**", (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body }));
}

async function pageOverflow(page: Page): Promise<number> {
  return page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
}

for (const width of [1440, 390]) {
  test(`TestR_G_19_ServiceSheetTabs : bande de faits et onglets à ${width} px`, async ({ page, findings }) => {
    findings.where = `/services/annuaire/recettes (${width} px)`;
    await serveLogs(page);
    await openService(page, width);

    const facts = page.locator(".fact-strip .stat");
    await expect(facts).toHaveCount(4);
    for (const [index, key] of ["directory.fact_address", "directory.fact_version", "directory.fact_memory", "directory.fact_backup"].entries()) {
      await expect(facts.nth(index)).toContainText(label(key));
    }

    const tabs = page.locator("nav.tabs");
    await expect(tabs.getByRole("link", { name: label("directory.tab_view"), exact: true })).toHaveClass(/active/);
    // Journaux : dès qu'un conteneur existe ; la Vue garde la colonne de faits.
    await tabs.getByRole("link", { name: label("tab.logs"), exact: true }).click();
    await expect(page).toHaveURL(/\/services\/annuaire\/[^/]+\/journaux$/);
    await expect(page.locator(".logs")).toBeVisible();
    await expect(page.locator(".service-aside")).toHaveCount(0);
    await expect(page.getByRole("radiogroup", { name: label("directory.logs_container") }).getByRole("radio")).toHaveCount(2);
    await expect(tabs.getByRole("link", { name: label("tab.logs"), exact: true })).toHaveClass(/active/);

    // Le journal ne déborde pas : l'heure passe au-dessus du texte sur téléphone.
    expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
    const line = page.locator(".log-line").first();
    await expect(line).toBeVisible();
    if (width < 520) {
      const at = await line.locator(".log-at").boundingBox();
      const text = await line.locator(".log-text").boundingBox();
      expect(at !== null && text !== null && at.y + at.height <= text.y + 1).toBe(true);
    }

    await tabs.getByRole("link", { name: label("directory.tab_view"), exact: true }).click();
    await expect(page.locator(".service-aside")).toBeVisible();
    expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
    findings.screens.push(`/services/annuaire/recettes (${width} px)`);
    expect(findings.unknown()).toEqual([]);
  });
}

for (const shot of [
  { name: "1440", width: 1440 },
  { name: "390", width: 390 },
]) {
  test(`capture de la fiche service, ${shot.name}`, async ({ page }) => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
    await page.clock.setFixedTime(new Date("2026-09-12T12:00:00Z"));
    await serveLogs(page);
    await openService(page, shot.width);
    await expect(page.locator(".fact-strip .stat")).toHaveCount(4);
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${captureFolder}FIX-E0511-fiche-service-vue-${shot.name}.png`, fullPage: true });
    await page.locator("nav.tabs").getByRole("link", { name: label("tab.logs"), exact: true }).click();
    await expect(page.locator(".log-line").first()).toBeVisible();
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${captureFolder}FIX-E0511-fiche-service-journaux-${shot.name}.png`, fullPage: true });
  });
}
