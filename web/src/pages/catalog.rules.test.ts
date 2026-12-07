/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// « Une règle, un côté ». Le serveur juge la mémoire, le disque et le port ; le
// front affiche ce que l'API rend, sans le recalculer et sans écrire un mot
// visible en dur. Ces gardes lisent les sources du catalogue.

const sourceRoot = join(import.meta.dirname, "..");

// Les fichiers du catalogue : page, fiche, carte, grille, accès à l'API, lib.
const catalogFile = /(^|\/)(api\/catalog|lib\/catalog|components\/Model|pages\/Catalog|pages\/catalog\/)/;

function catalogSources(): { path: string; text: string }[] {
  const found: { path: string; text: string }[] = [];
  const walk = (directory: string) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        walk(path);
        continue;
      }
      const shown = relative(sourceRoot, path).split("\\").join("/");
      if (/\.(ts|tsx)$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) && catalogFile.test(shown)) {
        found.push({ path: shown, text: readFileSync(path, "utf8") });
      }
    }
  };
  walk(sourceRoot);
  return found;
}

const sources = catalogSources();

describe("catalogue : le front n'a rien à recalculer", () => {
  it("ne porte ni seuil de mémoire, ni plancher de disque, ni port", () => {
    const forbidden: [string, RegExp][] = [
      ["70 % du libre (R-D6-9 : le serveur juge)", /\b0\.7\b|\b70\s*%|\*\s*70\b|\b70\s*\//],
      ["2 Gio (le plancher vient d'agentwire, par l'API)", /2\s*<<\s*30|2147483648|2\s*\*\s*1024\s*\*\s*1024\s*\*\s*1024|\b2\s*Gi?o\b|\b2\s*GiB\b/i],
      ["le port proposé (8081, jamais 8080 : le serveur le choisit)", /\b808[01]\b/],
    ];
    for (const source of sources) {
      for (const [what, pattern] of forbidden) {
        expect(pattern.test(source.text), `${source.path} : ${what}`).toBe(false);
      }
    }
  });

  it("n'écrit aucune phrase de la fiche en dur : tout passe par les catalogues de langue", () => {
    const sentences = [/sans sauvegarde/i, /Ce que ça ajoute/i, /pas de proxy/i, /joignable par le port/i, /\binconnu\b/i, /au plus bas sur 24/i];
    for (const source of sources) {
      for (const sentence of sentences) {
        expect(sentence.test(source.text), `${source.path} : ${sentence}`).toBe(false);
      }
    }
  });

  it("ne filtre que par les catégories que l'API rend", () => {
    for (const source of sources) {
      expect(/["'`](files|web|tools|security)["'`]\s*,\s*["'`](files|web|tools|security)["'`]/.test(source.text), `${source.path} : les quatre catégories recopiées`).toBe(false);
    }
  });
});

describe("catalogue : les sources lues", () => {
  it("la garde lit bien la page, la fiche, la carte, la grille, l'accès à l'API et la lib", () => {
    const paths = sources.map((source) => source.path);
    for (const expected of ["api/catalog.ts", "lib/catalog.ts", "pages/Catalog.tsx", "pages/CatalogModel.tsx", "pages/catalog/ModelCard.tsx", "pages/catalog/CatalogGrid.tsx"]) {
      expect(paths, expected).toContain(expected);
    }
  });
});
