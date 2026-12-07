import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// T07-01 : « Installer le proxy sur cette machine » n'est offert que si les
// ports 80 et 443 sont libres. Dans les données fictives, « pi » n'a rien sur
// 80 ni 443 ; sur « docker1 », un proxy tient déjà le 443.

async function machineID(page: Page, name: string): Promise<string> {
  const answer = (await (await page.request.get("/api/machines")).json()) as { machines: { id: string; name: string }[] };
  const found = answer.machines.find((machine) => machine.name === name);
  if (found === undefined) {
    throw new Error(`la machine ${name} des données fictives manque`);
  }
  return found.id;
}

test("Ports libres : le bouton déclare le proxy dans « socle », puis disparaît", async ({ page, findings }) => {
  findings.where = "/machines/pi (installer le proxy)";
  await page.goto(`/machines/${await machineID(page, "pi")}`);
  const install = page.getByRole("button", { name: label("machine.install_proxy"), exact: true });
  await expect(install).toBeVisible();

  const answered = page.waitForResponse((response) => response.url().endsWith("/api/catalog/install") && response.request().method() === "POST");
  await install.click();
  const response = await answered;
  expect(response.status()).toBe(201);
  const created = (await response.json()) as { id: string; name: string; project_id: string };
  expect(created.name).toBe("proxy");
  const projects = (await (await page.request.get("/api/directory/projects")).json()) as { projects: { id: string; name: string }[] };
  expect(projects.projects.find((project) => project.id === created.project_id)?.name).toBe("socle");

  // Le proxy est déclaré : l'offre disparaît, sans motif affiché.
  await expect(install).toHaveCount(0);

  // Le test laisse les données comme il les a trouvées : le service est retiré.
  const removed = await page.request.delete(`/api/directory/services/${created.id}`, { headers: { "Content-Type": "application/json" } });
  expect([removed.status(), await removed.text()]).toEqual([204, ""]);
  await page.reload();
  await expect(page.getByRole("button", { name: label("machine.install_proxy"), exact: true })).toBeVisible();
  expect(findings.unknown()).toEqual([]);
});

test("Port 443 pris : le bouton est absent de la fiche", async ({ page, findings }) => {
  findings.where = "/machines/docker1 (proxy déjà en place)";
  await page.goto(`/machines/${await machineID(page, "docker1")}`);
  await expect(page.getByRole("heading", { name: "docker1", exact: true }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: label("machine.install_proxy"), exact: true })).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});
