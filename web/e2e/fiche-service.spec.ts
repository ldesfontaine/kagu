import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// La fiche d'un service (HC-E0511, 06 §4.6) sur les données fictives : avec
// E2E_CAPTURES=1, il laisse ses captures en clair, en sombre et à 390 px,
// et celles du journal à 390 px (docs/projet/refonte-ux/captures/HC-E0511-*.png).
// Le serveur fictif n'a pas d'agent qui lise un journal : les lignes du
// journal sont posées ici, par la route du flux, des données d'exemple.

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";
const stage = "apres";

const sampleLines = [
  { at: "2026-09-12T11:58:01Z", stream: "stdout", text: "Configuring Redis as session handler" },
  { at: "2026-09-12T11:58:02Z", stream: "stdout", text: "AH00558: apache2: Could not reliably determine the server's fully qualified domain name, using 172.18.0.3. Set the 'ServerName' directive globally to suppress this message" },
  { at: "2026-09-12T11:58:02Z", stream: "stderr", text: "[core:notice] [pid 1] AH00094: Command line: 'apache2 -D FOREGROUND'" },
  { at: "2026-09-12T11:59:40Z", stream: "stdout", text: '192.0.2.10 - - [12/Sep/2026:11:59:40 +0000] "PROPFIND /remote.php/dav/files/admin/ HTTP/1.1" 207 1342 "-" "Mozilla/5.0 (Linux) mirall/3.13.2"' },
  { at: "2026-09-12T12:00:00Z", stream: "stdout", text: "Running cron job OCA\\Files\\BackgroundJob\\ScanFiles" },
];

async function stubLogs(page: Page): Promise<void> {
  const body = sampleLines.map((line) => `event: line\ndata: ${JSON.stringify(line)}\n\n`).join("");
  await page.route(/\/api\/containers\/[^/]+\/logs\/stream/, (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body }));
  await page.route(/\/api\/containers\/[^/]+\/logs\?/, (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ lines: sampleLines }) }));
  // Le journal ne s'ouvre que si l'agent de la machine répond : la machine
  // fictive est dite en ligne, pour la capture.
  await page.route(/\/api\/machines$/, async (route) => {
    const response = await route.fetch();
    const answer = (await response.json()) as { machines: { online: boolean }[] };
    answer.machines = answer.machines.map((machine) => ({ ...machine, online: true }));
    await route.fulfill({ response, json: answer });
  });
}

async function serviceID(page: Page, name: string): Promise<string> {
  const answer = (await (await page.request.get("/api/directory/services")).json()) as { services: { id: string; name: string }[] };
  const found = answer.services.find((service) => service.name === name);
  if (found === undefined) {
    throw new Error(`service absent des données fictives : ${name}`);
  }
  return found.id;
}

async function prepare(page: Page, theme: "light" | "dark", viewport: { width: number; height: number }): Promise<string> {
  await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
  await page.clock.setFixedTime(new Date("2026-09-12T12:00:00Z"));
  await page.setViewportSize(viewport);
  await stubLogs(page);
  return serviceID(page, "nextcloud");
}

const shots = [
  { name: "clair", theme: "light", viewport: { width: 1440, height: 900 } },
  { name: "sombre", theme: "dark", viewport: { width: 1440, height: 900 } },
  { name: "390", theme: "light", viewport: { width: 390, height: 844 } },
  { name: "390-sombre", theme: "dark", viewport: { width: 390, height: 844 } },
] as const;

for (const shot of shots) {
  test(`capture de la fiche service, ${shot.name}`, async ({ page }) => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
    const id = await prepare(page, shot.theme, shot.viewport);
    await page.goto(`/services/annuaire/${id}`);
    await expect(page.getByRole("heading", { name: "nextcloud", exact: true })).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${captureFolder}HC-E0511-fiche-service-${stage}-${shot.name}.png`, fullPage: true });
  });
}

// Le journal se lit à 390 px (E05-11) : l'onglet Journaux de la fiche, la
// page ne défile pas de côté, et chaque ligne prend toute la largeur du
// journal au lieu d'une colonne à côté de l'heure.
test("le journal d'un service se lit à 390 px", async ({ page, findings }) => {
  findings.where = "/services/annuaire/<nextcloud>/journaux (390 px)";
  const id = await prepare(page, "light", { width: 390, height: 844 });
  await page.goto(`/services/annuaire/${id}`);
  await page.getByRole("link", { name: label("tab.logs"), exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/services/annuaire/${id}/journaux$`));
  const text = page.locator(".log-text").first();
  await expect(text).toBeVisible();
  const pane = await page.locator(".logs-pane").boundingBox();
  const line = await text.boundingBox();
  expect(pane !== null && line !== null && line.width >= pane.width * 0.8).toBe(true);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
  findings.screens.push(findings.where);
  expect(findings.unknown()).toEqual([]);
});

for (const theme of ["light", "dark"] as const) {
  test(`capture du journal à 390 px, ${theme}`, async ({ page }) => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
    const id = await prepare(page, theme, { width: 390, height: 844 });
    await page.goto(`/services/annuaire/${id}/journaux`);
    await expect(page.locator(".log-line").first()).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${captureFolder}HC-E0511-journal-${stage}-390-${theme === "light" ? "clair" : "sombre"}.png`, fullPage: true });
  });
}
