/// <reference types="node" />
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, test, vi } from "vitest";

// PREP T06-30 : dotenv.ts n'existe pas encore. Le module se charge s'il est
// là ; absent, les tests de la lecture sautent au lieu de casser la
// compilation. Les types sont la proposition de PREP-T06-30.md (P1, P2).
type Group = "setting" | "secret";
type Birth = "typed" | "generated";

// Une ligne lue : le nom, la valeur telle que Compose la lit, l'aide (les
// lignes # contiguës au-dessus), le groupe proposé (R-D3-12) et si le nom
// tient le motif de D1 (sinon la ligne se montre refusée dans l'aperçu).
interface DotenvEntry {
  name: string;
  value: string;
  help: string;
  group: Group;
  nameAllowed: boolean;
}
// Un texte que Compose refuse est refusé entier.
type DotenvReading = { ok: true; entries: DotenvEntry[] } | { ok: false };

// Une ligne de l'aperçu : la lecture, le groupe éventuellement changé d'un
// clic, la naissance choisie pour un secret.
interface PasteLine extends DotenvEntry {
  birth: Birth;
}
// Ce que « Appliquer » écrit (service.declare) et ce que « Appliquer et
// déployer » ajoute (variables du déploiement, T06-25).
interface PasteChanges {
  settings: Record<string, string>;
  settingHelp: Record<string, string>;
  secrets: { name: string; birth: Birth; help: string }[];
  secretValues: Record<string, string>;
}
interface DotenvModule {
  readDotenv: (text: string) => DotenvReading;
  pasteChanges: (lines: PasteLine[]) => PasteChanges;
}

// Le chemin est calculé : tsc ne cherche pas un module qui n'existe pas
// encore, et Vite le résout à l'exécution.
const modulePath = "./dotenv" + ".ts";
const loaded = (await import(/* @vite-ignore */ modulePath).catch(() => undefined)) as Partial<DotenvModule> | undefined;
const readDotenv = loaded?.readDotenv;
const pasteChanges = loaded?.pasteChanges;

// Les cas dorés communs au navigateur et à l'agent (C-13).
interface GoldenVariable {
  name: string;
  value: string;
  browser?: "refused";
}
interface Golden {
  refused: boolean;
  variables: GoldenVariable[];
}
const goldenTexts = import.meta.glob<string>("../../../testdata/dotenv/*.env", { eager: true, import: "default", query: "?raw" });
const goldenReadings = import.meta.glob<Golden>("../../../testdata/dotenv/*.json", { eager: true, import: "default" });

