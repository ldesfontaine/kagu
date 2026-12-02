import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { VerbRequest } from "../api/verbRequests";
import { ConfirmRequest, VerbRequestsCard } from "./VerbRequestsCard";

const addressRequest: VerbRequest = {
  id: "r1",
  verb: "service.address.add",
  object: { id: "svc_1", name: "wiki" },
  token_name: "agent",
  on_behalf_of: "",
  body: { host: "x.autre-domaine.example.org", path: "/" },
  declaration: null,
  created_at: "2026-10-31T12:00:00Z",
  expires_at: "2026-10-31T12:15:00Z",
};
const machineRequest: VerbRequest = { ...addressRequest, id: "r2", verb: "machine.delete", object: { id: "m1", name: "nas" }, body: {} };

vi.mock("../i18n/context", () => ({ useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`) }));
vi.mock("../api/verbRequests", () => ({
  useVerbRequests: () => ({ data: { requests: [addressRequest] } }),
  confirmVerbRequest: () => Promise.resolve(),
  rejectVerbRequest: () => Promise.resolve(),
}));
// La fenêtre d'une machine se reconnaît à son marqueur : le test ne lit que laquelle s'ouvre.
vi.mock("./DeleteMachineDialog", () => ({ DeleteMachineDialog: () => <p>machine.delete_name_label</p> }));

test("une demande d'adresse montre l'hôte dans sa ligne", () => {
  expect(renderToStaticMarkup(<VerbRequestsCard />)).toContain("x.autre-domaine.example.org");
});

test("la confirmation d'une adresse n'ouvre pas la fenêtre d'une machine", () => {
  const markup = renderToStaticMarkup(<ConfirmRequest request={addressRequest} onClose={() => undefined} />);
  expect(markup).not.toContain("machine.delete_name_label");
  expect(markup).toContain("x.autre-domaine.example.org");
});

test("la confirmation d'une suppression de machine ouvre encore sa fenêtre", () => {
  const markup = renderToStaticMarkup(<ConfirmRequest request={machineRequest} onClose={() => undefined} />);
  expect(markup).toContain("machine.delete_name_label");
});
