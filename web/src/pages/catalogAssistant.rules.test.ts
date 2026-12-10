/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// PREP T08-04 : « une règle, un côté ». Le serveur dit ce que l'assistant
// préremplit (le projet, « production », l'adresse en -preprod, « Ne pas
// indexer », le nom en -2, les machines grisées et leur ligne `grant`) ; le
// front l'affiche, sans le recalculer, et ne garde aucun secret. Ces gardes
// lisent les sources de l'assistant et de la carte de demande : elles sautent
// tant que ces fichiers n'existent pas. Non exécuté ici (pas de node_modules).

const sourceRoot = join(import.meta.dirname, "..");

// L'assistant, la fiche, la carte de demande et l'accès à l'API du catalogue.
const assistantFile = /(^|\/)(api\/catalog|lib\/catalog|lib\/install|components\/(Install|Model|VerbRequest)|pages\/(Catalog|Install)|pages\/catalog\/)/;

function assistantSources(): { path: string; text: string }[] {
  const found: { path: string; text: string }[] = [];
  const walk = (directory: string) => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const path = join(directory, entry.name);
      if (entry.isDirectory()) {
        walk(path);
        continue;
      }
      const shown = relative(sourceRoot, path).split("\\").join("/");
      if (/\.(ts|tsx)$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) && assistantFile.test(shown)) {
        found.push({ path: shown, text: readFileSync(path, "utf8").replace(/^\s*\/\/.*$/gm, "") });
      }
    }
  };
  walk(sourceRoot);
  return found;
}

const sources = assistantSources();

describe("assistant du catalogue : le front n'a rien à recalculer ni à garder", () => {
  it.skipIf(sources.length === 0)("ne prérempli rien : ni « production », ni suffixe d'environnement, ni « -2 »", () => {
    const forbidden: [string, RegExp][] = [
      ["l'environnement par défaut (le serveur le dit : R-D6-6)", /["'`]production["'`]/],
      ["le suffixe d'une adresse hors production (R-D6-7 : le serveur le calcule)", /-\$\{\s*\w*[eE]nvironment\w*\s*\}|\+\s*["'`]-["'`]\s*\+\s*\w*[eE]nvironment/],
      ["le nom pris en « -2 » (le serveur le dit)", /["'`]-2["'`]|\+\s*["'`]-["'`]\s*\+\s*\(?\s*\w*(count|index|suffix)/i],
      ["« Ne pas indexer » décidé côté écran", /no_index\s*=\s*(?!.*response|.*data|.*form)/],
    ];
    for (const source of sources) {
      for (const [what, pattern] of forbidden) {
        expect(pattern.test(source.text), `${source.path} : ${what}`).toBe(false);
      }
    }
  });

  it.skipIf(sources.length === 0)("ne garde aucun secret : ni stockage, ni adresse, ni journal", () => {
    const forbidden: [string, RegExp][] = [
      ["un stockage du navigateur", /localStorage|sessionStorage|document\.cookie|indexedDB/],
      ["la console", /console\.(log|info|debug|warn|error)/],
      ["un secret dans une adresse", /\?[^"'`]*(secret|password)=|URLSearchParams\([^)]*secret/i],
    ];
    for (const source of sources) {
      for (const [what, pattern] of forbidden) {
        expect(pattern.test(source.text), `${source.path} : ${what}`).toBe(false);
      }
    }
  });

  it.skipIf(sources.length === 0)("n'appelle aucun autre hôte que celui de l'interface (R-D6-15 : aucune requête tierce)", () => {
    for (const source of sources) {
      expect(/https?:\/\/(?!localhost)/.test(source.text), `${source.path} : une adresse absolue`).toBe(false);
    }
  });

  it.skipIf(sources.length === 0)("n'écrit aucune phrase de l'assistant en dur : tout passe par les catalogues de langue", () => {
    const sentences = [/Crée ton compte maintenant/i, /le premier venu/i, /tirés sur la machine/i, /Plus de réglages/i, /Ne pas indexer/i, /Mettre à jour l'agent/i, /Ce que ça ajoute/i];
    for (const source of sources) {
      for (const sentence of sentences) {
        expect(sentence.test(source.text), `${source.path} : ${sentence}`).toBe(false);
      }
    }
  });

  it.skipIf(sources.length === 0)("n'affiche aucun mot interdit : mode, observé, géré, libre", () => {
    for (const source of sources) {
      expect(/["'`>][^"'`<]*\b(mode|observé|géré|libre)\b[^"'`<]*["'`<]/i.test(source.text), `${source.path} : un mot interdit à l'écran`).toBe(false);
    }
  });
});

// Ce que les tests de page (rendu statique et vi.mock, comme Projects.test.tsx)
// tiennent au codage ; ils ne s'écrivent qu'avec la page.
describe("assistant du catalogue : la page et la carte de demande (à écrire avec elles)", () => {
  it.todo("une page, quatre champs préremplis par l'API : Projet, Environnement, Adresse, Secrets « tirés sur la machine »");
  it.todo("un secret saisi requis ouvre son champ (type mot de passe, jamais rempli d'avance) ; un facultatif reste replié");
  it.todo("sous « Plus de réglages » (SettingsFold) : le nom du service et, seulement s'il y a plusieurs machines, la machine");
  it.todo("une machine grisée dit sa raison et la ligne `grant` (LockedAction, refusal.Fix), ou « Mettre à jour l'agent »");
  it.todo("« Ne pas indexer » est cochée quand l'API le dit, et seulement alors");
  it.todo("le bouton d'installation est le seul geste : il appelle catalog.install, puis ouvre le projet sur son service (R-OBJ-10)");
  it.todo("l'écran de fin et la tuile portent l'avertissement de R-D6-14 (b) tant que la marque est ouverte, et jamais pour un modèle né installé");
  it.todo("la carte de demande d'un jeton montre « Ce que ça ajoute » (adds) en corps, sans le bouton Confirmer désactivé par la mémoire");
  it.todo("l'icône : <img src> relatif, jamais d'initiale cachée quand l'image charge, l'initiale quand l'image manque (404)");
});
