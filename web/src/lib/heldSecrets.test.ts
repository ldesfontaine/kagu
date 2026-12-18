/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

import { forgetSecrets, heldSecrets, holdSecrets } from "./heldSecrets";

test("la valeur saisie à l'installation attend le déploiement de son service seul", () => {
  holdSecrets("svc-1", { ADMIN_PASSWORD: "valeur" });
  expect(heldSecrets("svc-1")).toEqual({ ADMIN_PASSWORD: "valeur" });
  expect(heldSecrets("svc-2")).toBeNull();
});

test("une fois l'ordre parti, la valeur est oubliée", () => {
  holdSecrets("svc-3", { ADMIN_PASSWORD: "valeur" });
  forgetSecrets("svc-3");
  expect(heldSecrets("svc-3")).toBeNull();
});

test("sans valeur saisie, rien n'est gardé et le .env de la machine reste", () => {
  holdSecrets("svc-4", { A: "x" });
  holdSecrets("svc-4", {});
  expect(heldSecrets("svc-4")).toBeNull();
});

test("la valeur n'est jamais écrite dans un stockage du navigateur", () => {
  holdSecrets("svc-5", { ADMIN_PASSWORD: "valeur-5" });
  expect(JSON.stringify(globalThis.localStorage ?? {})).not.toContain("valeur-5");
  expect(JSON.stringify(globalThis.sessionStorage ?? {})).not.toContain("valeur-5");
});

// R-D6-14 : la valeur saisie à l'installation est celle que « Déployer »
// envoie ; ces tests lisent le source des deux écrans.
const source = join(import.meta.dirname, "..");

test("l'installation garde les secrets remplis pour le service créé", () => {
  const text = readFileSync(join(source, "pages/InstallModel.tsx"), "utf8");
  expect(text).toContain("holdSecrets(installed.service.id, filledSecrets(values))");
});

test("« Déployer » envoie les valeurs gardées, et les oublie une fois l'ordre parti", () => {
  const text = readFileSync(join(source, "components/DeployCard.tsx"), "utf8");
  expect(text).toContain("deployService(plan.service_id, plan.deployed, valuesToSend(held, typed), label, withoutBackup)");
  expect(text).toContain("forgetSecrets(plan.service_id)");
});
