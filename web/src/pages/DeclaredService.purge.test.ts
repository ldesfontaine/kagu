/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// Le piège du ticket (T06-12) : « Purger » n'est pas une fenêtre de plus.
// C'est ConfirmGesture en mode typeName (B-4), avec le plan de suppression du
// service, posé par la fiche du service ou la carte de déploiement qu'elle
// porte. Le test lit les sources, comme DeclaredService.vocabulary.test.ts.

const src = join(import.meta.dirname, "..");

function sheetSources(): string {
  return ["pages/DeclaredService.tsx", "components/DeployCard.tsx"].map((file) => readFileSync(join(src, file), "utf8")).join("\n");
}

test("TestR_VIE_6_RemoveKeepsDataPurgeErasesIt : « Purger » est ConfirmGesture en mode typeName, avec son plan", () => {
  const source = sheetSources();
  expect(source).toContain("ConfirmGesture");
  expect(source).toMatch(/mode:\s*"typeName"/);
  // Le plan du service, celui de la route delete-plan, que le dialogue montre
  // avant qu'on tape le nom.
  expect(source).toContain("fetchDeclaredServiceDeletePlan");
  expect(source).toMatch(/PlanBody|useDeletionPlan/);
});

test("aucune fenêtre « Purger » à part", () => {
  for (const folder of ["components", "pages"]) {
    const purgeFiles = readdirSync(join(src, folder), { recursive: true })
      .map(String)
      .filter((name) => /purge/i.test(name) && !name.endsWith(".test.ts") && !name.endsWith(".test.tsx"));
    expect(purgeFiles).toEqual([]);
  }
});
