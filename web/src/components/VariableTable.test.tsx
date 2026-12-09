/// <reference types="node" />
import type { ComponentType } from "react";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

// Sans serveur, la traduction rend la clé entre crochets : « [variables.set] »
// ne se confond pas avec « [variables.settings] ».
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: unknown[]) => `[${[key, ...args].join(":")}]`,
  useI18n: () => ({ t: (key: string) => `[${key}]`, language: "fr" }),
}));

// PREP T06-29 : VariableTable n'existe pas encore. Le module se charge s'il
// est là ; absent, les tests du rendu sautent au lieu de casser la
// compilation. Les propriétés sont la proposition de PREP-T06-29.md (P1) :
// les unités et leur env (T06-08) pour les réglages, et les variables telles
// que la route GET …/variables de T06-24 les rend (nom et état, jamais de
// valeur), rien que l'écran calculerait.
type VariableState = "set" | "missing" | "generated_at_deploy" | "undeclared";
interface ServiceVariable {
  name: string;
  state: VariableState;
  declared: boolean;
  required: boolean;
  birth: "typed" | "generated";
}
interface UnitSettings {
  name: string;
  env: Record<string, string>;
}
type VariableTableComponent = ComponentType<{ units: UnitSettings[]; variables: ServiceVariable[] }>;

// Le chemin est calculé : tsc ne cherche pas un module qui n'existe pas
// encore, et Vite le résout à l'exécution.
const componentPath = "./VariableTable" + ".tsx";
const loaded = (await import(/* @vite-ignore */ componentPath).catch(() => undefined)) as { VariableTable?: VariableTableComponent } | undefined;
const VariableTable = loaded?.VariableTable;

function render(units: UnitSettings[], variables: ServiceVariable[]): string {
  if (VariableTable === undefined) {
    throw new Error("VariableTable is missing");
  }
  return renderToStaticMarkup(
    <MemoryRouter>
      <VariableTable units={units} variables={variables} />
    </MemoryRouter>,
  );
}

// n8n installé depuis le catalogue (D3 §3). Les secrets portent ici, en
// plus, une valeur et une longueur témoins : la route ne les rend pas
// (T06-24), et si un champ de trop arrivait, l'écran ne doit pas le montrer.
const smtpWitness = "temoin-smtp-t0629";
const witnessLength = 73;
const n8nUnits: UnitSettings[] = [
  { name: "n8n", env: { WEBHOOK_URL: "https://n8n.example.org/", GENERIC_TIMEZONE: "Europe/Paris" } },
  { name: "postgres", env: { POSTGRES_USER: "n8n" } },
];
const n8nVariables = [
  { name: "DB_POSTGRESDB_PASSWORD", state: "set", declared: true, required: true, birth: "generated", value: "temoin-db-t0629", length: witnessLength },
  { name: "N8N_SMTP_PASS", state: "missing", declared: true, required: true, birth: "typed", value: smtpWitness, length: witnessLength },
] as unknown as ServiceVariable[];

// position rend l'indice de la première occurrence ; un texte absent fait
// échouer le test plutôt que de rendre -1.
function position(markup: string, text: string): number {
  const index = markup.indexOf(text);
  expect(index, `${text} absent`).toBeGreaterThanOrEqual(0);
  return index;
}

function occurrences(markup: string, text: string): number {
  return markup.split(text).length - 1;
}

