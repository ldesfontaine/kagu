/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

// T06-25 (PREP-T06-25.md) : « Poser… » › « Poser et déployer » dans l'onglet
// Variables. La valeur part dans le corps du déploiement (variables), jamais
// dans la déclaration ni dans le stockage du navigateur. Ces tests lisent le
// source et les catalogues : ils compilent sans le code du ticket.

const source = join(import.meta.dirname, "..");
const catalogs = ["fr", "en"] as const;

// Les clés proposées (P11) : le bouton, le geste, la phrase d'avant.
const putKeys = [
  "variables.put",
  "variables.put_and_deploy",
  "variables.put_notice",
] as const;

function catalogEntries(language: string): Map<string, string> {
  const text = readFileSync(
    join(source, "../../internal/kit/lang", `${language}.toml`),
    "utf8",
  );
  const entries = new Map<string, string>();
  let section = "";
  for (const line of text.split("\n")) {
    const heading = /^\[([^\]]+)\]$/.exec(line);
    if (heading?.[1] !== undefined) {
      section = heading[1];
      continue;
    }
    const entry = /^([a-z0-9_]+) = "(.+)"$/.exec(line);
    if (entry?.[1] !== undefined && entry[2] !== undefined) {
      entries.set(`${section}.${entry[1]}`, entry[2]);
    }
  }
  return entries;
}

function functionBody(text: string, name: string): string {
  const start = text.indexOf(`export async function ${name}(`);
  if (start < 0) {
    return "";
  }
  const end = text.indexOf("\n}\n", start);
  return text.slice(start, end < 0 ? undefined : end);
}

describe("T06-25 : poser une valeur", () => {
  test("TestR_D3_2 : le déploiement envoie variables", () => {
    const body = functionBody(
      readFileSync(join(source, "api/directory.ts"), "utf8"),
      "deployService",
    );
    expect(body).toContain("variables");
  });

  test("chaque libellé du geste est dans chaque catalogue", () => {
    for (const language of catalogs) {
      const entries = catalogEntries(language);
      expect(
        putKeys.filter((key) => !entries.has(key)),
        `${language}.toml`,
      ).toEqual([]);
    }
  });

  test("la phrase d'avant dit que la valeur part avec ce déploiement (D3 §3)", () => {
    expect(catalogEntries("fr").get("variables.put_notice") ?? "").toMatch(
      /^La valeur part avec ce déploiement/,
    );
  });

  test("l'onglet Variables porte « Poser et déployer »", () => {
    expect(
      readFileSync(join(source, "pages/services/VariablesTab.tsx"), "utf8"),
    ).toContain("variables.put_and_deploy");
  });

  test("TestR_D3_2 : aucune valeur dans le stockage du navigateur", () => {
    for (const file of ["pages/services/VariablesTab.tsx", "api/directory.ts"]) {
      expect(readFileSync(join(source, file), "utf8"), file).not.toMatch(
        /localStorage|sessionStorage|indexedDB/,
      );
    }
  });
});
