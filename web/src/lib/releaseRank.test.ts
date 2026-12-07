/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { expect, test } from "vitest";

// R-VIE-9 côté écran : le rang d'une version (number) ne sert
// qu'à viser, dans une clé React ou une route ; il n'entre jamais dans un
// texte, un titre ni un argument de traduction.

const sourceRoot = join(import.meta.dirname, "..");

function readSources(): { path: string; text: string }[] {
  const found: { path: string; text: string }[] = [];
  const walk = (directory: string) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        walk(path);
      } else if (/\.(ts|tsx)$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name)) {
        found.push({ path: relative(sourceRoot, path).split("\\").join("/"), text: readFileSync(path, "utf8") });
      }
    }
  };
  walk(sourceRoot);
  return found;
}

// Un rang montré : en enfant JSX ({release.number}), dans un gabarit
// (${release.number}), ou passé à t(…).
const shownRank = /(?<!key=)\{\s*\w*[rR]elease\??\.number\s*\}|\$\{\s*\w*[rR]elease\??\.number\s*\}|\bt\([^)]*\w*[rR]elease\??\.number/

test("TestR_VIE_9_NoScreenNorCatalogShowsTheRank : aucun écran ne montre le rang d'une version", () => {
  const offenders = readSources()
    .filter((source) => shownRank.test(source.text.replace(/key=\{\s*\w*[rR]elease\??\.number\s*\}/g, "")))
    .map((source) => source.path);
  expect(offenders).toEqual([]);
});