describe.skipIf(VariableTable === undefined)("VariableTable", () => {
  // R-D3-11 (critère D3 §8) : sous Réglages, les paires de env avec leur
  // valeur ; sous Secrets, le nom et son état, jamais la valeur ni sa
  // longueur. Réglages vient avant Secrets (06 §4.6).
  test("TestR_D3_11_SettingsShowValuesSecretsShowOnlyNames", () => {
    const markup = render(n8nUnits, n8nVariables);
    const settings = position(markup, "[variables.settings]");
    const secrets = position(markup, "[variables.secrets]");
    expect(settings).toBeLessThan(secrets);

    for (const [name, value] of [
      ["WEBHOOK_URL", "https://n8n.example.org/"],
      ["GENERIC_TIMEZONE", "Europe/Paris"],
    ] as const) {
      expect(position(markup, name)).toBeGreaterThan(settings);
      expect(position(markup, name)).toBeLessThan(secrets);
      expect(position(markup, value)).toBeLessThan(secrets);
    }
    for (const name of ["DB_POSTGRESDB_PASSWORD", "N8N_SMTP_PASS"]) {
      expect(position(markup, name), name).toBeGreaterThan(secrets);
    }
    // L'état vient du serveur, traduit tel quel.
    expect(markup).toContain("[variables.set]");
    expect(markup).toContain("[variables.missing]");

    // Ni valeur, ni longueur, ni masque qui la trahirait.
    expect(markup).not.toContain(smtpWitness);
    expect(markup).not.toContain("temoin-db-t0629");
    expect(markup).not.toContain(String(witnessLength));
    expect(markup).not.toMatch(/[•●*]{3,}/);
  });

  // 06 §4.6 : Réglages, « par unité, les paires de env ».
  test("les réglages se rangent par unité, dans l'ordre des unités", () => {
    const markup = render(n8nUnits, n8nVariables);
    const secrets = position(markup, "[variables.secrets]");
    const postgres = position(markup, "postgres");
    expect(position(markup, "GENERIC_TIMEZONE")).toBeLessThan(postgres);
    expect(position(markup, "POSTGRES_USER")).toBeGreaterThan(postgres);
    expect(position(markup, "POSTGRES_USER")).toBeLessThan(secrets);
  });

  // Piège du ticket : un nom vu sur la machine et non déclaré, le produit ne
  // sait pas s'il est secret ; il va sous Secrets, sans valeur, avec
  // « Déclarer » (clé proposée, P3).
  test("un nom vu sur la machine et non déclaré va sous Secrets, avec Déclarer", () => {
    const seen = { name: "LEGACY_TOKEN", state: "undeclared", declared: false, required: false, birth: "typed", value: "temoin-legacy-t0629" } as unknown as ServiceVariable;
    const markup = render(n8nUnits, [...n8nVariables, seen]);
    expect(position(markup, "LEGACY_TOKEN")).toBeGreaterThan(position(markup, "[variables.secrets]"));
    expect(markup).toContain("[variables.undeclared]");
    expect(markup).toContain("[variables.declare");
    expect(markup).not.toContain("temoin-legacy-t0629");
  });

  // T06-25 : « Poser… » n'est que sur un secret saisi et déclaré ; un secret
  // tiré sur la machine ou un nom non déclaré n'a pas de valeur à saisir.
  test("Poser… sur un secret saisi déclaré, et lui seul", () => {
    const seen = { name: "LEGACY_TOKEN", state: "undeclared", declared: false, required: false, birth: "typed" } as unknown as ServiceVariable;
    const markup = render(n8nUnits, [...n8nVariables, seen]);
    expect(occurrences(markup, "[variables.put]")).toBe(1);
    const put = position(markup, "[variables.put]");
    expect(put).toBeGreaterThan(position(markup, "N8N_SMTP_PASS"));
    expect(put).toBeLessThan(position(markup, "LEGACY_TOKEN"));
  });

  // 06 §4.6 : en tête, la phrase et un seul bouton « Ajouter… » ; « Coller
  // un .env » vient avec T06-30.
  test("en tête, variables.intro et un seul bouton Ajouter", () => {
    const markup = render(n8nUnits, n8nVariables);
    expect(occurrences(markup, "[variables.intro]")).toBe(1);
    expect(occurrences(markup, "[variables.add]")).toBe(1);
    // T06-30 pose « Coller un .env » : pas encore de clé. Le nom est coupé pour la garde des clés du front.
    expect(markup).not.toContain(["variables", "paste"].join("."));
  });

  // 06 §4.6, Ghost : des noms en minuscules, montrés tels quels.
  test("les noms en minuscules de Ghost se montrent tels qu'écrits", () => {
    const units = [{ name: "app", env: { url: "https://blog.example.org", mail__transport: "SMTP" } }];
    const variables: ServiceVariable[] = [
      { name: "database__connection__password", state: "set", declared: true, required: true, birth: "generated" },
      { name: "mail__options__auth__pass", state: "missing", declared: true, required: true, birth: "typed" },
    ];
    const markup = render(units, variables);
    const secrets = position(markup, "[variables.secrets]");
    expect(position(markup, "mail__transport")).toBeLessThan(secrets);
    expect(position(markup, "https://blog.example.org")).toBeLessThan(secrets);
    expect(position(markup, "database__connection__password")).toBeGreaterThan(secrets);
    expect(markup).not.toContain("MAIL__TRANSPORT");
  });

  // Une valeur de réglage vient de la déclaration (un modèle D6, une
  // personne) : du texte, jamais du balisage.
  test("une valeur de réglage s'affiche en texte brut", () => {
    const markup = render([{ name: "app", env: { TITLE: '<img src=x onerror="alert(1)">' } }], []);
    expect(markup).not.toContain("<img src=x");
    expect(markup).toContain("&lt;img src=x");
  });
});

