import { expect, test, type Page } from "@playwright/test";

import { label } from "./support/catalog";

// U2 : la navigation. Chaque tuile de la vue d'ensemble mène à sa liste ; la
// barre porte l'accueil, les deux portes et les outils dont l'écran existe
// (06 §1.1), et un module non réglé n'y réclame rien (01 §11) : il s'ouvre
// sous Paramètres › Modules. Un renvoi de menu d'un texte est un lien qui
// arrive au bon endroit. Le serveur fictif est entièrement configuré : le
// premier lancement est celui de /api/counts réécrit en route.

const tiles = [
  { label: "Machines", path: "/machines" },
  { label: "Conteneurs", path: "/services" },
  { label: "Disponibilité", path: "/disponibilite" },
  { label: "Tâches planifiées", path: "/taches" },
  { label: "Alertes", path: "/alertes" },
];

for (const tile of tiles) {
  test(`la tuile « ${tile.label} » mène à sa liste`, async ({ page }) => {
    await page.goto("/");
    await page.locator("a.stat-link", { hasText: tile.label }).first().click();
    await expect(page).toHaveURL(new RegExp(`${tile.path}$`));
    await expect(page.locator("main h1").first()).toBeVisible();
  });
}

// Le premier lancement : aucun module n'a d'objet.
async function firstLaunch(page: Page): Promise<void> {
  await page.route("**/api/counts", async (route) => {
    const response = await route.fetch();
    const counts = (await response.json()) as { modules: { id: string; configured: boolean }[]; probes: object; jobs: object; status: object };
    counts.modules = counts.modules.map((module) => ({ ...module, configured: false }));
    counts.probes = { total: 0, attention: 0 };
    counts.jobs = { total: 0, attention: 0 };
    counts.status = { open_incidents: 0 };
    await route.fulfill({ response, json: counts });
  });
}

test("au premier lancement, la barre ne réclame aucun module ; Paramètres › Modules les ouvre", async ({ page }) => {
  await firstLaunch(page);
  await page.goto("/");
  const side = page.locator("#side");
  await expect(side.locator("a.nav-item span:first-of-type")).toHaveText([label("nav.home"), label("nav.projects"), label("nav.machines"), label("nav.catalog"), label("nav.agents"), label("module.backups"), label("nav.settings")]);
  for (const name of ["Pare-feu", "Disponibilité", "Tâches planifiées", "Services"]) {
    await expect(side.locator("a.nav-item", { hasText: name })).toHaveCount(0);
  }
  // Un module non réglé s'ouvre sur son premier geste, depuis Paramètres.
  await page.goto("/parametres#modules");
  await page.locator(".setting-row", { hasText: label("module.probes") }).getByRole("link", { name: label("settings.modules_configure") }).click();
  await expect(page).toHaveURL(/\/disponibilite\/nouvelle$/);
});

// La recherche de la barre : Ctrl K y mène, un nom tapé trouve le service et
// dit où il est ; Entrée ouvre la recherche à plat, filtrée par ce nom.
test("Ctrl K ouvre la recherche ; Entrée mène à la recherche à plat", async ({ page }) => {
  await page.goto("/");
  const search = page.locator("#side .search-box input");
  await expect(search).toBeVisible();
  await page.keyboard.press("Control+k");
  await expect(search).toBeFocused();
  await search.fill("nextcloud");
  await expect(page.locator("#side .search-hit", { hasText: "nextcloud" }).first()).toBeVisible();
  await search.press("Enter");
  await expect(page).toHaveURL(/\/services\?q=nextcloud$/);
  await expect(flatSearchTable(page)).toContainText("nextcloud");
});

// La page porte deux tableaux : les propositions (gaps, qui ne dépendent pas du
// nom cherché) et les services. Selon qui arrive le premier, « main table » en
// désigne un ou deux : on vise le tableau des services, par ses lignes de projet.
function flatSearchTable(page: Page) {
  return page.locator("main table:has(tr.svc-project)");
}

// Les services arrivent après les propositions : les deux tableaux sont là, et
// l'attente vise encore la ligne « nextcloud » du tableau des services.
test("la recherche à plat vise le tableau des services, même quand les propositions arrivent avant", async ({ page }) => {
  await page.route("**/api/directory/services*", async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 1500));
    await route.continue();
  });
  await page.goto("/services?q=nextcloud");
  await expect(page.locator("main table")).toHaveCount(2);
  await expect(flatSearchTable(page)).toContainText("nextcloud");
});

test("un renvoi de menu est un lien : le canal e-mail mène à Paramètres → E-mails", async ({ page }) => {
  // Aucun relais d'e-mails réglé : c'est ce qui fait dire au canal où le régler.
  await page.route("**/api/settings/mail", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), configured: false } });
  });
  await page.goto("/parametres/canaux/nouveau");
  const dialog = page.locator("dialog[open]");
  await dialog.locator("button[role=combobox]").first().click();
  await page.locator("[role=listbox] [role=option]", { hasText: /e-?mail/i }).first().click();
  const link = dialog.getByRole("link", { name: "Paramètres → E-mails" });
  await expect(link).toBeVisible();
  await link.click();
  await expect(page).toHaveURL(/\/parametres#e-mails$/);
  await expect(page.locator("#e-mails")).toBeInViewport();
});

test("le journal s'affiche sans « interface interface »", async ({ page }) => {
  await page.goto("/journal");
  await expect(page.locator("table")).toBeVisible();
  await expect(page.locator("table")).not.toContainText("interface interface");
});
