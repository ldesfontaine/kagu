/// <reference types="node" />
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

// PREP T06-30 : la fenêtre « Coller un .env » (nom proposé : PasteEnvModal,
// P3). Réutilisable (QA-37) : l'onglet Variables, « Nouveau service »,
// plus tard « Un Compose » (T13-07). Elle lit dans le navigateur et rend ce
// qui s'applique à la page par onApply ; c'est la page qui envoie. Ces tests
// lisent le source et les catalogues : ils compilent sans le code du ticket.

const components = import.meta.dirname;
const modalFile = join(components, "PasteEnvModal.tsx");
const sheetPage = join(components, "../pages/services/VariablesTab.tsx");
// « Nouveau service › Une image » : ServiceWizard aujourd'hui, peut-être
// NewServiceImage après T06-13 (E4).
const newServicePages = ["ServiceWizard.tsx", "NewServiceImage.tsx"].map((name) => join(components, "../pages/services", name));

function source(file: string): string {
  return readFileSync(file, "utf8");
}

describe.skipIf(!existsSync(modalFile))("PasteEnvModal, le source", () => {
  // Piège du ticket : aucune requête ne part avant « Appliquer ». La fenêtre
  // n'a ni API ni requête : elle ne peut rien envoyer ; « Appliquer » rend
  // la main à la page (onApply).
  test("TestR_D3_12 : la fenêtre n'envoie rien, la page applique", () => {
    const text = source(modalFile);
    expect(text).not.toMatch(/^import \{[^}]*\} from "\.\.\/api|\bfetch\(|XMLHttpRequest|sendBeacon|useAction\b|useMutation\b/m);
    expect(text).toMatch(/\bonApply\b/);
  });

  // « ni gardé, ni mis dans le stockage du navigateur » : la fenêtre est
  // démontée à sa fermeture (Modal) et n'écrit nulle part.
  test("le texte collé n'est mis dans aucun stockage", () => {
    expect(source(modalFile)).not.toMatch(/localStorage|sessionStorage|indexedDB|document\.cookie/);
  });

  // R-D3-12, R-SEC-2 : les valeurs de secret ne sortent de la fenêtre que par
  // onApplyAndDeploy ; onApply les reçoit toujours vidées, et aucune page ne les
  // met dans son état ni dans un stockage.
  test("TestR_D3_12 : seul « Appliquer et déployer » reçoit les valeurs collées", () => {
    expect(source(modalFile)).toMatch(/onApply\(withoutSecretValues\(changes\), chosenUnit\)/);
    for (const file of [sheetPage, ...newServicePages.filter((page) => existsSync(page))]) {
      const text = source(file);
      expect(text, file).not.toMatch(/localStorage|sessionStorage|indexedDB|document\.cookie/);
      expect(text, file).not.toMatch(/set\w*\([^)]*secretValues/);
    }
    expect(source(sheetPage)).toMatch(/onApplyAndDeploy=\{pasteAndDeploy\}/);
    expect(source(join(components, "../pages/services/NewServiceImage.tsx"))).toMatch(/onApplyAndDeploy=\{canDeploy \? onPasteAndDeploy : undefined\}/);
  });

  // La fenêtre compose Modal, Textarea et l'aperçu de VariableTable, et lit
  // par dotenv.ts : une seule lecture.
  test("Modal, Textarea, VariableTable preview, readDotenv", () => {
    const text = source(modalFile);
    expect(text).toMatch(/import \{[^}]*\bModal\b[^}]*\} from "\.\/Modal"/);
    expect(text).toMatch(/import \{[^}]*\bTextarea\b[^}]*\} from "\.\/Field"/);
    expect(text).toMatch(/import \{[^}]*\bVariableTable\b[^}]*\} from "\.\/VariableTable"/);
    expect(text).toMatch(/import \{[^}]*\breadDotenv\b[^}]*\} from "\.\.\/lib\/dotenv"/);
    expect(text).toMatch(/\bpreview=/);
  });

  // QA-37 : la même fenêtre dans l'onglet Variables et dans « Nouveau
  // service » ; aucune page n'en écrit une seconde.
  test("la même fenêtre dans l'onglet Variables et dans Nouveau service", () => {
    expect(source(sheetPage)).toMatch(/from "(\.\.\/)+components\/PasteEnvModal"/);
    const importing = newServicePages.filter((file) => existsSync(file) && /PasteEnvModal/.test(source(file)));
    expect(importing.length).toBe(1);
  });
});

// Les libellés de la fenêtre et de l'aperçu (P5), dans chaque catalogue.
// Ce test tourne déjà et rougit jusqu'à ce que le code les pose.
const pasteKeys = [
  "paste",
  "paste_title",
  "paste_label",
  "paste_notice",
  "paste_refused",
  "paste_apply",
  "paste_apply_deploy",
  "paste_to_settings",
  "paste_to_secrets",
  "paste_name_refused",
  "paste_clash",
  "paste_value_kept",
  "birth_typed",
  "birth_generated",
].map((key) => `variables.${key}`);

function entriesOf(language: string): Map<string, string> {
  const text = readFileSync(join(components, "../../../internal/kit/lang", `${language}.toml`), "utf8");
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

describe("R-D3-12 : les libellés de « Coller un .env »", () => {
  for (const language of ["fr", "en"]) {
    test(`${language}.toml porte chaque clé de la fenêtre et de l'aperçu`, () => {
      const entries = entriesOf(language);
      expect(pasteKeys.filter((key) => !entries.has(key))).toEqual([]);
    });
  }

  // 06 §4.6 nomme le choix « Coller un .env » ; le vocabulaire d'écran
  // n'affiche jamais « mode », « observé », « géré », « libre ».
  test("fr : « Coller un .env », sans mot interdit", () => {
    const entries = entriesOf("fr");
    expect(entries.get("variables.paste")).toBe("Coller un .env");
    for (const key of pasteKeys) {
      expect(entries.get(key) ?? "", key).not.toMatch(/\b(mode|observée?s?|gérée?s?|libres?)\b/i);
    }
  });
});
