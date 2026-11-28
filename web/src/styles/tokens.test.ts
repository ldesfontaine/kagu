import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

// Le garde-fou des jetons : une valeur de style ne s'écrit que dans
// _tokens.scss. Ce test compte, feuille par feuille, les valeurs en dur
// (couleur, taille de texte, rayon, espace, empilement) et les compare au
// plafond de tokens-baseline.json. Le plafond ne peut que baisser : c'est un
// cliquet. Une feuille neuve part à zéro.
//
// Même cliquet pour les balises nues des feuilles de pages (`h3 {`, `li {`) :
// une page compose des composants, elle ne restyle pas une balise. Leur
// plafond est bare-tags-baseline.json.
//
// Baisser le plafond après un nettoyage :
//   UPDATE_TOKENS_BASELINE=1 npx vitest run src/styles/tokens.test.ts

const here = dirname(fileURLToPath(import.meta.url));
const src = join(here, "..");
const baselinePath = join(here, "tokens-baseline.json");
const bareTagsBaselinePath = join(here, "bare-tags-baseline.json");

// Les feuilles où une valeur a le droit de s'écrire.
const exempt = new Set(["styles/_tokens.scss", "styles/_breakpoints.scss", "styles/_fonts.scss"]);

const sized = /^(font-size|border-radius|border-(top|bottom)-(left|right)-radius|gap|row-gap|column-gap|padding(-(top|right|bottom|left|inline|block))?|margin(-(top|right|bottom|left|inline|block))?)$/;

// Les balises qu'une feuille de page ne stylise pas directement.
const tags = [
  "a", "abbr", "article", "aside", "b", "blockquote", "button", "caption", "code", "dd", "details",
  "dialog", "div", "dl", "dt", "em", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2",
  "h3", "h4", "h5", "h6", "header", "hr", "i", "img", "input", "kbd", "label", "legend", "li", "main",
  "nav", "ol", "optgroup", "option", "p", "pre", "progress", "section", "select", "small", "span",
  "strong", "summary", "svg", "table", "tbody", "td", "textarea", "tfoot", "th", "thead", "time", "tr", "ul",
];
const startsWithTag = new RegExp(`^(${tags.join("|")})(?![\\w-])`);

function walk(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return walk(path);
    return entry.name.endsWith(".scss") ? [path] : [];
  });
}

// Les valeurs en dur d'une feuille : une entrée par déclaration fautive.
export function hardcoded(scss: string): string[] {
  const found: string[] = [];
  const text = scss.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "");
  for (const match of text.matchAll(/(^|[;{\s])([a-z-]+)\s*:\s*([^;{}]+);/g)) {
    const property = match[2] ?? "";
    const value = (match[3] ?? "").trim();
    if (property.startsWith("--")) continue;
    const bare = value.replace(/var\([^)]*\)/g, "");
    const line = `${property}: ${value}`;
    if (/#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(/.test(bare)) found.push(line);
    else if (sized.test(property) && /\d*\.?\d+(px|rem|em)\b/.test(bare)) found.push(line);
    else if (property === "z-index" && /^-?\d+$/.test(bare.trim())) found.push(line);
  }
  return found;
}

// Les sélecteurs d'une feuille dont le sujet (le dernier maillon) est une
// balise nue : `.a h3` et `& > li` le sont, `.a .title` non.
export function bareTagSelectors(scss: string): string[] {
  const found: string[] = [];
  const text = scss.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "");
  for (const match of text.matchAll(/(?<=^|[;{}])\s*([^;{}@][^;{}]*?)\s*\{/g)) {
    for (const selector of (match[1] ?? "").split(",")) {
      const subject = selector.trim().split(/[\s>+~]+/).filter(Boolean).at(-1) ?? "";
      if (startsWithTag.test(subject)) found.push(selector.trim());
    }
  }
  return found;
}

function count(find: (scss: string) => string[], under = ""): Record<string, number> {
  const counts: Record<string, number> = {};
  for (const path of walk(join(src, under))) {
    const name = relative(src, path).split("\\").join("/");
    if (exempt.has(name)) continue;
    const n = find(readFileSync(path, "utf8")).length;
    if (n > 0) counts[name] = n;
  }
  return Object.fromEntries(Object.entries(counts).sort(([a], [b]) => a.localeCompare(b)));
}

function readBaseline(path: string): Record<string, number> {
  return JSON.parse(readFileSync(path, "utf8"));
}

// Les feuilles au-dessus de leur plafond.
function overCeiling(now: Record<string, number>, baseline: Record<string, number>, what: string): string[] {
  return Object.entries(now)
    .filter(([name, n]) => n > (baseline[name] ?? 0))
    .map(([name, n]) => `${name} : ${n} ${what}, plafond ${baseline[name] ?? 0}`);
}

// Les plafonds plus hauts que ce qui reste : à baisser.
function staleCeiling(now: Record<string, number>, baseline: Record<string, number>): string[] {
  return Object.entries(baseline)
    .filter(([name, n]) => (now[name] ?? 0) < n)
    .map(([name, n]) => `${name} : plafond ${n}, il en reste ${now[name] ?? 0}`);
}

describe("jetons", () => {
  it("reconnaît une valeur en dur et laisse passer un jeton", () => {
    expect(hardcoded(".a { padding: 10px 14px; color: #fff; z-index: 11; }")).toHaveLength(3);
    expect(hardcoded(".a { padding: var(--space-3) 0; color: var(--ink); z-index: var(--z-menu); width: 240px; }")).toHaveLength(0);
    expect(hardcoded(".a { // gap: 6px;\n gap: var(--space-2); }")).toHaveLength(0);
  });

  it("aucune feuille ne dépasse son plafond de valeurs en dur", () => {
    const now = count(hardcoded);
    if (process.env.UPDATE_TOKENS_BASELINE) {
      writeFileSync(baselinePath, JSON.stringify(now, null, 2) + "\n");
      return;
    }
    const over = overCeiling(now, readBaseline(baselinePath), "valeurs en dur");
    expect(over, "Remplacer ces valeurs par un jeton de _tokens.scss").toEqual([]);
  });

  it("reconnaît une balise nue et laisse passer une classe", () => {
    expect(bareTagSelectors(".a h3 { color: red; } li { margin: 0; }")).toEqual([".a h3", "li"]);
    expect(bareTagSelectors(".a { & > li, .b span:first-child { gap: 0; } }")).toEqual(["& > li", ".b span:first-child"]);
    expect(bareTagSelectors(".a .title { } .b { &:hover { } } .label { } @media (max-width: 1px) { .c { } }")).toEqual([]);
  });

  it("aucune feuille de page ne stylise une balise nue au-delà de son plafond", () => {
    const now = count(bareTagSelectors, "pages");
    if (process.env.UPDATE_TOKENS_BASELINE) {
      writeFileSync(bareTagsBaselinePath, JSON.stringify(now, null, 2) + "\n");
      return;
    }
    const over = overCeiling(now, readBaseline(bareTagsBaselinePath), "balises nues");
    expect(over, "Composer avec web/src/components au lieu de styler la balise").toEqual([]);
  });

  it("le plafond suit les nettoyages", () => {
    if (process.env.UPDATE_TOKENS_BASELINE) return;
    const stale = [
      ...staleCeiling(count(hardcoded), readBaseline(baselinePath)),
      ...staleCeiling(count(bareTagSelectors, "pages"), readBaseline(bareTagsBaselinePath)),
    ];
    expect(stale, "Baisser le plafond : UPDATE_TOKENS_BASELINE=1 npx vitest run src/styles/tokens.test.ts").toEqual([]);
  });
});
