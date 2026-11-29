import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// L'accueil (T05-20, 06 §4.3, DS 03b) sur les données fictives : la bande de
// chiffres en tête, sans aucun libellé coupé de 390 à 1920 px ; six tuiles sur
// une rangée à partir de 1260 px de contenu, sinon trois, deux sur un
// téléphone ; « Premiers pas » rend GET /api/first-steps tel quel ; « Ce qui
// tourne » suit « À traiter ».
// Avec E2E_CAPTURES=1, il laisse les captures de l'accueil aux trois largeurs.

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";

const widths = [
  { width: 390, columns: 2 },
  { width: 1440, columns: 3 },
  { width: 1920, columns: 6 },
] as const;

// Ce qui dépasse de sa boîte en largeur dans la bande : un texte coupé (points
// de suspension ou débordement caché), ou une tuile plus large que sa colonne.
// La hauteur ne se mesure pas : le chiffre a un interligne de 1,1, ses jambages
// débordent sans que rien ne soit caché.
async function clippedInBand(page: Page): Promise<string[]> {
  return page.locator(".overview-stats").evaluate((band) => {
    const found: string[] = [];
    for (const element of band.querySelectorAll<HTMLElement>(".stat-link, .card, .label span, .stat-value, .foot, .pill")) {
      if (element.scrollWidth > element.clientWidth + 1) {
        found.push(`${element.className} « ${element.textContent ?? ""} » ${element.scrollWidth}>${element.clientWidth}`);
      }
    }
    return found;
  });
}

// Le nombre de tuiles sur la première rangée de la bande.
async function firstRow(page: Page): Promise<number> {
  return page.locator(".overview-stats > *").evaluateAll((tiles) => {
    const top = tiles[0]?.getBoundingClientRect().top ?? 0;
    return tiles.filter((tile) => Math.abs(tile.getBoundingClientRect().top - top) < 2).length;
  });
}

for (const { width, columns } of widths) {
  test(`accueil à ${width} px : la bande en tête, rien de coupé, ${columns} par rangée`, async ({ page, findings }) => {
    findings.where = `/ (${width} px)`;
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/");
    const band = page.locator(".overview-stats");
    await expect(band.locator("a.stat-link").first()).toBeVisible();
    await expect(band.locator(".stat-value").first()).not.toHaveText("–");
    expect(await clippedInBand(page)).toEqual([]);
    expect(await firstRow(page)).toBe(columns);
    findings.screens.push("/");
    expect(findings.unknown()).toEqual([]);
  });
}

test("« Premiers pas » rend GET /api/first-steps, puis « À traiter » et « Ce qui tourne »", async ({ page, findings }) => {
  findings.where = "/ (premiers pas)";
  const answer = await page.request.get("/api/first-steps");
  expect(answer.status()).toBe(200);
  const served = ((await answer.json()) as { steps: { step: string; done: boolean; screen: string }[] }).steps;
  await page.goto("/");
  const card = page.locator("section.card", { has: page.locator(".card-t").getByText(label("home.first_steps"), { exact: true }) });
  if (served.length === 0) {
    await expect(card).toHaveCount(0);
  } else {
    await expect(card.locator(".checklist-item > label")).toHaveText(served.map((line) => label(`home.step_${line.step}`)));
    await expect(card.locator(".checklist-item.done")).toHaveCount(served.filter((line) => line.done).length);
    for (const line of served.filter((candidate) => !candidate.done)) {
      await expect(card.locator(`.checklist-body a[href="${line.screen}"]`)).toHaveCount(1);
    }
  }
  const titles = page.locator(".overview-page").getByText(new RegExp(`^(${label("attention.title")}|${label("home.running")})$`));
  await expect(titles).toHaveText([label("attention.title"), label("home.running")]);
  await expect(page.locator(".overview-block .tile").first()).toBeVisible();
  expect(findings.unknown()).toEqual([]);
});

for (const theme of ["light", "dark"] as const) {
  for (const { width } of widths) {
    test(`capture de l'accueil, ${width} px, ${theme}`, async ({ page, findings }) => {
      test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
      findings.where = "/ (capture)";
      await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
      await page.clock.setFixedTime(new Date("2026-09-12T12:06:00Z"));
      await page.setViewportSize({ width, height: 1000 });
      await page.goto("/");
      await expect(page.locator(".overview-stats a.stat-link").first()).toBeVisible();
      await expect(page.locator(".overview-stats .stat-value").first()).not.toHaveText("–");
      await page.waitForTimeout(300);
      const name = `T05-20-accueil-${width}-${theme === "light" ? "clair" : "sombre"}.png`;
      await page.screenshot({ path: `${captureFolder}${name}`, fullPage: true });
      expect(findings.unknown()).toEqual([]);
    });
  }
}
