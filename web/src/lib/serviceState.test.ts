/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// B-7, X-3, X-30, F-3 : l'écran ne recalcule pas l'état d'un service ni le
// pire d'une liste, il lit ce que l'API rend (directory.ServiceState, le pire
// d'une machine de la carte, l'état d'une page de statut). Les deux
// worstState sont partis ; ces gardes les tiennent absents.

const sourceRoot = join(import.meta.dirname, "..");

type Source = { path: string; text: string };

// Les sources du front, tests exclus ; le chemin est relatif à src/.
function readSources(): Source[] {
  const found: Source[] = [];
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

const sources = readSources();

function filesMatching(pattern: RegExp): string[] {
  return sources.filter((source) => pattern.test(source.text)).map((source) => source.path);
}

describe("l'état d'un service vient du serveur", () => {
  it("la garde lit les sources", () => {
    expect(sources.some((source) => source.path === "lib/netmap.ts")).toBe(true);
  });

  it("aucun pire état calculé dans le navigateur", () => {
    expect(filesMatching(/function worstState\b/)).toEqual([]);
  });

  it("la carte ne juge pas elle-même quel état demande un geste", () => {
    expect(filesMatching(/state === "failed" \|\| state === "degraded"/)).toEqual([]);
  });
});
