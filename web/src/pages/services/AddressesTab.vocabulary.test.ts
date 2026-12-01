/// <reference types="node" />
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// T07-04 : R-D5-10 : à l'écran l'objet s'appelle
// « Adresse » ; « Publication » reste la page de statut d'un projet. P27 :
// l'onglet « Adresses » se compose avec Verdict, sans copie ni balise de base.
// Le test lit les catalogues et le source de l'onglet, sur le patron de
// DeclaredService.vocabulary.test.ts.

const catalogs = ["fr", "en"] as const;
const tabFile = "pages/services/AddressesTab.tsx";

function readCatalog(language: string): Map<string, string> {
  const text = readFileSync(join(import.meta.dirname, "../../../../internal/kit/lang", `${language}.toml`), "utf8");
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

function addressEntries(language: string): [string, string][] {
  return [...readCatalog(language)].filter(([key]) => key.startsWith("address."));
}

test("TestR_D5_10_TheObjectIsCalledAddress : le nom de l'objet et de l'onglet", () => {
  const french = readCatalog("fr");
  expect(french.get("address.object")).toBe("Adresse");
  expect(french.get("address.tab")).toBe("Adresses");
  const english = readCatalog("en");
  expect(english.get("address.object")).toBe("Address");
  expect(english.get("address.tab")).toBe("Addresses");
});

test("TestR_D5_10_PublicationIsNeverTheNameOfAnAddress : aucune phrase d'adresse ne dit « publication »", () => {
  for (const language of catalogs) {
    const entries = addressEntries(language);
    expect(entries.length, `${language} : la section [address] est vide`).toBeGreaterThan(5);
    for (const [key, value] of entries) {
      expect(value, `${language} ${key} = « ${value} »`).not.toMatch(/publication|publish|publi(?:é|e)e?s?\b/i);
    }
  }
});

test("TestR_D5_7_EveryTodoSentenceHasItsKeys : les phrases « ce qu'il reste à faire » du verdict", () => {
  // Le serveur rend la clé et ses arguments, le front traduit ; une clé absente
  // s'afficherait entre crochets.
  const expected = ["address.todo_a_record", "address.todo_a_record_box", "address.todo_elsewhere", "address.todo_forbidden"];
  for (const language of catalogs) {
    const catalog = readCatalog(language);
    for (const key of expected) {
      expect(catalog.get(key), `${language} ${key}`).toBeTruthy();
    }
  }
  // La phrase de l'enregistrement A dit le nom et l'adresse, par arguments.
  expect(readCatalog("fr").get("address.todo_a_record")).toMatch(/enregistrement A/);
});

test("TestR_D5_7_TheTabIsComposedFromAddressVerdict (P27) : l'onglet n'écrit ni le verdict ni une balise de base", () => {
  const path = join(import.meta.dirname, "..", "..", tabFile);
  expect(existsSync(path), `${tabFile} n'existe pas encore`).toBe(true);
  const source = readFileSync(path, "utf8");
  expect(source).toMatch(/components\/AddressVerdict"/);
  expect(source).not.toMatch(/function AddressVerdict/);
  expect(source).not.toMatch(/<(button|table|input|select)\b/);
});

test("TestR_D5_7_AddressVerdictIsComposedFromVerdictCertificatePillAndAddressCheck (P27) : un composant partagé, une fois", () => {
  const source = readFileSync(join(import.meta.dirname, "..", "..", "components/AddressVerdict.tsx"), "utf8");
  expect(source).toMatch(/\.\/Verdict"/);
  expect(source).toMatch(/\.\/Certificate"/);
  expect(source).toMatch(/CheckResult[^]*\.\/CertificateCheck"/);
  expect(source).not.toMatch(/<(button|table|input|select)\b/);
});
