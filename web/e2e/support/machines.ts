import type { Page } from "@playwright/test";

import type { ViewMode } from "../../src/lib/viewMode";
import { label } from "./catalog";

// La liste Machines s'ouvre en tuiles. Un récit qui lit une colonne du tableau
// ou la carte du réseau choisit sa vue par la bascule, comme l'opérateur ; le
// navigateur la garde pour les rechargements qui suivent.
export async function openMachines(page: Page, view: ViewMode): Promise<void> {
  await page.goto("/machines");
  await page.getByRole("radiogroup", { name: label("entity.view") }).getByRole("radio", { name: label(`entity.view_${view}`) }).check();
}
