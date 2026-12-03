/// <reference types="node" />
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// T09-14 : la page Sauvegardes est faite des composants communs, la fiche
// machine ne dit qu'à un endroit comment corriger le type. Ces tests lisent les
// sources ; le compte des valeurs en dur de Backups.scss est tenu par
// styles/tokens.test.ts (plafond à zéro).

const sourceRoot = join(import.meta.dirname, "..");

function read(path: string): string {
  return readFileSync(join(sourceRoot, path), "utf8");
}

describe("page Sauvegardes", () => {
  it("Backups.scss reste sous 300 lignes", () => {
    expect(read("pages/Backups.scss").split("\n").length).toBeLessThan(300);
  });

  it("ses cartes sont des tuiles, son verdict un Verdict : plus de carte maison", () => {
    for (const path of ["pages/backups/SourceCard.tsx", "pages/backups/Targets.tsx", "pages/backups/ExternalDestinations.tsx"]) {
      expect(read(path), path).toContain("<Tile");
    }
    expect(read("pages/Backups.tsx")).toContain("<Verdict");
    expect(read("pages/Backups.tsx")).not.toContain("backup-verdict");
  });
});

describe("fiche machine", () => {
  it("la correction du type ne se propose que dans « À faire »", () => {
    const using: string[] = [];
    const walk = (directory: string) => {
      for (const entry of readdirSync(directory, { withFileTypes: true })) {
        const path = join(directory, entry.name);
        if (entry.isDirectory()) {
          walk(path);
        } else if (/\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) && readFileSync(path, "utf8").includes("kind_fix_")) {
          using.push(entry.name);
        }
      }
    };
    walk(sourceRoot);
    expect(using).toEqual(["MachineTodoCard.tsx"]);
  });
});
