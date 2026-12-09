/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, test } from "vitest";

// T06-24 (PREP-T06-24.md) : l'onglet Variables lit des noms et un état que
// le serveur rend ; la liste « à traiter » reçoit le genre variable_missing
// du serveur et l'affiche telle quelle (R-G1-11). Ces tests lisent le
// source et les catalogues : ils compilent sans le code du ticket.

const source = join(import.meta.dirname, "..");
const catalogs = ["fr", "en"] as const;

// Les états d'une variable que l'API rend, et leur libellé variables.<état>
// (proposition, P1) : « posée », « manquante », « naîtra au déploiement »,
// « vue sur la machine, non déclarée ».
const variableStates = ["set", "missing", "generated_at_deploy", "undeclared"] as const;

function catalogKeys(language: string): Set<string> {
  const text = readFileSync(join(source, "../../internal/kit/lang", `${language}.toml`), "utf8");
  const keys = new Set<string>();
  let section = "";
  for (const line of text.split("\n")) {
    const heading = /^\[([^\]]+)\]$/.exec(line);
    if (heading?.[1] !== undefined) {
      section = heading[1];
      continue;
    }
    const entry = /^([a-z0-9_]+) = "(.+)"$/.exec(line);
    if (entry?.[1] !== undefined) {
      keys.add(`${section}.${entry[1]}`);
    }
  }
  return keys;
}

function sourceFiles(directory: string): string[] {
  return readdirSync(directory).flatMap((name) => {
    const path = join(directory, name);
    if (statSync(path).isDirectory()) {
      return sourceFiles(path);
    }
    return /\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : [];
  });
}

describe("T06-24 : variables", () => {
  test("TestR_G1_11 : le genre variable_missing est un genre de la liste rendue par le serveur", () => {
    const attention = readFileSync(join(source, "api/attention.ts"), "utf8");
    const union = /export type AttentionKind =([^;]+);/.exec(attention)?.[1] ?? "";
    expect(union).toContain('"variable_missing"');
  });

  test("TestR_G1_11 : aucun écran ne calcule variable_missing (une seule source)", () => {
    const writers = sourceFiles(source)
      .filter((path) => readFileSync(path, "utf8").includes("variable_missing"))
      .map((path) => relative(source, path));
    expect(writers.filter((path) => path !== "api/attention.ts")).toEqual([]);
  });

  test("chaque état d'une variable a son libellé dans chaque catalogue", () => {
    for (const language of catalogs) {
      const keys = catalogKeys(language);
      const missing = variableStates.map((state) => `variables.${state}`).filter((key) => !keys.has(key));
      expect(missing, `${language}.toml`).toEqual([]);
    }
  });
});
