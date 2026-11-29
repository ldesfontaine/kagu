import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// Les deux portes (T05-16) sur les données fictives : « photos » n'a qu'un
// service (immich), « blog » deux environnements, « socle » le SSO en plus du proxy,
// et des services lancés à la main restent non rangés. Le parcours ouvre
// chaque porte comme l'opérateur ; avec E2E_CAPTURES=1, il laisse les
// captures (docs/projet/refonte-ux/captures/T05-16-*.png).

const captureFolder = new URL("../../docs/projet/refonte-ux/captures/", import.meta.url).pathname;
const capturing = process.env.E2E_CAPTURES === "1";

const side = (page: Page) => page.locator("#side");
const crumbs = (page: Page) => page.locator(".breadcrumb li");
const tileLink = (page: Page, name: string) => page.locator("main a.tile-name", { hasText: new RegExp(`^${name}$`) });
const moreOf = (page: Page, name: string) => page.getByRole("button", { name: label("entity.more").replace("%s", name), exact: true });

test("Projets dans la barre ; la tuile d'un projet d'un seul service ouvre ce service, son fil sans environnement", async ({ page, findings }) => {
  findings.where = "/projets";
  await page.goto("/");
  await side(page).locator("a.nav-item", { hasText: label("nav.projects") }).click();
  await expect(page).toHaveURL(/\/projets$/);
  await tileLink(page, "photos").click();
  await expect(page).toHaveURL(/\/services\/annuaire\/svc_/);
  await expect(crumbs(page)).toHaveText([label("nav.projects"), "photos", "immich"]);
  await expect(page.locator(".breadcrumb")).not.toContainText(/production/i);
  expect(findings.unknown()).toEqual([]);
});

test("la tuile des non rangés mène à la recherche à plat, filtrée", async ({ page, findings }) => {
  findings.where = "/projets";
  await page.goto("/projets");
  await page.locator("main a.tile-name", { hasText: label("project.unfiled").split(" ").slice(1).join(" ") }).click();
  await expect(page).toHaveURL(/\/services\?non-range=1$/);
  await expect(page.getByRole("checkbox", { name: label("search.unplaced") })).toBeChecked();
  // Le dernier tableau est celui des services ; les propositions sont au-dessus.
  const table = page.locator("main table").last();
  await expect(table).toContainText("caddy");
  await expect(table).not.toContainText("immich");
  await expect(table).not.toContainText("ghost");
  expect(findings.unknown()).toEqual([]);
});

test("un projet à deux environnements : sa page, le sélecteur, et le fil d'un service qui y ramène", async ({ page, findings }) => {
  findings.where = "/projets › blog";
  await page.goto("/projets");
  await tileLink(page, "blog").click();
  await expect(page).toHaveURL(/\/projets\/prj_[0-9a-f]+$/);
  const projectPath = new URL(page.url()).pathname;
  await expect(page.locator("main h1")).toHaveText("blog");
  // Le principal d'abord : ses deux services.
  await expect(page.locator("main a.tile-name")).toHaveText(["ghost", "ghost-db"]);
  await page.getByRole("radio", { name: "staging" }).check();
  findings.done.selects++;
  await expect(page).toHaveURL(/\?environnement=staging$/);
  await expect(page.locator("main a.tile-name")).toHaveText(["ghost"]);
  await tileLink(page, "ghost").click();
  await expect(crumbs(page)).toHaveText([label("nav.projects"), "blog", "staging", "ghost"]);
  await page.locator(".breadcrumb a", { hasText: "staging" }).click();
  await expect(page).toHaveURL(new RegExp(`${projectPath}\\?environnement=staging$`));
  await expect(page.getByRole("radio", { name: "staging" })).toBeChecked();
  expect(findings.unknown()).toEqual([]);
});

test("sur téléphone, « Chercher » ouvre le tiroir, le champ prêt à taper", async ({ page, findings }) => {
  findings.where = "/ (390 px)";
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await page.locator(".topbar").getByRole("button", { name: label("nav.search") }).click();
  await expect(page.locator(".app.drawer-open")).toBeVisible();
  const search = side(page).locator(".search-box input");
  await expect(search).toBeFocused();
  await search.fill("ghost");
  await expect(side(page).locator(".search-hit", { hasText: "ghost" }).first()).toBeVisible();
  expect(findings.unknown()).toEqual([]);
});

// --- Les captures ---

const themes = [
  { name: "clair", theme: "light" },
  { name: "sombre", theme: "dark" },
] as const;

async function prepare(page: Page, theme: "light" | "dark", width = 1440, height = 900): Promise<void> {
  await page.addInitScript((value) => localStorage.setItem("theme", value), theme);
  await page.clock.setFixedTime(new Date("2026-09-12T12:00:00Z"));
  await page.setViewportSize({ width, height });
}

async function shoot(page: Page, name: string, suffix: string): Promise<void> {
  await page.waitForTimeout(300);
  await page.screenshot({ path: `${captureFolder}T05-16-${name}-${suffix}.png`, fullPage: true, animations: "disabled" });
}

async function openBlog(page: Page): Promise<void> {
  await page.goto("/projets");
  await tileLink(page, "blog").click();
  await expect(page.locator("main h1")).toHaveText("blog");
}

