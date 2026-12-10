/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

// T06-27 : le .env entier quitte la route, le client et la
// fenêtre « Déployer ». Le corps n'a plus que variables (T06-25) ; le refus
// d'un jeton a sa clé dans les deux catalogues. Ces tests lisent le source et
// les catalogues : ils compilent sans le code du ticket.

const source = join(import.meta.dirname, "..");
const catalogs = ["fr", "en"] as const;

// Les clés du .env entier, qui disparaissent avec lui.
// Composées : un littéral serait lu par la garde des clés du front.
const goneKeys = ["label", "help", "too_large", "invalid"].map((name) => `deploy.env_${name}`);

function readCatalog(language: string): Map<string, string> {
  const text = readFileSync(join(source, "../../internal/kit/lang", `${language}.toml`), "utf8");
  const values = new Map<string, string>();
  let section = "";
  for (const line of text.split("\n")) {
    const heading = /^\[([^\]]+)\]$/.exec(line);
    if (heading?.[1] !== undefined) {
      section = heading[1];
      continue;
    }
    const entry = /^([a-z0-9_]+) = "(.*)"$/.exec(line);
    if (entry?.[1] !== undefined && entry[2] !== undefined) {
      values.set(`${section}.${entry[1]}`, entry[2]);
    }
  }
  return values;
}

function functionBody(text: string, name: string): string {
  const start = text.indexOf(`export async function ${name}(`);
  if (start < 0) {
    return "";
  }
  const end = text.indexOf("\n}\n", start);
  return text.slice(start, end < 0 ? undefined : end);
}

// Les fichiers .ts et .tsx de web/src, tests compris sauf celui-ci.
function sourceFiles(directory: string): string[] {
  return readdirSync(directory).flatMap((name) => {
    const path = join(directory, name);
    if (statSync(path).isDirectory()) {
      return sourceFiles(path);
    }
    return /\.tsx?$/.test(name) && name !== "DeployCard.variables.test.ts" ? [path] : [];
  });
}

describe("T06-27 : le .env entier quitte l'écran", () => {
  test("deployService n'envoie plus env", () => {
    const body = functionBody(readFileSync(join(source, "api/directory.ts"), "utf8"), "deployService");
    expect(body).not.toBe("");
    expect(body).not.toMatch(/\benv\b/);
    expect(body).toMatch(/\bvariables\b/);
  });

  test("la fenêtre « Déployer » n'a plus de champ .env", () => {
    const card = readFileSync(join(source, "components/DeployCard.tsx"), "utf8");
    expect(card).not.toMatch(/setEnv|deploy-env|deploy\.env_/);
  });

  test("aucun fichier de web/src ne cite une clé du .env entier", () => {
    for (const path of sourceFiles(source)) {
      const text = readFileSync(path, "utf8");
      for (const key of goneKeys) {
        expect(text.includes(key), `${path} cite ${key}`).toBe(false);
      }
    }
  });

  test.each(catalogs)("catalogue %s : les clés du .env entier sont retirées", (language) => {
    const catalog = readCatalog(language);
    for (const key of goneKeys) {
      expect(catalog.has(key), `${language} garde ${key}`).toBe(false);
    }
  });

  test.each(catalogs)("catalogue %s : le refus d'un jeton a son libellé", (language) => {
    const value = readCatalog(language).get("deploy.variables_from_token");
    expect(value, `${language} deploy.variables_from_token`).toBeDefined();
    expect(value).not.toBe("");
  });

  // Garde : la clé du jeton de mcp-maison (api_token.env_label) n'est pas le
  // .env d'un service ; elle reste.
  test("api_token.env_label reste", () => {
    for (const language of catalogs) {
      expect(readCatalog(language).has("api_token.env_label")).toBe(true);
    }
  });
});
