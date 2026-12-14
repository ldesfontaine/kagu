/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";

import { PlainText } from "./PlainText";

// Le texte témoin : une séquence d'échappement, un lien, du balisage de
// mise en forme, un caractère de sens d'écriture (U+202E).
const witness = "\u001b[31mrouge\u001b[0m <a href=\"https://example.test\">lien</a> **gras** \u202eabc";

const sourceRoot = join(import.meta.dirname, "..");

function readSources(): { path: string; text: string }[] {
  const found: { path: string; text: string }[] = [];
  const walk = (directory: string) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        walk(path);
      } else if (/\.tsx$/.test(entry.name) && !/\.test\.tsx$/.test(entry.name)) {
        found.push({ path: relative(sourceRoot, path).split("\\").join("/"), text: readFileSync(path, "utf8") });
      }
    }
  };
  walk(sourceRoot);
  return found;
}

describe("PlainText", () => {
  // R-G1-4 : un texte de tiers s'affiche tel quel, en texte : aucun élément
  // créé, aucun lien, aucune mise en forme.
  test("TestR_G1_4_ThirdPartyTextIsShownAsText : le texte témoin n'est ni interprété ni lié", () => {
    const markup = renderToStaticMarkup(<PlainText text={witness} />);
    expect(markup).toBe(`<span class="plain-text mono">${witness.replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;")}</span>`);
    expect(markup).toContain("\u001b[31m");
    expect(markup).toContain("**gras**");
    expect(markup).toContain("\u202e");
    // Un seul élément, le sien : ni lien, ni gras, ni autre balise.
    expect(markup.match(/<[a-z]+/g)).toEqual(["<span"]);
    expect(markup).not.toContain("<a");
    expect(markup).not.toContain("<strong");
    expect(markup).not.toMatch(/<a[ >]/);
  });

  test("TestR_G1_4_ThirdPartyTextIsShownAsText : sa source se dit au-dessus, le texte reste du texte", () => {
    const markup = renderToStaticMarkup(<PlainText source="journal du conteneur app" text={witness} />);
    expect(markup.indexOf("journal du conteneur app")).toBeLessThan(markup.indexOf("rouge"));
    expect(markup.match(/<[a-z]+/g)).toEqual(["<span", "<span", "<span"]);
    expect(markup).not.toMatch(/<a[ >]/);
  });

  // Un seul rendu brut dans web/src : LogViewer, les sorties de run et les
  // détails d'étape passent par PlainText ; aucune autre source ne pose une
  // ligne de journal ni une sortie dans un élément à elle.
  test("TestR_G1_4_ThirdPartyTextIsShownAsText : LogViewer passe par PlainText, un seul rendu brut", () => {
    const sources = readSources();
    const viewer = sources.find((file) => file.path === "components/LogViewer.tsx");
    expect(viewer?.text).toContain('import { PlainText } from "./PlainText"');
    expect(viewer?.text).toContain("<PlainText");
    expect(viewer?.text).not.toMatch(/>\{line\.text\}</);
    // Le rendu brut (chasse fixe, retours gardés) n'est défini que par PlainText.
    expect(sources.filter((file) => file.text.includes('"plain-text')).map((file) => file.path)).toEqual(["components/PlainText.tsx"]);
    // Les autres textes de tiers n'y échappent pas.
    for (const path of ["components/StepTrail.tsx", "components/DeployCard.tsx", "components/FailureExits.tsx", "components/Diagnosis.tsx", "components/CapturedLines.tsx"]) {
      expect(sources.find((file) => file.path === path)?.text, path).toContain("<PlainText");
    }
    for (const path of ["components/LogViewer.tsx", "components/StepTrail.tsx", "components/FailureExits.tsx", "components/Diagnosis.tsx", "components/CapturedLines.tsx"]) {
      expect(sources.find((file) => file.path === path)?.text, path).not.toMatch(/<pre[ >]/);
    }
  });
});
