import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { VerbRequest } from "../api/verbRequests";
import { addServiceAddress, declareService, revertService } from "../lib/verbRequests";
import { VerbRequestsCard } from "./VerbRequestsCard";

const addressRequest: VerbRequest = {
  id: "r1",
  verb: addServiceAddress,
  object: { id: "svc_1", name: "wiki" },
  token_name: "agent",
  on_behalf_of: "",
  erases: false,
  body: { host: "x.autre-domaine.example.org", path: "/" },
  fields: [],
  declaration: null, adds: null,
  created_at: "2026-10-31T12:00:00Z",
  expires_at: "2026-10-31T12:15:00Z",
};
const machineRequest: VerbRequest = { ...addressRequest, id: "r2", verb: "machine.delete", object: { id: "m1", name: "nas" }, body: {} };

const shown = vi.hoisted(() => ({ requests: [] as VerbRequest[], confirming: false }));

// Sans navigateur, le clic sur « Confirmer… » se rend par l'état qu'il pose :
// la ligne s'ouvre déjà confirmée, ou non.
vi.mock("react", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react")>();
  return { ...actual, useState: (initial: unknown) => actual.useState(initial === false ? shown.confirming : initial) };
});
vi.mock("../i18n/context", () => ({ useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`) }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ busy: false, error: null, run: () => Promise.resolve() }) }));
vi.mock("../hooks/useNow", () => ({ useNow: () => Date.parse("2026-10-31T12:00:00Z") }));
vi.mock("../api/verbRequests", () => ({
  useVerbRequests: () => ({ data: { requests: shown.requests } }),
  confirmVerbRequest: () => Promise.resolve(),
  rejectVerbRequest: () => Promise.resolve(),
}));
// Le plan d'un retrait de projet se charge par le réseau : hors sujet ici.
vi.mock("./DeletePlanDialog", () => ({ DeletePlanDialog: () => <p>project.delete_plan</p> }));

beforeEach(() => {
  shown.confirming = false;
});

test("une demande d'adresse montre l'hôte dans sa ligne", () => {
  shown.requests = [addressRequest];
  expect(renderToStaticMarkup(<VerbRequestsCard />)).toContain("x.autre-domaine.example.org");
});

test("la confirmation d'une adresse n'ouvre pas la fenêtre d'une machine", () => {
  shown.requests = [addressRequest];
  shown.confirming = true;
  const markup = renderToStaticMarkup(<VerbRequestsCard />);
  expect(markup).toContain("verb_request.service_address_add(x.autre-domaine.example.org|/|wiki) ?");
  expect(markup).not.toContain("machine.delete_name_label");
});

test("la confirmation d'une suppression de machine ouvre encore sa fenêtre", () => {
  shown.requests = [machineRequest];
  shown.confirming = true;
  expect(renderToStaticMarkup(<VerbRequestsCard />)).toContain("verb_request.detail_token");
});

// Le registre servi au front : chaque verbe à confirmer par un jeton, avec les
// champs de son corps.
const verbsFile = import.meta.glob<string>("../../../internal/edge/server/testdata/verbs.golden.json", { eager: true, import: "default", query: "?raw" });
// Ces verbes ont leur propre confirmation : leur diff, leur plan ou leurs « ajouts » parlent déjà de ce qui change.
const dedicatedConfirmations = [declareService, revertService, "catalog.install", "project.delete", "environment.delete"];
const confirmable = (JSON.parse(Object.values(verbsFile)[0] ?? "") as { verbs: { id: string; level: number; token: boolean; body: string[] }[] }).verbs.filter(
  (verb) => verb.level >= 2 && verb.token,
);

test("R-G2-2 : la confirmation d'une demande montre le verbe, la cible, chaque champ avec son libellé, le jeton, pour qui et le temps restant", () => {
  expect(confirmable.length).toBeGreaterThan(0);
  for (const verb of confirmable) {
    const fields = verb.body.map((name) => ({ name, label: `libelle-${name}`, value: `valeur-${name}` }));
    shown.requests = [{ ...addressRequest, verb: verb.id, object: { id: "o1", name: "cible" }, body: {}, fields, on_behalf_of: "alice" }];
    shown.confirming = true;
    const confirmation = renderToStaticMarkup(<VerbRequestsCard />);
    for (const field of fields) {
      if (dedicatedConfirmations.includes(verb.id)) {
        continue;
      }
      expect(confirmation, `${verb.id} : ${field.name}`).toContain(field.label);
      expect(confirmation, `${verb.id} : ${field.name}`).toContain(field.value);
    }
    if (!dedicatedConfirmations.includes(verb.id)) {
      for (const marker of ["verb_request.detail_verb", "verb_request.detail_for", "verb_request.detail_expiry", verb.id, "agent", "alice"]) {
        expect(confirmation, `${verb.id} : ${marker}`).toContain(marker);
      }
    }
  }
});

test("R-G2-2 : un verbe que le registre ne connaît plus montre son corps brut", () => {
  shown.requests = [{ ...addressRequest, verb: "verb.retired", body: { snapshot: "abc" }, fields: [] }];
  shown.confirming = true;
  expect(renderToStaticMarkup(<VerbRequestsCard />)).toContain("{&quot;snapshot&quot;:&quot;abc&quot;}");
});

test("R-G2-2 : la carte n'importe plus la fenêtre d'une machine", () => {
  const source = readFileSync(new URL("./VerbRequestsCard.tsx", import.meta.url), "utf8");
  expect(source).not.toContain("DeleteMachineDialog");
});

test("la confirmation d'un fichier déclaré montre la différence ligne par ligne et le secret cité", () => {
  const declaration = {
    redefines: [],
    safe: [],
    files: [
      { unit: "app", name: "nginx.conf", path: "/etc/nginx/nginx.conf", change: "changed" as const, before: "same\nold line\n", after: "same\nnew line {{kagu:DB_PASSWORD}}\n", refs: ["DB_PASSWORD"] },
    ],
  };
  shown.requests = [{ ...addressRequest, verb: declareService, object: { id: "svc_1", name: "wiki" }, body: {}, declaration }];
  shown.confirming = true;
  const markup = renderToStaticMarkup(<VerbRequestsCard />);
  expect(markup).toContain("verb_request.file_head(app|nginx.conf|verb_request.file_changed)");
  expect(markup).toContain("verb_request.files_cites_secret(DB_PASSWORD)");
  expect(markup).toContain("  same");
  expect(markup).toContain("- old line");
  expect(markup).toContain("+ new line {{kagu:DB_PASSWORD}}");
});

test("R-D4-8 : la confirmation d'un retour montre la différence du fichier qu'il ramène, comme une déclaration", () => {
  const declaration = {
    redefines: [],
    safe: [],
    files: [{ unit: "app", name: "nginx.conf", path: "/etc/nginx/nginx.conf", change: "changed" as const, before: "listen 8080;\n", after: "listen 80;\n", refs: [] }],
  };
  shown.requests = [{ ...addressRequest, verb: revertService, object: { id: "svc_1", name: "wiki" }, body: { number: 1 }, declaration }];
  shown.confirming = true;
  const markup = renderToStaticMarkup(<VerbRequestsCard />);
  expect(markup).toContain("verb_request.revert_title");
  expect(markup).toContain("verb_request.declaration_files");
  expect(markup).toContain("verb_request.file_head(app|nginx.conf|verb_request.file_changed)");
  expect(markup).toContain("- listen 8080;");
  expect(markup).toContain("+ listen 80;");
});

test("sans fichier dans la demande, aucun bloc de fichiers", () => {
  shown.requests = [{ ...addressRequest, verb: declareService, body: {}, declaration: { redefines: [], safe: [], files: [] } }];
  shown.confirming = true;
  expect(renderToStaticMarkup(<VerbRequestsCard />)).not.toContain("verb_request.declaration_files");
});
