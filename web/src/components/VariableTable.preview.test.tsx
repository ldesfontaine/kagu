import type { ComponentType } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

// Sans serveur, la traduction rend la clé entre crochets.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: unknown[]) => `[${[key, ...args].join(":")}]`,
  useI18n: () => ({ t: (key: string) => `[${key}]`, language: "fr" }),
}));

// PREP T06-30 : VariableTable (T06-29) n'a pas encore sa propriété preview.
// Le module se charge s'il est là ; les propriétés sont la proposition de
// PREP-T06-30.md (P2) : units et variables comme T06-29, plus preview, les
// lignes lues du texte collé (dotenv.ts) avec le groupe et la naissance
// choisis, et deux gestes.
type Group = "setting" | "secret";
type Birth = "typed" | "generated";
interface PasteLine {
  name: string;
  value: string;
  help: string;
  group: Group;
  nameAllowed: boolean;
  birth: Birth;
}
interface ServiceVariable {
  name: string;
  state: "set" | "missing" | "generated_at_deploy" | "undeclared";
  declared: boolean;
  required: boolean;
  birth: Birth;
}
interface UnitSettings {
  name: string;
  env: Record<string, string>;
}
interface Preview {
  lines: PasteLine[];
  onMove: (name: string) => void;
  onBirth: (name: string, birth: Birth) => void;
}
type VariableTableComponent = ComponentType<{ units: UnitSettings[]; variables: ServiceVariable[]; preview?: Preview }>;

const componentPath = "./VariableTable" + ".tsx";
const loaded = (await import(/* @vite-ignore */ componentPath).catch(() => undefined)) as { VariableTable?: VariableTableComponent } | undefined;
const VariableTable = loaded?.VariableTable;

function render(lines: PasteLine[], units: UnitSettings[] = [], variables: ServiceVariable[] = []): string {
  if (VariableTable === undefined) {
    throw new Error("VariableTable is missing");
  }
  return renderToStaticMarkup(
    <MemoryRouter>
      <VariableTable units={units} variables={variables} preview={{ lines, onMove: () => {}, onBirth: () => {} }} />
    </MemoryRouter>,
  );
}

function position(markup: string, text: string): number {
  const index = markup.indexOf(text);
  expect(index, `${text} absent`).toBeGreaterThanOrEqual(0);
  return index;
}

function occurrences(markup: string, text: string): number {
  return markup.split(text).length - 1;
}

// Le .env.example de D3 §3, tel que readDotenv le lit (dotenv.test.ts le
// tient) : la valeur collée de STRIPE_SECRET_KEY est un témoin.
const stripeWitness = "temoin-t0630-apercu"; // gitleaks:allow
function exampleD3(): PasteLine[] {
  return [
    { name: "APP_URL", value: "https://monsite.exemple.fr", help: "Adresse publique du site", group: "setting", nameAllowed: true, birth: "typed" },
    { name: "MAIL_FROM", value: "site@exemple.fr", help: "", group: "setting", nameAllowed: true, birth: "typed" },
    { name: "DB_PASSWORD", value: "", help: "Mot de passe de la base, partagé avec le conteneur db", group: "secret", nameAllowed: true, birth: "typed" },
    { name: "STRIPE_SECRET_KEY", value: stripeWitness, help: "", group: "secret", nameAllowed: true, birth: "typed" },
  ];
}

// Le service où l'on colle : un réglage déjà là, qui n'est pas de l'aperçu.
const currentUnits: UnitSettings[] = [{ name: "app", env: { GENERIC_TIMEZONE: "Europe/Paris" } }];

