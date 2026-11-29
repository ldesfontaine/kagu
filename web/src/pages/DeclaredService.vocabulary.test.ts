/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// G-17 (06-interface) : « Unité » ne s'affiche pas, on écrit « Conteneurs ».
// Le test lit les catalogues et les clés posées par la fiche d'un service ;
// l'unité systemd d'un binaire garde son nom, c'est un autre objet.

const catalogs = ["fr", "en"] as const;
// Le mot entier, accent compris : \b ne voit pas « é » comme une lettre.
const bareUnit = /\bunit(?:é|e)?s?(?![a-zéè])/i;

function readCatalog(language: string): Map<string, string> {
  const text = readFileSync(join(import.meta.dirname, "../../../internal/kit/lang", `${language}.toml`), "utf8");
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

// Les clés écrites en dur (aussi dans un ternaire) par la page, et par la carte de déploiement qu'elle porte.
function staticKeys(file: string): string[] {
  const source = readFileSync(join(import.meta.dirname, "..", file), "utf8");
  return [...source.matchAll(/"([a-z]+\.[a-z0-9_]+)"/g)].flatMap((match) => (match[1] === undefined ? [] : [match[1]]));
}

test("TestR_G_17_UnitIsNeverShownOnTheServiceSheet : les mots de la fiche service", () => {
  const keys = [...new Set([...staticKeys("pages/DeclaredService.tsx"), ...staticKeys("components/DeployCard.tsx"), "directory.col_units", "directory.step_units"])];
  expect(keys.length).toBeGreaterThan(20);
  for (const language of catalogs) {
    const catalog = readCatalog(language);
    for (const key of keys) {
      const value = catalog.get(key);
      if (value === undefined) {
        continue;
      }
      // Une phrase qui parle de systemd parle de l'unité systemd d'un binaire.
      if (/systemd/i.test(value)) {
        continue;
      }
      expect(value, `${language} ${key} = « ${value} »`).not.toMatch(bareUnit);
    }
  }
});

test("TestR_G_17_ServiceSheetTitleIsContainers : le titre de la carte et la colonne", () => {
  const catalog = readCatalog("fr");
  expect(catalog.get("directory.units_title")).toBe("Conteneurs");
  expect(catalog.get("directory.col_units")).toBe("Conteneurs");
  expect(catalog.get("deploy.plan_units")).toBe("Conteneurs");
  expect(readCatalog("en").get("directory.units_title")).toBe("Containers");
});
