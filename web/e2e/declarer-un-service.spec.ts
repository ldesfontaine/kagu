import { label } from "./support/catalog";
import { expect, test } from "./support/findings";

// Un service par service Compose, et « Déclarer un service » qui part des
// conteneurs détectés (chantier L1). Les données fictives portent le projet
// Compose « edge » : traefik déclaré sur deux machines (une ligne, deux
// instances), authelia et crowdsec détectés sur la machine distante sans être
// déclarés. Les tests se suivent et partagent cet état ; le fichier passe avant
// le parcours générique (ordre alphabétique) qui accepterait ces propositions
// en cliquant chaque bouton.
test.describe.configure({ mode: "serial" });

test("la liste range chaque service sous son projet Compose, et plie le même service de deux machines", async ({ page, findings }) => {
  await page.goto("/services");
  const table = page.locator("main table:has(tr.svc-project)");
  await expect(table.locator("thead th", { hasText: label("directory.col_category") })).toBeVisible();
  const project = table.locator("tr.svc-project", { hasText: "edge" });
  await expect(project).toBeVisible();

  // traefik tourne sur deux machines : une ligne, qui se déplie en une ligne par machine.
  const toggle = table.getByRole("button", { name: "Déplier les machines de traefik" });
  await expect(toggle).toContainText("2 machines");
  await expect(table.locator("tr.svc-instance")).toHaveCount(0);
  await toggle.click();
  await expect(table.locator("tr.svc-instance")).toHaveCount(2);
  await expect(table.getByRole("button", { name: "Replier les machines de traefik" })).toBeVisible();
  // Chaque ligne dit ce qu'est le service : traefik est un serveur web.
  await expect(table.locator("tr.svc-group").getByText(label("directory.category_web"))).toBeVisible();
  await table.getByRole("button", { name: "Replier les machines de traefik" }).click();
  await expect(table.locator("tr.svc-instance")).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

test("les propositions sont des services Compose, rangés sous leur projet", async ({ page, findings }) => {
  await page.goto("/services");
  const proposals = page.locator("main table:not(:has(tr.svc-project))").first();
  await expect(proposals.getByText("authelia", { exact: true })).toBeVisible();
  await expect(proposals.getByText("crowdsec", { exact: true })).toBeVisible();
  await expect(proposals.getByText("Projet Compose edge").first()).toBeVisible();
  // Un geste visible par ligne ; les autres sont au menu « … » ; « Tout accepter » est en tête de la carte.
  const crowdsec = proposals.locator("tr", { hasText: "crowdsec" });
  await expect(crowdsec.getByRole("button", { name: label("gap.accept"), exact: true })).toBeVisible();
  await expect(crowdsec.getByRole("button", { name: label("gap.ignore"), exact: true })).toHaveCount(0);
  await crowdsec.getByRole("button", { name: label("action.more") }).click();
  await expect(page.getByRole("menuitem", { name: label("gap.edit_before_accept") })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: label("gap.ignore") })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: label("gap.accept_all"), exact: true })).toBeVisible();
  expect(findings.unknown()).toEqual([]);
});

test("déclarer un service : un choix dans la liste des conteneurs détectés remplit tout le reste", async ({ page, findings }) => {
  await page.goto("/services");
  await page.getByRole("link", { name: label("directory.add"), exact: true }).click();
  // La porte de « Ajouter un service » est l'image (T06-13) ; les conteneurs détectés sont au pli « Plus de réglages ».
  await page.locator("dialog[open]").getByText(label("service.more_settings"), { exact: true }).click();
  await page.locator("dialog[open]").getByRole("link", { name: label("service.declare_present"), exact: true }).click();
  const dialog = page.locator("dialog[open]");
  await expect(dialog.getByText(label("directory.pick_help"))).toBeVisible();

  await dialog.locator("#service-pick").click();
  const options = page.locator("[role=listbox] [role=option]");
  await expect(options.filter({ hasText: "authelia (edge)" })).toBeVisible();
  await expect(options.filter({ hasText: "crowdsec (edge)" })).toBeVisible();
  await options.filter({ hasText: "authelia (edge)" }).click();

  // Rien à retaper : le nom, l'image et le projet Compose viennent du conteneur.
  await expect(dialog.locator("#service-name")).toHaveValue("authelia");
  await expect(dialog.locator("#service-compose")).toHaveValue("edge");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await expect(dialog.locator("#unit-0-image")).toHaveValue("authelia/authelia");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  // Les projets sont facultatifs : on passe au récapitulatif sans en choisir.
  await expect(dialog.getByText(label("directory.projects_optional"))).toBeVisible();
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await expect(dialog.locator(".wizard-summary")).toBeVisible();
  await dialog.getByRole("button", { name: label("directory.create"), exact: true }).click();

  // La fiche dit ce qu'est le service, et que c'est déduit de l'image.
  await expect(page).toHaveURL(/\/services\/annuaire\/svc_/);
  await expect(page.locator("main")).toContainText(label("directory.category_sso"));
  await expect(page.locator("main")).toContainText(label("directory.category_deduced_note"));
  expect(findings.unknown()).toEqual([]);
});

