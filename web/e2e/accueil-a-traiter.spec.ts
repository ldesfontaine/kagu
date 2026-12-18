import { test as plain, type Locator, type Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// La carte « À traiter » de l'accueil (T05-19, G1 R-G1-11) sur les données
// fictives (e2e_attention_test.go) : une demande de suppression de vps-neuve,
// vps-neuve hors ligne sans aucun signe de vie, vps-paris-1 hors ligne avec son
// alerte machine_lost (une seule ligne, QA-32), relais-sud en ligne (absente),
// une sonde dont la migration a retiré le mot de passe, cloud-db (service
// lancé à la main sur vps-paris-1) dont le conteneur est sorti en erreur
// (T06-05 : stopped_by_error, son état par directory.ServiceState). La carte rend les
// groupes de GET /api/attention tels quels, un pli fermé par genre avec son
// compte (décision de Lucas, 29/11/2026) ; un clic déplie les lignes, une
// alerte par son titre ; chaque lien mène à l'écran du geste ; vide, elle le
// dit ; une lecture en échec dit l'erreur ; la liste se relit en direct quand
// une machine cesse de répondre.
// Avec E2E_CAPTURES=1, il laisse les captures de l'accueil.

interface ServedLine {
  kind: string;
  object: { type: string; id: string; name: string };
  screen: string;
  alert_kind?: string;
}

interface ServedGroup {
  kind: string;
  lines: ServedLine[];
}

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";
const scenePath = "/__e2e/attention-scene";

async function servedGroups(page: Page): Promise<ServedGroup[]> {
  const answer = await page.request.get("/api/attention");
  expect(answer.status()).toBe(200);
  return ((await answer.json()) as { groups: ServedGroup[] }).groups;
}

async function servedLines(page: Page): Promise<ServedLine[]> {
  return (await servedGroups(page)).flatMap((group) => group.lines);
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

// Ce que la carte montre, pli par pli : le titre du genre et son compte, puis
// chaque ligne (titre, objet, adresse du lien), le pli ouvert ou non.
async function shownGroups(card: Locator): Promise<string[]> {
  return card.locator("details.fold").evaluateAll((folds) =>
    folds.flatMap((fold) => {
      const summary = fold.querySelector("summary");
      const hint = summary?.querySelector(".fold-hint")?.textContent ?? "";
      const title = (summary?.textContent ?? "").slice(0, (summary?.textContent ?? "").length - hint.length);
      const rows = [...fold.querySelectorAll(".row")].map((row) => {
        const link = row.querySelector(".txt a");
        const name = row.querySelector(".txt > span");
        return `  ${link?.textContent ?? ""} | ${name?.textContent ?? ""} | ${link?.getAttribute("href") ?? ""}`;
      });
      return [`${title} (${hint})`, ...rows];
    }),
  );
}

// Le titre d'une ligne : celui de l'alerte, sinon le nom de l'objet.
function expected(groups: ServedGroup[]): string[] {
  return groups.flatMap((group) => [
    `${label(`attention.kind_${group.kind}`)} (${group.lines.length})`,
    ...group.lines.map((line) =>
      line.alert_kind === undefined ? `  ${line.object.name} |  | ${line.screen}` : `  ${label(`alert.kind_${line.alert_kind}`)} | ${line.object.name} | ${line.screen}`,
    ),
  ]);
}

function fold(page: Page, kind: string): Locator {
  return attentionCard(page).locator("details.fold", { has: page.locator("summary", { hasText: label(`attention.kind_${kind}`) }) });
}

async function playScene(page: Page, scene: "disconnect" | "reconnect"): Promise<void> {
  const answer = await page.request.post(scenePath, { data: { scene } });
  expect(answer.status(), `scène ${scene}`).toBe(204);
}

test("« À traiter » : les groupes du serveur, leur compte et leurs lignes, dans son ordre", async ({ page, findings }) => {
  findings.where = "/ (À traiter)";
  const groups = await servedGroups(page);
  const lines = groups.flatMap((group) => group.lines);
  const lostAlert = await alertID(page, "machine_lost");
  const passwordAlert = await alertID(page, "probe_password_removed");
  const machines = (await (await page.request.get("/api/machines")).json()) as { machines: { id: string; name: string; online: boolean; last_seen_at: string | null }[] };
  const byName = (name: string) => machines.machines.find((machine) => machine.name === name);

  // Le jeu est celui annoncé : vps-neuve n'a jamais répondu, relais-sud répond.
  expect(byName("vps-neuve")?.last_seen_at ?? null).toBeNull();
  expect(byName("relais-sud")?.online).toBe(true);
  // Un groupe par genre, dans l'ordre des genres, chaque ligne sous le sien ;
  // rolled_back : agora, dont la montée vers 1.5 est revenue à 1.4 ;
  // variable_missing : un service dont le relevé de l'agent lui dit une variable manquante (T06-24) ;
  // address_unmigrated : wiki, dont la public_url n'a pas d'adresse (la sienne est ailleurs).
  expect(groups.map((group) => group.kind)).toEqual(["request_pending", "machine_offline", "alert_open", "rolled_back", "stopped_by_error", "variable_missing", "address_unmigrated"]);
  for (const group of groups) {
    expect(group.lines.every((line) => line.kind === group.kind)).toBe(true);
  }
  const subjects = lines.map((line) => `${line.kind} ${line.object.name}`);
  expect(subjects).toContain("request_pending vps-neuve");
  expect(subjects).toContain("machine_offline vps-neuve");
  expect(subjects).toContain("machine_offline vps-paris-1");
  expect(subjects).toContain("rolled_back agora");
  expect(subjects).toContain("stopped_by_error cloud-db");
  expect(lines.filter((line) => line.kind === "stopped_by_error").every((line) => line.object.type === "service" && line.screen.startsWith("/services/annuaire/svc_"))).toBe(true);
  const missing = lines.filter((line) => line.kind === "variable_missing");
  expect(missing.length).toBeGreaterThan(0);
  expect(missing.every((line) => line.object.type === "service" && line.screen.startsWith("/services/"))).toBe(true);
  expect(lines.filter((line) => line.screen === `/alertes/alerte/${passwordAlert}` && line.alert_kind === "probe_password_removed")).toHaveLength(1);
  // QA-32 : l'alerte machine_lost n'a pas de ligne, sa machine en a une seule
  // sous machine_offline ; la machine qui répond n'en a aucune.
  expect(lines.filter((line) => line.screen === `/alertes/alerte/${lostAlert}`)).toEqual([]);
  expect(lines.filter((line) => line.object.name === "relais-sud")).toEqual([]);

  await page.goto("/");
  const card = attentionCard(page);
  await expect(card.locator("details.fold")).toHaveCount(groups.length);
  expect(await shownGroups(card)).toEqual(expected(groups));
  await expect(card).not.toContainText(label("attention.empty"));
  findings.screens.push("/");
  expect(findings.unknown()).toEqual([]);
});

test("« À traiter » : un clic déplie un genre, chaque lien mène à l'écran du geste", async ({ page, findings }) => {
  findings.where = "/ (liens de À traiter)";
  const lines = await servedLines(page);
  const passwordAlert = await alertID(page, "probe_password_removed");
  const fresh = lines.find((line) => line.kind === "machine_offline" && line.object.name === "vps-neuve");
  expect(fresh).toBeDefined();
  const open = async (kind: string): Promise<Locator> => {
    const found = fold(page, kind);
    await expect(found.locator(".row").first()).toBeHidden();
    await found.locator("summary").click();
    await expect(found.locator(".row").first()).toBeVisible();
    return found;
  };

  // La demande : sa carte, sur la page Agents IA, où elle se confirme.
  await page.goto("/");
  await (await open("request_pending")).locator(".row", { hasText: "vps-neuve" }).locator(".txt a").click();
  await expect(page).toHaveURL(/\/agents-ia$/);
  await expect(page.locator("section.card", { has: page.locator(".card-t").getByText(label("verb_request.title"), { exact: true }) })).toContainText("vps-neuve");

  // La machine : sa fiche.
  await page.goto("/");
  await (await open("machine_offline")).locator(".row", { hasText: "vps-neuve" }).locator(".txt a").click();
  await expect(page).toHaveURL(new RegExp(`/machines/${fresh?.object.id ?? "absente"}$`));
  await expect(page.locator("main h1")).toHaveText("vps-neuve");

  // L'alerte, lue par son titre : sa fiche, celle du mot de passe retiré.
  await page.goto("/");
  const alerts = await open("alert_open");
  const password = alerts.locator(".row", { hasText: "webdav photos" });
  await expect(password.locator(".txt a")).toHaveText(label("alert.kind_probe_password_removed"));
  await password.locator(".txt a").click();
  await expect(page).toHaveURL(new RegExp(`/alertes/alerte/${passwordAlert}$`));
  await expect(page.locator("main h1")).toHaveText(label("alert.fact_probe_password_removed"));
  await expect(page.locator("main")).toContainText("webdav photos");
  findings.screens.push("/", "/agents-ia", "/machines/…", "/alertes/alerte/…");
  expect(findings.unknown()).toEqual([]);
});

test("« À traiter » vide : « Rien ne vous attend. »", async ({ page, findings }) => {
  findings.where = "/ (À traiter vide)";
  await page.route("**/api/attention", (route) => route.fulfill({ json: { groups: [] } }));
  await page.goto("/");
  const card = attentionCard(page);
  await expect(card).toContainText(label("attention.empty"));
  await expect(card.locator("details.fold")).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

// La lecture qui échoue est voulue : le parcours sans registre d'anomalies.
plain("« À traiter » en échec : l'erreur, jamais « Rien ne vous attend. »", async ({ page }) => {
  await page.route("**/api/attention", (route) => route.fulfill({ status: 500, json: { error: "internal" } }));
  await page.goto("/");
  const card = attentionCard(page);
  await expect(card).toContainText(label("error.internal"));
  await expect(card).not.toContainText(label("attention.empty"));
  await expect(card.locator("details.fold")).toHaveCount(0);
});

test("« À traiter » se relit en direct quand une machine cesse de répondre", async ({ page, findings }) => {
  findings.where = "/ (À traiter en direct)";
  await page.goto("/");
  const card = attentionCard(page);
  const offline = fold(page, "machine_offline");
  const relay = offline.locator(".row").filter({ hasText: "relais-sud" });
  const before = (await servedGroups(page)).find((group) => group.kind === "machine_offline")?.lines.length ?? 0;
  await expect(offline.locator(".fold-hint")).toHaveText(String(before));
  await offline.locator("summary").click();
  await expect(relay).toHaveCount(0);
  // Une marque posée dans la page : elle disparaîtrait avec un rechargement.
  await page.evaluate(() => Object.assign(window, { attentionMark: true }));
  try {
    await playScene(page, "disconnect");
    await expect(relay).toBeVisible();
    await expect(offline.locator(".fold-hint")).toHaveText(String(before + 1));
    expect(await page.evaluate(() => (window as { attentionMark?: boolean }).attentionMark)).toBe(true);
    expect(await shownGroups(card)).toEqual(expected(await servedGroups(page)));
  } finally {
    await playScene(page, "reconnect");
  }
  await expect(relay).toHaveCount(0);
  await expect(offline.locator(".fold-hint")).toHaveText(String(before));
  expect(findings.unknown()).toEqual([]);
});

const formats = [
  { name: "ordinateur", viewport: { width: 1280, height: 900 } },
  { name: "telephone", viewport: { width: 390, height: 844 } },
] as const;

// Les plis fermés, puis le pli des alertes déplié : le titre de chaque alerte.
for (const theme of ["light", "dark"] as const) {
  for (const format of formats) {
    for (const unfolded of [false, true]) {
      test(`capture de l'accueil, ${format.name}, ${theme}${unfolded ? ", alertes dépliées" : ""}`, async ({ page, findings }) => {
        test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");
        findings.where = "/ (capture)";
        await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
        // Six minutes après l'heure figée des données fictives : « il y a 6 min ».
        await page.clock.setFixedTime(new Date("2026-09-12T12:06:00Z"));
        await page.setViewportSize(format.viewport);
        await page.goto("/");
        const card = attentionCard(page);
        await expect(card.locator("details.fold").first()).toBeVisible();
        if (unfolded) {
          await fold(page, "alert_open").locator("summary").click();
          await expect(fold(page, "alert_open").locator(".row").first()).toBeVisible();
          // Le chevron tourne : la capture attend la fin de sa transition.
          await page.waitForTimeout(400);
        }
        // Le haut de la carte sous l'en-tête collant du téléphone, son titre visible.
        await card.evaluate((element) => window.scrollTo(0, element.getBoundingClientRect().top + window.scrollY - 72));
        const name = `T05-19-accueil-a-traiter${unfolded ? "-deplie" : ""}-${format.name}-${theme === "light" ? "clair" : "sombre"}.png`;
        await page.screenshot({ path: `${captureFolder}${name}` });
        expect(findings.unknown()).toEqual([]);
      });
    }
  }
}
