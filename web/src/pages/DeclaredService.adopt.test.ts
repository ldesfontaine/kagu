/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// PREP T06-14 : « Prendre en main » (D1 §3, 06 §4). Le test lit les sources,
// comme DeclaredService.vocabulary.test.ts ; les noms des routes sont ceux du
// registre proposé (PREP-T06-14.md, P11).

const src = join(import.meta.dirname, "..");

function read(file: string): string {
  return readFileSync(join(src, file), "utf8");
}

test("TestR_MODE_7 : la fiche ne pose plus « Déployer » sur la seule origine Compose", () => {
  // Un service lancé à la main est d'origine Compose : « Prendre en main »
  // est son bouton, pas « Déployer ». Ce que la fiche montre se lit dans ce
  // que l'API rend du service, pas dans son origine.
  expect(read("pages/DeclaredService.tsx")).not.toMatch(/service\.origin === "compose" && <DeployCard/);
});

test("TestR_MODE_5 : « Confirmer » et « Rendre la main » passent par les routes du registre", () => {
  const api = read("api/directory.ts");
  expect(api).toContain('route("POST /api/directory/services/{id}/actions/adopt"');
  expect(api).toContain('route("POST /api/directory/services/{id}/actions/unadopt"');
});

test("une règle, un côté : l'écran ne juge pas ce qui se prend en main", () => {
  // Les refus motivés sont rendus par l'API, clé par clé ; aucun fichier de
  // l'écran ne relit cap_add, la socket Docker ou l'image construite sur place.
  const offenders: string[] = [];
  for (const folder of ["components", "pages", "lib"]) {
    for (const name of readdirSync(join(src, folder), { recursive: true }).map(String)) {
      if (!/\.tsx?$/.test(name) || /\.test\.tsx?$/.test(name)) {
        continue;
      }
      if (/cap_add|docker\.sock|image_built_here/.test(read(join(folder, name)))) {
        offenders.push(join(folder, name));
      }
    }
  }
  expect(offenders).toEqual([]);
});
