import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// La fiche d'une machine (T05-18) sur les données fictives : le sélecteur de
// l'en-tête change de machine en gardant l'onglet. Avec E2E_CAPTURES=1, il
// laisse les captures de la fiche (docs/projet/refonte-ux/captures/T05-18-*.png).

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";

// L'identifiant d'une machine des données fictives, par son nom.
async function machineID(page: Page, name: string): Promise<string> {
  const answer = (await (await page.request.get("/api/machines")).json()) as { machines: { id: string; name: string }[] };
  const found = answer.machines.find((machine) => machine.name === name);
  if (found === undefined) {
    throw new Error(`machine absente des données fictives : ${name}`);
  }
  return found.id;
}

function machineSelect(page: Page) {
  return page.locator(".page-head").getByRole("combobox", { name: label("machine.select") });
}

test("le sélecteur de l'en-tête change de machine et garde l'onglet", async ({ page, findings }) => {
  findings.where = "/machines/local/droits";
  const other = await machineID(page, "vps-paris-1");
  await page.goto("/machines/local/droits");
  await expect(page.getByRole("link", { name: label("tab.rights"), exact: true })).toHaveClass(/active/);
  await machineSelect(page).click();
  await page.getByRole("option", { name: /vps-paris-1/ }).click();
  findings.done.selects++;
  await expect(page).toHaveURL(new RegExp(`/machines/${other}/droits$`));
  await expect(page.locator("h1")).toHaveText("vps-paris-1");
  await expect(page.locator(".breadcrumb [aria-current=page]")).toHaveText("vps-paris-1");
  expect(findings.unknown()).toEqual([]);
});

const shots = [
  { name: "clair", theme: "light", viewport: { width: 1440, height: 900 } },
  { name: "sombre", theme: "dark", viewport: { width: 1440, height: 900 } },
  { name: "1100", theme: "light", viewport: { width: 1100, height: 900 } },
  { name: "390", theme: "light", viewport: { width: 390, height: 844 } },
] as const;

const stage = "apres";

async function openSheet(page: Page, theme: "light" | "dark", viewport: { width: number; height: number }): Promise<void> {
  await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
  await page.clock.setFixedTime(new Date("2026-09-12T12:00:00Z"));
  await page.setViewportSize(viewport);
  await page.goto("/machines/local");
  await expect(page.locator(".stat").nth(3)).toBeVisible();
  await expect(page.locator(".chart").first()).toBeVisible();
  await page.waitForTimeout(300);
}

for (const shot of shots) {
  test(`capture de la fiche machine, ${shot.name}`, async ({ page }) => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
    await openSheet(page, shot.theme, shot.viewport);
    await page.screenshot({ path: `${captureFolder}T05-18-fiche-machine-${stage}-${shot.name}.png`, fullPage: true });
  });
}

test("capture de la fiche machine, sélecteur ouvert", async ({ page }) => {
  test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
  await openSheet(page, "light", { width: 1440, height: 900 });
  await machineSelect(page).click();
  await expect(page.getByRole("listbox")).toBeVisible();
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${captureFolder}T05-18-fiche-machine-${stage}-selecteur-ouvert.png` });
});
