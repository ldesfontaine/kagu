import { test as plain, type Locator, type Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// La carte « À traiter » de l'accueil (T05-19, G1 R-G1-11) sur les données
// fictives (e2e_attention_test.go) : une demande de suppression de vps-neuve,
// vps-neuve hors ligne sans aucun signe de vie, vps-paris-1 hors ligne avec son
// alerte machine_lost (une seule ligne, QA-32), relais-sud en ligne (absente),
// une sonde dont la migration a retiré le mot de passe. La carte rend les
// lignes de GET /api/attention telles quelles ; chaque lien mène à l'écran du
// geste ; vide, elle le dit ; une lecture en échec dit l'erreur ; la liste se
// relit en direct quand une machine cesse de répondre.
// Avec E2E_CAPTURES=1, il laisse les captures de l'accueil.

interface ServedLine {
  kind: string;
  object: { type: string; id: string; name: string };
  screen: string;
}

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";
const scenePath = "/__e2e/attention-scene";

async function servedLines(page: Page): Promise<ServedLine[]> {
  const answer = await page.request.get("/api/attention");
  expect(answer.status()).toBe(200);
  return ((await answer.json()) as { lines: ServedLine[] }).lines;
}

async function alertID(page: Page, kind: string): Promise<number> {
  const answer = (await (await page.request.get("/api/alerts")).json()) as { alerts: { id: number; kind: string }[] };
  const found = answer.alerts.find((alert) => alert.kind === kind);
  expect(found, `une alerte ${kind} ouverte dans les données fictives`).toBeDefined();
  return found?.id ?? 0;
}

function attentionCard(page: Page): Locator {
  return page.locator("section.card", { has: page.locator(".card-t").getByText(label("attention.title"), { exact: true }) });
}

// Ce que la carte montre, ligne par ligne : le libellé du genre, le nom de
// l'objet et l'adresse du lien.
async function shownLines(card: Locator): Promise<string[]> {
  return card.locator(".row").evaluateAll((rows) =>
    rows.map((row) => {
      const link = row.querySelector(".txt a");
      const name = row.querySelector(".txt > span");
      return `${link?.textContent ?? ""} | ${name?.textContent ?? ""} | ${link?.getAttribute("href") ?? ""}`;
    }),
  );
}

function expected(lines: ServedLine[]): string[] {
  return lines.map((line) => `${label(`attention.kind_${line.kind}`)} | ${line.object.name} | ${line.screen}`);
}

async function playScene(page: Page, scene: "disconnect" | "reconnect"): Promise<void> {
  const answer = await page.request.post(scenePath, { data: { scene } });
  expect(answer.status(), `scène ${scene}`).toBe(204);
}

test("« À traiter » : les lignes du serveur, dans son ordre, une par sujet", async ({ page, findings }) => {
  findings.where = "/ (À traiter)";
  const lines = await servedLines(page);
  const lostAlert = await alertID(page, "machine_lost");
  const passwordAlert = await alertID(page, "probe_password_removed");
  const machines = (await (await page.request.get("/api/machines")).json()) as { machines: { id: string; name: string; online: boolean; last_seen_at: string | null }[] };
  const byName = (name: string) => machines.machines.find((machine) => machine.name === name);

  // Le jeu est celui annoncé : vps-neuve n'a jamais répondu, relais-sud répond.
  expect(byName("vps-neuve")?.last_seen_at ?? null).toBeNull();
  expect(byName("relais-sud")?.online).toBe(true);
  const subjects = lines.map((line) => `${line.kind} ${line.object.name}`);
  expect(subjects).toContain("request_pending vps-neuve");
  expect(subjects).toContain("machine_offline vps-neuve");
  expect(subjects).toContain("machine_offline vps-paris-1");
  expect(lines.filter((line) => line.screen === `/alertes/alerte/${passwordAlert}`)).toHaveLength(1);
  // QA-32 : l'alerte machine_lost n'a pas de ligne, sa machine en a une seule
  // sous machine_offline ; la machine qui répond n'en a aucune.
  expect(lines.filter((line) => line.screen === `/alertes/alerte/${lostAlert}`)).toEqual([]);
  expect(lines.filter((line) => line.object.name === "relais-sud")).toEqual([]);

  await page.goto("/");
  const card = attentionCard(page);
  await expect(card.locator(".row")).toHaveCount(lines.length);
  expect(await shownLines(card)).toEqual(expected(lines));
  await expect(card).not.toContainText(label("attention.empty"));
  findings.screens.push("/");
  expect(findings.unknown()).toEqual([]);
});

test("« À traiter » : chaque lien mène à l'écran du geste", async ({ page, findings }) => {
  findings.where = "/ (liens de À traiter)";
  const lines = await servedLines(page);
  const passwordAlert = await alertID(page, "probe_password_removed");
  const fresh = lines.find((line) => line.kind === "machine_offline" && line.object.name === "vps-neuve");
  expect(fresh).toBeDefined();
  const row = (page: Page, kind: string, name: string) =>
    attentionCard(page).locator(".row").filter({ has: page.locator(".txt a", { hasText: label(`attention.kind_${kind}`) }) }).filter({ hasText: name });

  // La demande : sa carte, sur l'accueil, où elle se confirme.
  await page.goto("/");
  await row(page, "request_pending", "vps-neuve").locator(".txt a").click();
  await expect(page).toHaveURL(/\/$/);
  await expect(page.locator("section.card", { has: page.locator(".card-t").getByText(label("verb_request.title"), { exact: true }) })).toContainText("vps-neuve");

  // La machine : sa fiche.
  await row(page, "machine_offline", "vps-neuve").locator(".txt a").click();
  await expect(page).toHaveURL(new RegExp(`/machines/${fresh?.object.id ?? "absente"}$`));
  await expect(page.locator("main h1")).toHaveText("vps-neuve");

  // L'alerte : sa fiche, celle du mot de passe retiré.
  await page.goto("/");
  await row(page, "alert_open", "webdav photos").locator(".txt a").click();
  await expect(page).toHaveURL(new RegExp(`/alertes/alerte/${passwordAlert}$`));
  await expect(page.locator("main h1")).toHaveText(label("alert.fact_probe_password_removed"));
  await expect(page.locator("main")).toContainText("webdav photos");
  findings.screens.push("/", "/machines/…", "/alertes/alerte/…");
  expect(findings.unknown()).toEqual([]);
});

test("« À traiter » vide : « Rien ne t'attend. »", async ({ page, findings }) => {
  findings.where = "/ (À traiter vide)";
  await page.route("**/api/attention", (route) => route.fulfill({ json: { lines: [] } }));
  await page.goto("/");
  const card = attentionCard(page);
  await expect(card).toContainText(label("attention.empty"));
  await expect(card.locator(".row")).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

// La lecture qui échoue est voulue : le parcours sans registre d'anomalies.
plain("« À traiter » en échec : l'erreur, jamais « Rien ne t'attend. »", async ({ page }) => {
  await page.route("**/api/attention", (route) => route.fulfill({ status: 500, json: { error: "internal" } }));
  await page.goto("/");
  const card = attentionCard(page);
  await expect(card).toContainText(label("error.internal"));
  await expect(card).not.toContainText(label("attention.empty"));
  await expect(card.locator(".row")).toHaveCount(0);
});

test("« À traiter » se relit en direct quand une machine cesse de répondre", async ({ page, findings }) => {
  findings.where = "/ (À traiter en direct)";
  await page.goto("/");
  const card = attentionCard(page);
  const relay = card.locator(".row").filter({ hasText: "relais-sud" });
  await expect(card.locator(".row").first()).toBeVisible();
  await expect(relay).toHaveCount(0);
  // Une marque posée dans la page : elle disparaîtrait avec un rechargement.
  await page.evaluate(() => Object.assign(window, { attentionMark: true }));
  try {
    await playScene(page, "disconnect");
    await expect(relay).toHaveCount(1);
    await expect(relay.locator(".txt a")).toHaveText(label("attention.kind_machine_offline"));
    expect(await page.evaluate(() => (window as { attentionMark?: boolean }).attentionMark)).toBe(true);
    expect(await shownLines(card)).toEqual(expected(await servedLines(page)));
  } finally {
    await playScene(page, "reconnect");
  }
  await expect(relay).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

const formats = [
  { name: "ordinateur", viewport: { width: 1280, height: 900 } },
  { name: "telephone", viewport: { width: 390, height: 844 } },
] as const;

for (const theme of ["light", "dark"] as const) {
  for (const format of formats) {
    test(`capture de l'accueil, ${format.name}, ${theme}`, async ({ page, findings }) => {
      test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
      findings.where = "/ (capture)";
      await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
      // Six minutes après l'heure figée des données fictives : « il y a 6 min ».
      await page.clock.setFixedTime(new Date("2026-09-12T12:06:00Z"));
      await page.setViewportSize(format.viewport);
      await page.goto("/");
      const card = attentionCard(page);
      await expect(card.locator(".row").first()).toBeVisible();
      // Le haut de la carte sous l'en-tête collant du téléphone, son titre visible.
      await card.evaluate((element) => window.scrollTo(0, element.getBoundingClientRect().top + window.scrollY - 72));
      await page.screenshot({ path: `${captureFolder}T05-19-accueil-a-traiter-${format.name}-${theme === "light" ? "clair" : "sombre"}.png` });
      expect(findings.unknown()).toEqual([]);
    });
  }
}
