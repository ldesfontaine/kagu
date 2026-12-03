import type { Page } from "@playwright/test";

import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// T07-06 (ARB-49 point 5) : le « Ajouter » de l'onglet Adresses d'un service
// donne le geste qui pose le domaine de base quand sa machine n'en a pas, et
// l'adresse que le serveur propose quand elle en a un. Le parcours pose lui-même
// ce qu'il lui faut par l'API et le défait à la fin : la base est partagée.

type Declared = { id: string; name: string; machine_id: string };

async function writeJSON(page: Page, method: "put" | "post" | "delete", path: string, data?: object) {
  const answer = await page.request[method](path, { data, headers: { "Content-Type": "application/json" } });
  expect(answer.ok(), `${method} ${path} : ${answer.status()}`).toBe(true);
  return answer;
}

test("TestR_D5_6_TheFirstAddButtonOffersTheBaseDomainThenTheProposedAddress : sans domaine, le lien ; avec, l'adresse proposée", async ({ page, findings }) => {
  findings.where = "/services/annuaire/<recettes>/adresses";
  const services = ((await (await page.request.get("/api/directory/services")).json()) as { services: Declared[] }).services;
  const recettes = services.find((service) => service.name === "recettes");
  expect(recettes, "le service recettes de la fixture").toBeDefined();
  const { id, machine_id: machineID } = recettes as Declared;
  const created = await writeJSON(page, "post", `/api/directory/services/${id}/addresses`, { host: "recettes.example.org", path: "/" });
  const addressID = ((await created.json()) as { id: string }).id;
  try {
    // Sans domaine de base : le lien, qui ouvre la fenêtre de la machine du service.
    await page.goto(`/services/annuaire/${id}/adresses`);
    const give = page.getByRole("link", { name: label("machine.base_domain_set") });
    await expect(give).toBeVisible();
    await give.click();
    await expect(page).toHaveURL(new RegExp(`/machines/${machineID}/domaine$`));

    // Avec un domaine de base : l'adresse que le serveur rend, plus le lien.
    await writeJSON(page, "put", `/api/machines/${machineID}/base-domain`, { base_domain: "apps.example.org" });
    await page.goto(`/services/annuaire/${id}/adresses`);
    await expect(page.getByText(label("address.proposed").replace("%s", "recettes.apps.example.org"))).toBeVisible();
    await expect(page.getByRole("link", { name: label("machine.base_domain_set") })).toHaveCount(0);
  } finally {
    await writeJSON(page, "put", `/api/machines/${machineID}/base-domain`, { base_domain: "" });
    await writeJSON(page, "delete", `/api/directory/services/${id}/addresses/${addressID}`);
  }
});
