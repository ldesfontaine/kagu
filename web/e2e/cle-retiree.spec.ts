import { mkdirSync } from "node:fs";

import type { Locator, Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// HC-945 (ARB-13 Q5) : une version de secours retire une clé de signature des
// versions (R-B2-10). La scène importe, par la vraie bibliothèque, une version
// signée par la clé de secours ; la veille lit la note de l'état. L'alerte
// release_key_retired paraît dans « À traiter » de l'accueil et dans Paramètres
// › À propos, avec la clé retirée (identifiant court) et la date ; la lire la
// retire du compteur rouge, pas de la liste (décision de Lucas, 30/11/2026).
// Avec E2E_CAPTURES=1, il laisse les captures HC-945-*, claires et sombres.

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";
const scenePath = "/__e2e/release-key-scene";
const kind = "release_key_retired";

interface ServedAlert {
  id: number;
  kind: string;
  object: { name: string };
  details: { target?: string };
  opened_at: string;
  acknowledged_at: string | null;
}

async function playScene(page: Page, scene: "remedy" | "reset"): Promise<void> {
  const answer = await page.request.post(scenePath, { data: { scene } });
  expect(answer.status(), `scène ${scene}`).toBe(204);
}

async function servedAlerts(page: Page): Promise<{ alerts: ServedAlert[]; unacknowledged: number }> {
  const answer = (await (await page.request.get("/api/alerts")).json()) as { alerts: ServedAlert[]; counts: { unacknowledged: number } };
  return { alerts: answer.alerts.filter((alert) => alert.kind === kind), unacknowledged: answer.counts.unacknowledged };
}

async function attentionAlertLines(page: Page): Promise<{ alert_kind?: string; object: { name: string } }[]> {
  const answer = (await (await page.request.get("/api/attention")).json()) as { groups: { lines: { alert_kind?: string; object: { name: string } }[] }[] };
  return answer.groups.flatMap((group) => group.lines).filter((line) => line.alert_kind === kind);
}

// Le jour de l'alerte, tel que la page le lit : AAAA-MM-JJ, heure locale.
async function shownDay(page: Page, at: string): Promise<string> {
  return page.evaluate((instant) => {
    const date = new Date(instant);
    const pad = (value: number) => String(value).padStart(2, "0");
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  }, at);
}

function attentionCard(page: Page): Locator {
  return page.locator("section.card", { has: page.locator(".card-t").getByText(label("attention.title"), { exact: true }) });
}

function aboutRow(page: Page): Locator {
  return page.locator("#a-propos .alert-row").filter({ hasText: label(`alert.fact_${kind}`) });
}

async function shoot(page: Page, name: string, theme: string, target: Locator): Promise<void> {
  mkdirSync(captureFolder, { recursive: true });
  await target.scrollIntoViewIfNeeded();
  await page.waitForTimeout(400);
  await page.screenshot({ path: `${captureFolder}HC-945-${name}-${theme === "light" ? "clair" : "sombre"}.png` });
}

// Les autres parcours ne doivent ni voir l'alerte ni compter la clé.
test.afterAll(async ({ playwright, baseURL }) => {
  expect(baseURL).toBeDefined();
  const context = await playwright.request.newContext({ baseURL: baseURL ?? "" });
  const answer = await context.post(scenePath, { data: { scene: "reset" } });
  expect(answer.status(), "scène reset").toBe(204);
  await context.dispose();
});

// Les captures d'abord : l'alerte y est encore non lue.
for (const theme of ["light", "dark"]) {
  test(`capture, ${theme}`, async ({ page, findings }) => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
    findings.where = "/ (capture)";
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
    await page.setViewportSize({ width: 1280, height: 900 });
    await playScene(page, "remedy");
    await page.goto("/");
    await attentionCard(page).locator("details.fold", { has: page.locator("summary", { hasText: label("attention.kind_alert_open") }) }).locator("summary").click();
    await shoot(page, "accueil", theme, attentionCard(page).locator(".row", { hasText: label(`alert.kind_${kind}`) }).first());
    await page.goto("/parametres#a-propos");
    await shoot(page, "a-propos", theme, aboutRow(page));
    expect(findings.unknown()).toEqual([]);
  });
}

test("une version de secours retire une clé : l'alerte paraît sur l'accueil et dans À propos, nomme la clé et le jour ; la lire la sort du compteur seulement", async ({ page, findings }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.addInitScript(() => localStorage.setItem("theme", "light"));

  // Avant la version de secours : aucune alerte, aucune ligne (les captures
  // ont pu la jouer : on rend d'abord les données fictives).
  await playScene(page, "reset");
  expect((await servedAlerts(page)).alerts).toEqual([]);
  expect(await attentionAlertLines(page)).toEqual([]);
  await page.goto("/parametres#a-propos");
  await expect(page.locator("#a-propos")).toBeVisible();
  await expect(aboutRow(page)).toHaveCount(0);

  await playScene(page, "remedy");
  const before = await servedAlerts(page);
  expect(before.alerts).toHaveLength(1);
  const retired = before.alerts[0];
  expect(retired?.details.target).toMatch(/^[0-9A-F]{16}$/);
  expect(retired?.acknowledged_at).toBeNull();
  const key = retired?.details.target ?? "";
  const day = await shownDay(page, retired?.opened_at ?? "");

  // L'accueil : « À traiter » a la ligne, sous « Alertes ouvertes », par son
  // titre puis la clé retirée.
  findings.where = "/ (À traiter)";
  await page.goto("/");
  const group = attentionCard(page).locator("details.fold", { has: page.locator("summary", { hasText: label("attention.kind_alert_open") }) });
  await group.locator("summary").click();
  const line = group.locator(".row", { hasText: key });
  await expect(line.locator(".txt a")).toHaveText(label(`alert.kind_${kind}`));
  expect((await attentionAlertLines(page)).map((served) => served.object.name)).toEqual([key]);
  findings.screens.push("/");

  // Paramètres › À propos : la même alerte, avec la clé et le jour dans sa cause.
  findings.where = "/parametres#a-propos";
  await page.goto("/parametres#a-propos");
  const row = aboutRow(page);
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(key);
  await expect(row).toContainText(day);
  await expect(row.locator(".alert-fact")).toHaveClass(/unread/);
  findings.screens.push("/parametres");

  // La lire : elle sort du compteur rouge, elle reste ouverte et dans la liste.
  await page.goto("/parametres#a-propos");
  await aboutRow(page).getByRole("button", { name: label("action.more") }).click();
  await page.getByRole("menuitem", { name: label("alert.acknowledge") }).click();
  await expect(aboutRow(page).locator(".alert-fact")).not.toHaveClass(/unread/);
  const after = await servedAlerts(page);
  expect(after.unacknowledged).toBe(before.unacknowledged - 1);
  expect(after.alerts).toHaveLength(1);
  expect(after.alerts[0]?.acknowledged_at).not.toBeNull();
  expect(await attentionAlertLines(page)).toHaveLength(1);
  await page.goto("/");
  const stillThere = attentionCard(page).locator("details.fold", { has: page.locator("summary", { hasText: label("attention.kind_alert_open") }) });
  await stillThere.locator("summary").click();
  await expect(stillThere.locator(".row", { hasText: key })).toBeVisible();

  // La veille relit la note chaque minute : la même clé ne rouvre rien.
  await playScene(page, "remedy");
  const again = await servedAlerts(page);
  expect(again.alerts).toHaveLength(1);
  expect(again.alerts[0]?.acknowledged_at).not.toBeNull();
  expect(findings.unknown()).toEqual([]);
});