describe.skipIf(VariableTable === undefined)("VariableTable, preview", () => {
  // R-D3-12 (critère D3 §8) : l'aperçu du .env.example de §3 : APP_URL et
  // MAIL_FROM sous Réglages avec leur valeur, APP_URL avec son aide,
  // DB_PASSWORD et STRIPE_SECRET_KEY sous Secrets ; jamais la valeur collée
  // d'un secret, seulement qu'elle est gardée dans la page.
  test("TestR_D3_12_ThePreviewOfTheExampleShowsSettingsAndSecretNames", () => {
    const markup = render(exampleD3(), currentUnits);
    const settings = position(markup, "[variables.settings]");
    const secrets = position(markup, "[variables.secrets]");
    expect(settings).toBeLessThan(secrets);
    for (const text of ["APP_URL", "https://monsite.exemple.fr", "Adresse publique du site", "MAIL_FROM", "site@exemple.fr"]) {
      expect(position(markup, text), text).toBeGreaterThan(settings);
      expect(position(markup, text), text).toBeLessThan(secrets);
    }
    for (const text of ["DB_PASSWORD", "STRIPE_SECRET_KEY", "Mot de passe de la base, partagé avec le conteneur db"]) {
      expect(position(markup, text), text).toBeGreaterThan(secrets);
    }
    expect(markup).not.toContain(stripeWitness);
    expect(occurrences(markup, "[variables.paste_value_kept]")).toBe(1);
    expect(markup).toContain("[variables.birth_typed]");
    expect(markup).toContain("[variables.birth_generated]");
  });

  // Chaque ligne change de groupe d'un clic (06 §4.6, R-D3-12).
  test("chaque ligne a son geste pour changer de groupe", () => {
    const markup = render(exampleD3());
    expect(occurrences(markup, "[variables.paste_to_secrets]")).toBe(2);
    expect(occurrences(markup, "[variables.paste_to_settings]")).toBe(2);
  });

  // L'aperçu montre ce qui sera appliqué, rien d'autre : ni les réglages
  // déjà là, ni « Ajouter… ».
  test("l'aperçu ne montre que les lignes collées", () => {
    const markup = render(exampleD3(), currentUnits);
    expect(markup).not.toContain("Europe/Paris");
    expect(markup).not.toContain("[variables.add]");
  });

  // Un nom hors du motif de D1 : la ligne se montre refusée, sans sa valeur
  // ni geste.
  test("une ligne au nom refusé se montre refusée, sans valeur", () => {
    const refused: PasteLine = { name: "A.B", value: "valeur-refusee-t0630", help: "", group: "setting", nameAllowed: false, birth: "typed" };
    const markup = render([...exampleD3(), refused]);
    expect(markup).toContain("A.B");
    expect(occurrences(markup, "[variables.paste_name_refused]")).toBe(1);
    expect(markup).not.toContain("valeur-refusee-t0630");
    expect(occurrences(markup, "[variables.paste_to_secrets]") + occurrences(markup, "[variables.paste_to_settings]")).toBe(4);
  });

  // Un nom présent dans l'autre groupe du service est signalé (R-D3-6) :
  // APP_URL déjà secret, DB_PASSWORD déjà réglage.
  test("un nom déjà dans l'autre groupe est signalé", () => {
    const variables: ServiceVariable[] = [{ name: "APP_URL", state: "missing", declared: true, required: false, birth: "typed" }];
    const units: UnitSettings[] = [{ name: "app", env: { DB_PASSWORD: "en-clair" } }];
    const markup = render(exampleD3(), units, variables);
    expect(occurrences(markup, "[variables.paste_clash]")).toBe(2);
    expect(markup).not.toContain("en-clair");
  });

  // Un secret choisi « tiré sur la machine » : sa valeur collée ne part pas,
  // l'aperçu ne dit plus qu'elle est gardée.
  test("un secret tiré n'annonce aucune valeur gardée", () => {
    const lines = exampleD3().map((line) => (line.name === "STRIPE_SECRET_KEY" ? { ...line, birth: "generated" as const } : line));
    const markup = render(lines);
    expect(markup).not.toContain("[variables.paste_value_kept]");
    expect(markup).not.toContain(stripeWitness);
  });

  // Le texte collé vient d'ailleurs : une valeur ou une aide hostile reste
  // du texte.
  test("une valeur ou une aide hostile s'affiche en texte brut", () => {
    const hostile: PasteLine = { name: "TITLE", value: '<img src=x onerror="alert(1)">', help: "<script>alert(2)</script>", group: "setting", nameAllowed: true, birth: "typed" };
    const markup = render([hostile]);
    expect(markup).not.toContain("<img src=x");
    expect(markup).not.toContain("<script>alert(2)");
    expect(markup).toContain("&lt;img src=x");
  });
});
