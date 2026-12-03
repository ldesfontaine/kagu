/// <reference types="node" />
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// T07-06 : la fiche de la machine dit « Domaine de base » et « Nom public »
// (06-interface.md:367, R-D5-22). P27 : le bloc se compose avec les briques de
// components/, il n'écrit ni balise de base ni phrase en dur. Le fichier est
// MachineDomains.tsx (nom proposé, PREP-T07-06 §3, étape 7) ; un autre nom
// change la seule constante ci-dessous.

const blockFile = "components/MachineDomains.tsx";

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

test("TestR_D5_6_TheBaseDomainAndThePublicNameHaveTheirWords : les deux catalogues", () => {
  for (const language of ["fr", "en"]) {
    const catalog = readCatalog(language);
    for (const key of ["machine.base_domain_set", "machine.public_name", "machine.public_name_set", "machine.base_domain_taken", "home.step_base_domain"]) {
      expect(catalog.get(key), `${language} ${key}`).toBeTruthy();
    }
  }
  expect(readCatalog("fr").get("machine.public_name_set")).toBe("Donner un nom public");
});

test("TestR_D5_6_TheBlockIsComposedAndWritesNoWordOfItsOwn (P27) : ni balise de base, ni phrase en dur", () => {
  const path = join(import.meta.dirname, "..", blockFile);
  expect(existsSync(path), `${blockFile} n'existe pas encore`).toBe(true);
  const source = readFileSync(path, "utf8");
  expect(source).not.toMatch(/<(button|table|input|select|form)\b/);
  expect(source).not.toMatch(/Domaine de base|Nom public|Donner un/);
  // Le serveur dit le refus par sa clé ; l'écran ne le recalcule pas : aucune
  // liste de fournisseurs, aucun calcul de « domaine nu » ou d'unicité côté front.
  expect(source).not.toMatch(/sslip|nip\.io|base_domain_taken/);
});

test("TestR_D5_6_TheProposedAddressComesFromTheServer : une règle, un côté", () => {
  // L'écran « Ajouter une adresse » préremplit avec ce que l'API rend ; il ne
  // compose pas <service>-<env>.<base> lui-même.
  const addresses = join(import.meta.dirname, "..", "pages/services/AddressesTab.tsx");
  if (!existsSync(addresses)) {
    return;
  }
  expect(readFileSync(addresses, "utf8")).not.toMatch(/\$\{[^}]*\}\.\$\{[^}]*(base|Base)[^}]*\}/);
});
