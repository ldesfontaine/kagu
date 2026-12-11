import type { Page } from "@playwright/test";

import { exerciseScreen, linksOf } from "./support/actions";
import { label } from "./support/catalog";
import { expect, test } from "./support/findings";
import { claimShape, declaredRoutes, matchesRoute, recordedVisits, recordVisit, shapeOf, unreachedRoutes } from "./support/routes";

// Le parcours : chaque écran du routeur est ouvert, chaque bouton cliqué,
// chaque fenêtre ouverte puis refermée, chaque menu déroulant ouvert avec une
// option choisie, chaque assistant mené jusqu'au récapitulatif. Zéro erreur de
// console, aucune lecture refusée.
//
// Un test par adresse sans paramètre. Les écrans à identifiant (une machine,
// un service…) se trouvent par les liens de ceux-là : le premier de chaque
// forme est parcouru dans le test qui l'a trouvé.

function trackVisits(page: Page): void {
  page.on("framenavigated", (frame) => {
    if (frame === page.mainFrame()) {
      recordVisit(new URL(frame.url()).pathname);
    }
  });
}

const staticRoutes = [...new Set(declaredRoutes().filter((route) => !route.includes(":")))];

for (const route of staticRoutes) {
  test(`écran ${route}`, async ({ page, findings }) => {
    test.setTimeout(Number(process.env.E2E_TEST_TIMEOUT ?? 20 * 60_000));
    trackVisits(page);
    const queue = [route];
    while (queue.length > 0) {
      const path = queue.shift() ?? route;
      const shape = shapeOf(path.split("?")[0] ?? path);
      if (!claimShape(shape)) {
        continue;
      }
      await exerciseScreen(page, path, findings);
      queue.push(...(await linksOf(page, path)));
    }
  });
}

// Le parcours ne prend que la première fiche de chaque forme, et rien ne dit
// qu'elle a une version : l'onglet Versions (G-19) se cherche sur agora, que
// les données fictives ont déployé, et se visite par un clic sur l'onglet.
test("écran /services/annuaire/:id/versions", async ({ page, findings }) => {
  test.setTimeout(Number(process.env.E2E_TEST_TIMEOUT ?? 20 * 60_000));
  trackVisits(page);
  const answer = (await (await page.request.get("/api/directory/services")).json()) as { services: { id: string; name: string }[] };
  const agora = answer.services.find((candidate) => candidate.name === "agora");
  expect(agora, "le service agora des données fictives").toBeDefined();
  await page.goto(`/services/annuaire/${agora?.id}`);
  await page.locator("nav.tabs").getByRole("link", { name: label("directory.tab_versions"), exact: true }).click();
  await expect(page).toHaveURL(/\/services\/annuaire\/[^/]+\/versions$/);
  await exerciseScreen(page, new URL(page.url()).pathname, findings);
});

// De même pour l'onglet Adresses (G-19) : la première fiche peut être celle
// d'un service sans adresse (agora, revenue en arrière, ouvre « À traiter ») ;
// il se cherche sur le premier service qui en a une.
test("écran /services/annuaire/:id/adresses", async ({ page, findings }) => {
  test.setTimeout(Number(process.env.E2E_TEST_TIMEOUT ?? 20 * 60_000));
  trackVisits(page);
  const answer = (await (await page.request.get("/api/directory/services")).json()) as { services: { id: string }[] };
  let withAddress: string | undefined;
  for (const service of answer.services) {
    const detail = (await (await page.request.get(`/api/directory/services/${service.id}`)).json()) as { addresses: unknown[] };
    if (detail.addresses.length > 0) {
      withAddress = service.id;
      break;
    }
  }
  expect(withAddress, "un service des données fictives avec une adresse").toBeDefined();
  await page.goto(`/services/annuaire/${withAddress}`);
  await page.locator("nav.tabs").getByRole("link", { name: label("address.tab"), exact: true }).click();
  await expect(page).toHaveURL(/\/services\/annuaire\/[^/]+\/adresses$/);
  await exerciseScreen(page, new URL(page.url()).pathname, findings);
});

// L'onglet Variables n'existe qu'à partir d'une variable déclarée : agora, des
// données fictives, en déclare une ; la visite passe par un clic sur l'onglet.
test("écran /services/annuaire/:id/variables", async ({ page, findings }) => {
  test.setTimeout(Number(process.env.E2E_TEST_TIMEOUT ?? 20 * 60_000));
  trackVisits(page);
  const answer = (await (await page.request.get("/api/directory/services")).json()) as { services: { id: string; name: string }[] };
  const agora = answer.services.find((candidate) => candidate.name === "agora");
  expect(agora, "le service agora des données fictives").toBeDefined();
  await page.goto(`/services/annuaire/${agora?.id}`);
  await page.locator("nav.tabs").getByRole("link", { name: label("variables.tab"), exact: true }).click();
  await expect(page).toHaveURL(/\/services\/annuaire\/[^/]+\/variables$/);
  await exerciseScreen(page, new URL(page.url()).pathname, findings);
});

// L'onglet Fichiers n'existe qu'à partir d'un fichier déclaré : lexique, des
// données fictives, en porte un ; la visite passe par un clic sur l'onglet.
test("écran /services/annuaire/:id/fichiers", async ({ page, findings }) => {
  test.setTimeout(Number(process.env.E2E_TEST_TIMEOUT ?? 20 * 60_000));
  trackVisits(page);
  const answer = (await (await page.request.get("/api/directory/services")).json()) as { services: { id: string; name: string }[] };
  const lexique = answer.services.find((candidate) => candidate.name === "lexique");
  expect(lexique, "le service lexique des données fictives").toBeDefined();
  await page.goto(`/services/annuaire/${lexique?.id}`);
  await page.locator("nav.tabs").getByRole("link", { name: label("files.tab"), exact: true }).click();
  await expect(page).toHaveURL(/\/services\/annuaire\/[^/]+\/fichiers$/);
  await exerciseScreen(page, new URL(page.url()).pathname, findings);
});

test("chaque route du routeur a été visitée", () => {
  const missing = declaredRoutes().filter((route) => !(route in unreachedRoutes) && !recordedVisits().some((path) => matchesRoute(route, path)));
  expect(missing, "routes que ni un lien ni un bouton n'a menées").toEqual([]);
});