test("le type se corrige à la main, sans plus suivre l'image", async ({ page, findings }) => {
  await page.goto("/services");
  const row = page.locator("main table tr", { hasText: "authelia" }).first();
  await row.getByRole("link", { name: "authelia" }).click();
  await page.getByRole("button", { name: label("directory.edit") }).or(page.getByRole("link", { name: label("directory.edit") })).first().click();
  const dialog = page.locator("dialog[open]");
  // L'édition s'ouvre sur le récapitulatif : on rouvre l'étape Identité.
  await dialog.getByRole("button", { name: label("wizard.edit_step").replace("%s", label("directory.step_identity")) }).click();
  await dialog.locator("#service-category").click();
  await page.locator("[role=listbox] [role=option]", { hasText: label("directory.category_security") }).click();
  await dialog.getByRole("button", { name: label("wizard.back_to_summary"), exact: true }).click();
  await dialog.getByRole("button", { name: label("directory.save"), exact: true }).click();
  await expect(page.locator("main")).toContainText(label("directory.category_security"));
  await expect(page.locator("main")).not.toContainText(label("directory.category_deduced_note"));
  expect(findings.unknown()).toEqual([]);
});

test("accepter une proposition déclare ce seul service Compose, à côté de ses voisins du projet", async ({ page, findings }) => {
  await page.goto("/services");
  const proposals = page.locator("main table:not(:has(tr.svc-project))").first();
  await proposals.locator("tr", { hasText: "crowdsec" }).getByRole("button", { name: label("gap.accept"), exact: true }).click();
  const table = page.locator("main table:has(tr.svc-project)");
  const project = table.locator("tr.svc-project", { hasText: "edge" });
  await expect(project).toBeVisible();
  await expect(table.locator("tr", { hasText: "crowdsec" })).toContainText(label("directory.category_security"));
  await expect(table.locator("tr", { hasText: "authelia" })).toBeVisible();
  // Le projet ne s'est pas déclaré d'un bloc : il ne reste plus que lui à proposer.
  await expect(proposals.locator("tr", { hasText: "crowdsec" })).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

// R-D1-16 : « Accepter » une proposition dont l'image vient d'un registre sur
// la machine ou son réseau pose la question de l'assistant ; « Confirmer »
// renvoie le même corps avec l'accord, le service est déclaré. Les données
// fictives portent le projet Compose « essai » : app, image
// 127.0.0.1:5000/essai/app:1.0, version épinglée par l'étiquette.
test("accepter une proposition d'un registre local : la question, Confirmer, le service est déclaré", async ({ page, findings }) => {
  await page.goto("/services");
  const proposals = page.locator("main table:not(:has(tr.svc-project))").first();
  const row = proposals.locator("tr", { hasText: "Projet Compose essai" });
  await row.getByRole("button", { name: label("gap.accept"), exact: true }).click();

  const question = page.getByRole("group", { name: label("directory.registry_local_question") });
  await expect(question).toBeVisible();
  await question.getByRole("button", { name: label("confirm.yes"), exact: true }).click();

  await expect(question).toHaveCount(0);
  const table = page.locator("main table:has(tr.svc-project)");
  await expect(table.locator("tr.svc-project", { hasText: "essai" })).toBeVisible();
  await expect(row).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

test("saisir à la main : l'étape Projet crée un projet sans quitter l'assistant", async ({ page, findings }) => {
  await page.goto("/services/annuaire/nouveau");
  const dialog = page.locator("dialog[open]");
  await dialog.getByRole("button", { name: label("directory.pick_manual"), exact: true }).click();
  await expect(dialog.locator("#service-name")).toHaveValue("");
  await dialog.locator("#service-name").fill("mon-service");
  await dialog.locator("#service-compose").fill("e2e");
  await dialog.locator("#service-category").click();
  await page.locator("[role=listbox] [role=option]", { hasText: label("directory.category_monitoring") }).click();
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await dialog.locator("#unit-0-name").fill("web");
  await dialog.locator("#unit-0-image").fill("nginx");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();

  await dialog.locator("#service-new-project").fill("e2e-projet");
  await dialog.getByRole("button", { name: label("directory.projects_new_create"), exact: true }).click();
  // Le projet créé est choisi, dans son environnement principal.
  await expect(dialog.locator("#service-project")).toContainText("e2e-projet");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await expect(dialog.locator(".wizard-summary")).toContainText("e2e-projet");
  await expect(dialog.locator(".wizard-summary")).toContainText(label("directory.category_monitoring"));
  await dialog.getByRole("button", { name: label("modal.cancel"), exact: true }).first().click();
  await dialog.locator(".modal-foot button").first().click();
  await expect(dialog).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});

// R-D1-16 : une image d'un registre sur la machine ou son réseau n'est pas
// refusée sans recours ; l'assistant pose la question, « Confirmer » déclare.
test("saisir à la main une image d'un registre local : la question, Confirmer, le service est déclaré", async ({ page, findings }) => {
  await page.goto("/services/annuaire/nouveau");
  const dialog = page.locator("dialog[open]");
  await dialog.getByRole("button", { name: label("directory.pick_manual"), exact: true }).click();
  await dialog.locator("#service-name").fill("registre-local");
  await dialog.locator("#service-compose").fill("e2e-registre");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await dialog.locator("#unit-0-name").fill("app");
  await dialog.locator("#unit-0-image").fill("127.0.0.1:5000/essai/app");
  // Une version épinglée et un projet : la fiche qui suit sait le déployer.
  await dialog.locator(".fold-head", { hasText: label("wizard.advanced") }).click();
  await dialog.locator("#unit-0-version").fill("1.0");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await dialog.locator("#service-new-project").fill("e2e-registre");
  await dialog.getByRole("button", { name: label("directory.projects_new_create"), exact: true }).click();
  await expect(dialog.locator("#service-project")).toContainText("e2e-registre");
  await dialog.getByRole("button", { name: label("wizard.next"), exact: true }).click();
  await dialog.getByRole("button", { name: label("directory.create"), exact: true }).click();

  const question = dialog.getByRole("group", { name: label("directory.registry_local_question") });
  await expect(question).toBeVisible();
  await question.getByRole("button", { name: label("confirm.yes"), exact: true }).click();

  await expect(page).toHaveURL(/\/services\/annuaire\/svc_/);
  await expect(page.locator("main")).toContainText("registre-local");
  expect(findings.unknown()).toEqual([]);
});

// L'assistant tient à 900 px de haut (la fenêtre du parcours) : à chaque
// étape d'une saisie à la main, le bouton qui passe à la suite se voit sans
// défiler. Une aide de trop sous un champ le repousse sous le pli.
test("à 900 px de haut, chaque étape de l'assistant tient sans défiler", async ({ page, findings }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto("/services/annuaire/nouveau");
  const dialog = page.locator("dialog[open]");
  await dialog.getByRole("button", { name: label("directory.pick_manual"), exact: true }).click();
  const body = dialog.locator(".modal-body");
  const next = dialog.getByRole("button", { name: label("wizard.next"), exact: true });
  const stepFits = async () => {
    await expect(next).toBeInViewport({ ratio: 1 });
    const overflow = await body.evaluate((element) => element.scrollHeight - element.clientHeight);
    expect(overflow).toBeLessThanOrEqual(0);
  };

  // Identité, dans sa forme la plus haute : un outil d'infra (ses capacités) d'un projet Compose.
  await dialog.locator("#service-nature").click();
  await page.locator("[role=listbox] [role=option]", { hasText: label("directory.nature_infra") }).click();
  await expect(dialog.locator("#service-compose")).toBeVisible();
  await stepFits();
  await dialog.locator("#service-name").fill("hauteur");
  await dialog.locator("#service-compose").fill("e2e");
  await next.click();

  await expect(dialog.locator("#unit-0-image")).toBeVisible();
  await stepFits();
  await dialog.locator("#unit-0-name").fill("web");
  await dialog.locator("#unit-0-image").fill("nginx");
  await next.click();

  await expect(dialog.getByText(label("directory.projects_optional"))).toBeVisible();
  await stepFits();
  await next.click();
  await expect(dialog.locator(".wizard-summary")).toBeVisible();
  await expect(dialog.getByRole("button", { name: label("directory.create"), exact: true })).toBeInViewport({ ratio: 1 });

  await dialog.getByRole("button", { name: label("modal.cancel"), exact: true }).first().click();
  await dialog.locator(".modal-foot button").first().click();
  await expect(dialog).toHaveCount(0);
  expect(findings.unknown()).toEqual([]);
});
