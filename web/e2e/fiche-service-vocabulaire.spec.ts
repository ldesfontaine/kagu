import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// G-17 : sur la fiche d'un service, le mot « Unité » ne s'affiche pas, on écrit
// « Conteneurs ». Même parcours aux deux largeurs : la colonne qui portait
// « Unité » est lue en entier, sans défilement horizontal de la page.
const widths = [1280, 390];

for (const width of widths) {
  test(`fiche d'un service à ${width} px : « Conteneurs », jamais « Unité »`, async ({ page, findings }) => {
    findings.where = `/services/nextcloud (${width} px)`;
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/services");
    await page.locator("main").getByRole("link", { name: /^nextcloud(\s|$)/ }).first().click();
    await expect(page.getByRole("heading", { name: "nextcloud", exact: true })).toBeVisible();

    const card = page.locator("main .card", { has: page.locator(".card-t", { hasText: new RegExp(`^${label("directory.units_title")}$`) }) });
    await expect(card).toBeVisible();
    await expect(card.locator("thead th").first()).toBeVisible();
    // Le mot entier, accent compris : \b ne voit pas « é » comme une lettre.
    expect(await page.locator("main").innerText()).not.toMatch(/\bunit(?:é|e)?s?(?![a-zéè])/i);

    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
    findings.screens.push(`/services/nextcloud (${width} px)`);
    expect(findings.unknown()).toEqual([]);
  });
}
