import { expect, test } from "vitest";

import { writes } from "./routes";

// La parité UI / MCP (doc refonte-ux, §3.7) : toute écriture d'écran est une
// route de l'API ; tout verbe ouvert aux jetons a son geste d'écran ; un geste
// fermé aux jetons sans écran dit sa raison côté Go (writesWithoutScreen,
// internal/edge/server/parity_test.go), une seule fois.

const routesFile = import.meta.glob<string>("../../../internal/edge/server/testdata/routes.txt", { eager: true, import: "default", query: "?raw" });
const verbsFile = import.meta.glob<string>("../../../internal/edge/server/testdata/verbs.golden.json", { eager: true, import: "default", query: "?raw" });
const sources = import.meta.glob<string>(["./*.ts", "!./*.test.ts", "!./routes.ts"], { eager: true, import: "default", query: "?raw" });

function onlyContent(files: Record<string, string>): string {
  const contents = Object.values(files);
  expect(contents).toHaveLength(1);
  return contents[0] ?? "";
}

const serverRoutes = onlyContent(routesFile)
  .split("\n")
  .filter((line) => line !== "");

interface Verb {
  id: string;
  route: string;
  reverse: string;
  token: boolean;
}

interface Reading {
  id: string;
  route: string;
  level: number;
  token: boolean;
  box: boolean;
}

const registry = JSON.parse(onlyContent(verbsFile)) as { verbs: Verb[]; reads: Reading[] };
const verbs = registry.verbs;

test("chaque écriture déclarée par le front est une route du serveur", () => {
  const unknown = writes.filter((pattern) => !serverRoutes.includes(pattern));
  expect(unknown).toEqual([]);
});

test("chaque écriture déclarée a un appelant dans api/", () => {
  const code = Object.values(sources).join("\n");
  const unused = writes.filter((pattern) => !code.includes(`"${pattern}"`));
  expect(unused).toEqual([]);
});

test("chaque verbe ouvert aux jetons a son geste d'écran", () => {
  const open = verbs.filter((verb) => verb.token);
  expect(open.length).toBeGreaterThan(0);
  const withoutGesture = open.filter((verb) => !(writes as readonly string[]).includes(verb.route)).map((verb) => verb.id);
  expect(withoutGesture).toEqual([]);
});

test("chaque lecture de niveau 0 du registre est une lecture servie, sans autre nom qu'un verbe", () => {
  expect(registry.reads.length).toBeGreaterThan(0);
  const unserved = registry.reads.filter((reading) => !serverRoutes.includes(reading.route)).map((reading) => reading.id);
  expect(unserved).toEqual([]);
  expect(registry.reads.filter((reading) => reading.level !== 0 || !/^(GET|POST) \/api\//.test(reading.route))).toEqual([]);
  // Un jeton lit par un GET, ou par un POST à corps qui n'écrit rien (R-A4-2, D5).
  expect(registry.reads.filter((reading) => reading.token && !/^(GET|POST) \/api\//.test(reading.route))).toEqual([]);
  // Un jeton porte ses verbes et ses cases dans une seule liste : un nom ne sert qu'une fois.
  const verbNames = new Set(verbs.map((verb) => verb.id));
  const readNames = registry.reads.map((reading) => reading.id);
  expect(new Set(readNames).size).toBe(readNames.length);
  expect(readNames.filter((name) => verbNames.has(name))).toEqual([]);
});
