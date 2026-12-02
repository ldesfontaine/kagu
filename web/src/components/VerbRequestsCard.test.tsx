import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { VerbRequest } from "../api/verbRequests";
import { addServiceAddress } from "../lib/verbRequests";
import { VerbRequestsCard } from "./VerbRequestsCard";

const addressRequest: VerbRequest = {
  id: "r1",
  verb: addServiceAddress,
  object: { id: "svc_1", name: "wiki" },
  token_name: "agent",
  on_behalf_of: "",
  body: { host: "x.autre-domaine.example.org", path: "/" },
  declaration: null,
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
// La fenêtre d'une machine se reconnaît à son marqueur : le test ne lit que laquelle s'ouvre.
vi.mock("./DeleteMachineDialog", () => ({ DeleteMachineDialog: () => <p>machine.delete_name_label</p> }));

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
  expect(renderToStaticMarkup(<VerbRequestsCard />)).toContain("machine.delete_name_label");
});