function goldenCases(): { name: string; text: string; golden: Golden }[] {
  return Object.entries(goldenTexts).map(([path, text]) => {
    const golden = goldenReadings[path.replace(/\.env$/, ".json")];
    if (golden === undefined) {
      throw new Error(`${path} has no .json`);
    }
    return { name: path.replace(/^.*\//, ""), text, golden };
  });
}

function read(text: string): DotenvEntry[] {
  if (readDotenv === undefined) {
    throw new Error("readDotenv is missing");
  }
  const reading = readDotenv(text);
  if (!reading.ok) {
    throw new Error(`refused: ${JSON.stringify(text)}`);
  }
  return reading.entries;
}

function entryOf(entries: DotenvEntry[], name: string): DotenvEntry {
  const entry = entries.find((candidate) => candidate.name === name);
  if (entry === undefined) {
    throw new Error(`${name} absent from ${JSON.stringify(entries.map((each) => each.name))}`);
  }
  return entry;
}

// Le .env.example de D3 §3, tel qu'on le colle.
const exampleD3 = [
  "# Adresse publique du site",
  "APP_URL=https://monsite.exemple.fr",
  "MAIL_FROM=site@exemple.fr",
  "# Mot de passe de la base, partagé avec le conteneur db",
  "DB_PASSWORD=",
  "STRIPE_SECRET_KEY=sk_test_xxx",
  "",
].join("\n");

const stripeWitness = "temoin-t0630-sk-colle"; // gitleaks:allow

describe("les cas dorés de testdata/dotenv/", () => {
  test("chaque .env a son .json, et ils sont assez nombreux pour juger", () => {
    const cases = goldenCases();
    expect(cases.length).toBeGreaterThanOrEqual(12);
    expect(Object.keys(goldenReadings).length).toBe(cases.length);
    expect(cases.some((each) => each.golden.refused)).toBe(true);
    expect(cases.some((each) => each.golden.variables.some((variable) => variable.browser === "refused"))).toBe(true);
  });
});

describe.skipIf(readDotenv === undefined)("readDotenv", () => {
  // R-SEC-8 (critère D3 §8) : le navigateur lit chaque cas doré comme la
  // bibliothèque de Compose : mêmes noms, mêmes valeurs ; un nom que le cas
  // dit refusé par le navigateur se montre refusé ; un texte que Compose
  // refuse est refusé.
  test("TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases", () => {
    for (const { name, text, golden } of goldenCases()) {
      const reading = readDotenv!(text);
      if (golden.refused) {
        expect(reading.ok, name).toBe(false);
        continue;
      }
      expect(reading.ok, name).toBe(true);
      if (!reading.ok) {
        continue;
      }
      const names = reading.entries.map((entry) => entry.name);
      expect(names, name).toEqual(golden.variables.map((variable) => variable.name));
      for (const variable of golden.variables) {
        const entry = entryOf(reading.entries, variable.name);
        if (variable.browser === "refused") {
          expect(entry.nameAllowed, `${name} ${variable.name}`).toBe(false);
          continue;
        }
        expect(entry.nameAllowed, `${name} ${variable.name}`).toBe(true);
        expect(entry.value, `${name} ${variable.name}`).toBe(variable.value);
      }
    }
  });

  // R-D3-12 (critère D3 §8) : l'exemple de §3 donne APP_URL et MAIL_FROM
  // en réglages avec leur valeur, APP_URL avec son aide, DB_PASSWORD et
  // STRIPE_SECRET_KEY en secrets.
  test("TestR_D3_12 : le .env.example de D3 §3", () => {
    const entries = read(exampleD3);
    expect(entries.map((entry) => [entry.name, entry.group])).toEqual([
      ["APP_URL", "setting"],
      ["MAIL_FROM", "setting"],
      ["DB_PASSWORD", "secret"],
      ["STRIPE_SECRET_KEY", "secret"],
    ]);
    expect(entryOf(entries, "APP_URL").value).toBe("https://monsite.exemple.fr");
    expect(entryOf(entries, "APP_URL").help).toBe("Adresse publique du site");
    expect(entryOf(entries, "MAIL_FROM").help).toBe("");
    expect(entryOf(entries, "DB_PASSWORD").help).toBe("Mot de passe de la base, partagé avec le conteneur db");
    expect(entryOf(entries, "STRIPE_SECRET_KEY").help).toBe("");
  });

  // R-D3-12 : une valeur → réglage ; vide, ou un nom qui contient PASSWORD,
  // PASSWD, SECRET, KEY, TOKEN sans égard à la casse → secret. La règle est
  // prise à la lettre (P4 : MONKEY et KEYCLOAK_URL contiennent KEY).
  test("le groupe proposé suit le nom et la valeur", () => {
    const cases: [string, Group][] = [
      ["APP_URL=https://x.exemple.fr", "setting"],
      ["TIMEZONE=Europe/Paris", "setting"],
      ["EMPTY=", "secret"],
      ["BLANK=   ", "secret"],
      ['QUOTED_EMPTY=""', "secret"],
      ["DB_PASSWORD=change-me", "secret"],
      ["db_passwd=x", "secret"],
      ["My_Secret=x", "secret"],
      ["API_KEY=x", "secret"],
      ["github_token=x", "secret"],
      ["MONKEY=banane", "secret"],
      ["KEYCLOAK_URL=https://sso.exemple.fr", "secret"],
    ];
    for (const [line, group] of cases) {
      expect(read(line)[0]?.group, line).toBe(group);
    }
  });

  // L'aide : les lignes # juste au-dessus, jointes par une espace, le # et
  // les espaces ôtés ; une ligne vide coupe ; 200 caractères au plus.
  test("l'aide vient des commentaires contigus du dessus", () => {
    const entries = read(["# Première", "#  seconde  ", "A=1", "B=2 # pas une aide", "C=3", "# coupée", "", "D=4", "#", "# après un dièse seul", "E=5"].join("\n"));
    expect(entryOf(entries, "A").help).toBe("Première seconde");
    expect(entryOf(entries, "B").help).toBe("");
    expect(entryOf(entries, "C").help).toBe("");
    expect(entryOf(entries, "D").help).toBe("");
    expect(entryOf(entries, "E").help).toBe("après un dièse seul");

    const long = read(`# ${"é".repeat(250)}\nLONG=1`);
    const help = entryOf(long, "LONG").help;
    expect(Array.from(help).length).toBe(200);
    expect(help.startsWith("ééé")).toBe(true);
  });

  // Une valeur hostile reste une chaîne telle quelle : ni balisage, ni
  // interprétation ; l'écran l'échappe (test de VariableTable).
  test("une valeur hostile est lue telle quelle", () => {
    expect(entryOf(read(`TITLE='<img src=x onerror="alert(1)">'`), "TITLE").value).toBe('<img src=x onerror="alert(1)">');
  });

  // Piège du ticket : le texte collé est lu dans le navigateur. La lecture
  // ne fait aucune requête et ne touche à aucun stockage.
  describe("aucune requête, aucun stockage", () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    test("lire chaque cas doré ne fait partir aucune requête", () => {
      const fetchSpy = vi.fn();
      const storageSpy = vi.fn();
      const storage = new Proxy({}, { get: (_, key) => storageSpy(key) });
      vi.stubGlobal("fetch", fetchSpy);
      vi.stubGlobal("XMLHttpRequest", vi.fn());
      vi.stubGlobal("localStorage", storage);
      vi.stubGlobal("sessionStorage", storage);
      vi.stubGlobal("indexedDB", storage);
      for (const { text } of goldenCases()) {
        readDotenv!(text);
      }
      readDotenv!(exampleD3);
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(storageSpy).not.toHaveBeenCalled();
    });
  });
});

describe.skipIf(pasteChanges === undefined)("pasteChanges", () => {
  function linesOf(text: string, births: Record<string, Birth> = {}, values: Record<string, string> = {}): PasteLine[] {
    return read(text).map((entry) => ({
      ...entry,
      value: values[entry.name] ?? entry.value,
      birth: births[entry.name] ?? "typed",
    }));
  }

  // R-D3-12 : « Appliquer » écrit les réglages, leurs aides et les noms de
  // secrets ; la valeur collée d'un secret n'est que dans secretValues, ce
  // que « Appliquer et déployer » met dans variables (T06-25).
  test("TestR_D3_12 : aucune valeur de secret hors de secretValues", () => {
    const changes = pasteChanges!(linesOf(exampleD3, {}, { STRIPE_SECRET_KEY: stripeWitness }));
    expect(changes.settings).toEqual({ APP_URL: "https://monsite.exemple.fr", MAIL_FROM: "site@exemple.fr" });
    expect(changes.settingHelp).toEqual({ APP_URL: "Adresse publique du site" });
    expect(changes.secrets).toEqual([
      { name: "DB_PASSWORD", birth: "typed", help: "Mot de passe de la base, partagé avec le conteneur db" },
      { name: "STRIPE_SECRET_KEY", birth: "typed", help: "" },
    ]);
    expect(changes.secretValues).toEqual({ STRIPE_SECRET_KEY: stripeWitness });
    const declaration = JSON.stringify([changes.settings, changes.settingHelp, changes.secrets]);
    expect(declaration).not.toContain(stripeWitness);
    expect(declaration).not.toContain("sk_test_xxx");
  });

  // Un secret choisi « tiré sur la machine » ne fait partir aucune valeur
  // collée : l'agent la tire (R-D3-3).
  test("un secret tiré ne fait partir aucune valeur collée", () => {
    const changes = pasteChanges!(linesOf(exampleD3, { STRIPE_SECRET_KEY: "generated" }, { STRIPE_SECRET_KEY: stripeWitness }));
    expect(changes.secretValues).toEqual({});
    expect(JSON.stringify(changes)).not.toContain(stripeWitness);
    expect(changes.secrets.find((secret) => secret.name === "STRIPE_SECRET_KEY")?.birth).toBe("generated");
  });

  // Une ligne passée de Réglages à Secrets d'un clic : sa valeur quitte la
  // déclaration ; son aide suit le nom.
  test("une ligne changée de groupe emporte sa valeur hors de la déclaration", () => {
    const lines = linesOf(exampleD3).map((line) => (line.name === "APP_URL" ? { ...line, group: "secret" as const } : line));
    const changes = pasteChanges!(lines);
    expect(changes.settings).toEqual({ MAIL_FROM: "site@exemple.fr" });
    expect(changes.settingHelp).toEqual({});
    expect(changes.secrets.map((secret) => secret.name)).toContain("APP_URL");
    expect(changes.secrets.find((secret) => secret.name === "APP_URL")?.help).toBe("Adresse publique du site");
    expect(changes.secretValues).toEqual({ APP_URL: "https://monsite.exemple.fr", STRIPE_SECRET_KEY: "sk_test_xxx" });
    expect(JSON.stringify([changes.settings, changes.settingHelp, changes.secrets])).not.toContain("monsite.exemple.fr");
  });

  // Une ligne refusée (nom hors motif) n'est appliquée nulle part.
  test("une ligne refusée ne part pas", () => {
    const changes = pasteChanges!(linesOf("A.B=point\nOK=1\na-b_TOKEN=valeur-refusee\n"));
    expect(changes.settings).toEqual({ OK: "1" });
    expect(JSON.stringify(changes)).not.toMatch(/point|valeur-refusee|A\.B|a-b/);
  });

  // Le texte collé ne part pas : un commentaire de fin de ligne, que Compose
  // coupe, n'est nulle part dans ce qui s'applique.
  test("ni le texte collé ni ses commentaires ne partent", () => {
    const text = "PORT=8081 # commentaire-temoin-t0630\n";
    const changes = pasteChanges!(linesOf(text));
    expect(JSON.stringify(changes)).not.toContain("commentaire-temoin-t0630");
    expect(JSON.stringify(changes)).not.toContain(text);
  });
});

// La lecture n'a qu'une maison et ne parle à personne : ni API, ni
// stockage du navigateur, ni requête (R-D3-12 : « ni gardé, ni envoyé, ni mis
// dans le stockage du navigateur »).
const libraryFile = join(import.meta.dirname, "dotenv.ts");

describe.skipIf(!existsSync(libraryFile))("dotenv.ts, le source", () => {
  test("ni API, ni requête, ni stockage", () => {
    const source = readFileSync(libraryFile, "utf8");
    expect(source).not.toMatch(/from "\.\.\/api|\bfetch\(|XMLHttpRequest|sendBeacon|localStorage|sessionStorage|indexedDB/);
  });
});