for (const { name: suffix, theme } of themes) {
  test.describe(`captures ${suffix}`, () => {
    test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");

    test(`la liste Projets et le « ··· » d'une tuile ouvert (${suffix})`, async ({ page }) => {
      await prepare(page, theme);
      await page.goto("/projets");
      await expect(tileLink(page, "blog")).toBeVisible();
      await shoot(page, "projets", suffix);
      await moreOf(page, "blog").click();
      await expect(page.getByRole("menu")).toBeVisible();
      await page.screenshot({ path: `${captureFolder}T05-16-projets-menu-${suffix}.png`, animations: "disabled" });
    });

    test(`la page d'un projet à deux environnements, puis la fiche d'un service (${suffix})`, async ({ page }) => {
      await prepare(page, theme);
      await openBlog(page);
      await page.getByRole("radio", { name: "staging" }).check();
      await expect(page.locator("main a.tile-name")).toHaveText(["ghost"]);
      await shoot(page, "projet-environnements", suffix);
      await tileLink(page, "ghost").click();
      await expect(crumbs(page)).toHaveCount(4);
      await shoot(page, "fiche-service", suffix);
    });

    test(`la recherche de la barre, résultats ouverts (${suffix})`, async ({ page }) => {
      await prepare(page, theme);
      await page.goto("/projets");
      await side(page).locator(".search-box input").fill("gh");
      await expect(side(page).locator(".search-hit").first()).toBeVisible();
      await page.screenshot({ path: `${captureFolder}T05-16-recherche-barre-${suffix}.png`, animations: "disabled" });
    });

    test(`la recherche à plat et ses filtres, un menu ouvert (${suffix})`, async ({ page }) => {
      await prepare(page, theme);
      await openBlog(page);
      const projectID = new URL(page.url()).pathname.split("/").at(-1) ?? "";
      await page.goto(`/services?q=ghost&projet=${projectID}`);
      await expect(page.locator("main table")).toContainText("ghost");
      await shoot(page, "recherche-plat", suffix);
      await page.locator("main .table-bar").getByRole("combobox", { name: label("project.environment_label") }).click();
      await expect(page.getByRole("listbox")).toBeVisible();
      await page.screenshot({ path: `${captureFolder}T05-16-recherche-plat-select-${suffix}.png`, animations: "disabled" });
    });
  });
}

test.describe("captures 390", () => {
  test.skip(!capturing, "captures demandées par E2E_CAPTURES=1");

  test("téléphone : « Chercher » ouvre le tiroir sur la recherche", async ({ page }) => {
    await prepare(page, "light", 390, 844);
    await page.goto("/projets");
    await expect(tileLink(page, "blog")).toBeVisible();
    await shoot(page, "projets", "390");
    await page.locator(".topbar").getByRole("button", { name: label("nav.search") }).click();
    const search = side(page).locator(".search-box input");
    await expect(search).toBeFocused();
    await search.fill("gh");
    await expect(side(page).locator(".search-hit").first()).toBeVisible();
    await page.screenshot({ path: `${captureFolder}T05-16-telephone-chercher-390.png`, animations: "disabled" });
  });
});

// E05-05 : après les captures, qu'il changerait. Un projet vide d'un seul
// environnement dit « projet », jamais « environnement » ; « blog », à deux
// environnements, les nomme.
test("un projet vide d'un seul environnement : « Aucun service dans ce projet », sans « environnement »", async ({ page, findings }) => {
  findings.where = "/projets › docs";
  await page.goto("/projets/nouveau");
  const dialog = page.locator("dialog[open]");
  await dialog.locator("#project-name").fill("docs");
  await dialog.getByRole("button", { name: label("project.create"), exact: true }).click();
  await expect(page).toHaveURL(/\/projets$/);
  await tileLink(page, "docs").click();
  await expect(page).toHaveURL(/\/projets\/prj_[0-9a-f]+$/);
  await expect(page.locator("main")).toContainText(label("project.services_empty"));
  await expect(page.locator("main")).not.toContainText(/environnement|production/i);

  await page.goto("/projets");
  await tileLink(page, "blog").click();
  await expect(page.getByRole("radio", { name: "production" })).toBeVisible();
  expect(findings.unknown()).toEqual([]);
});

// En dernier : il change le titre de « blog », que les captures ne doivent pas montrer.
test("le « ··· » d'une tuile projet s'ouvre, et « Modifier le projet » va jusqu'à l'enregistrement", async ({ page, findings }) => {
  findings.where = "/projets › ··· blog";
  await page.goto("/projets");
  await moreOf(page, "blog").click();
  await page.getByRole("menuitem", { name: label("project.edit_title") }).click();
  findings.done.menuChoices++;
  await expect(page).toHaveURL(/\/projets\/prj_[0-9a-f]+\/modifier$/);
  const dialog = page.locator("dialog[open]");
  await dialog.locator("#project-title").fill("Blog relu");
  await dialog.getByRole("button", { name: label("project.save"), exact: true }).click();
  await expect(page).toHaveURL(/\/projets$/);
  await moreOf(page, "blog").click();
  await page.getByRole("menuitem", { name: label("project.edit_title") }).click();
  await expect(page.locator("dialog[open] #project-title")).toHaveValue("Blog relu");
  expect(findings.unknown()).toEqual([]);
});