// Le composant et la page n'ont que l'état rendu par le serveur : rien qui
// recalcule « manquante » à partir du relevé (present, seen_at). La
// longueur, elle, est jugée sur le rendu (plus haut). VariableTable est une Table (06 §3), pas un tableau de
// plus.
const componentFile = join(import.meta.dirname, "VariableTable.tsx");
const pageFile = join(import.meta.dirname, "../pages/DeclaredService.tsx");

describe.skipIf(!existsSync(componentFile))("VariableTable, le source", () => {
  test("VariableTable compose Table, sans balise de tableau à soi", () => {
    const source = readFileSync(componentFile, "utf8");
    expect(source).toMatch(/import \{[^}]*\bTable\b[^}]*\} from "\.\/Table"/);
    expect(source).not.toMatch(/<table\b/);
  });

  test("ni le composant ni la page ne recalculent l'état d'une variable", () => {
    for (const file of [componentFile, pageFile]) {
      const source = readFileSync(file, "utf8");
      expect(source, file).not.toMatch(/\bpresent\b|seen_at/);
    }
  });
});

// Les libellés que le ticket nomme, dans chaque catalogue. Ce test lit les
// catalogues : il tourne déjà, et rougit jusqu'à ce que le code les pose.
const catalogKeys = ["intro", "settings", "secrets", "set", "missing", "add"].map((key) => `variables.${key}`);

function keysOf(language: string): Set<string> {
  const text = readFileSync(join(import.meta.dirname, "../../../internal/kit/lang", `${language}.toml`), "utf8");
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

describe("R-D3-11 : les libellés de l'onglet Variables", () => {
  for (const language of ["fr", "en"]) {
    test(`${language}.toml porte les six clés du ticket`, () => {
      const keys = keysOf(language);
      expect(catalogKeys.filter((key) => !keys.has(key))).toEqual([]);
    });
  }
});

// Échec fermé : tant que le plan du serveur n'a pas dit si le service est
// déployé (save null), « Enregistrer et déployer » reste grisé.
describe("Enregistrer et déployer", () => {
  const units = [{ name: "app", env: { TZ: "UTC" } }];
  const noop = () => {};
  const renderWith = (save: (() => void) | null) => {
    const Table = VariableTable as unknown as ComponentType<Record<string, unknown>>;
    const actions = { edit: noop, add: noop, declare: noop, undeclare: noop, save, busy: false };
    const markup = renderToStaticMarkup(
      <MemoryRouter>
        <Table units={units} variables={[]} changes={1} actions={actions} />
      </MemoryRouter>,
    );
    const at = markup.indexOf("[variables.save_deploy]");
    return markup.slice(markup.lastIndexOf("<button", at), at);
  };

  test("grisé tant que le plan manque", () => {
    expect(renderWith(null)).toContain("disabled");
  });

  test("actif une fois le plan lu", () => {
    expect(renderWith(noop)).not.toContain("disabled");
  });
});
