import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { APITokensState } from "../api/apiTokens";
import type { Gesture } from "../api/gestures";
import type { MCPCheck } from "../api/mcpCheck";
import type { VerbRequest } from "../api/verbRequests";
import { AgentsPage } from "./AgentsPage";

vi.mock("../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
  useI18n: () => ({ language: "fr" }),
}));
vi.mock("../hooks/useNow", () => ({ useNow: () => Date.parse("2026-10-31T12:00:00Z") }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ busy: false, error: null, run: () => Promise.resolve() }) }));

const shown = vi.hoisted(() => ({ requests: [] as VerbRequest[] }));

vi.mock("../api/verbRequests", () => ({
  useVerbRequests: () => ({ data: { requests: shown.requests } }),
  confirmVerbRequest: () => Promise.resolve(),
  rejectVerbRequest: () => Promise.resolve(),
}));

const tokens: APITokensState = {
  tokens: [],
  machines: [],
  environments: [],
  services: [],
  limit: 16,
  lifetimes: { days: [7, 30, 90], default_days: 90 },
  verbs: [],
  reads: [],
  env: { mcp_host: "127.0.0.1", kagu_url: "http://127.0.0.1:8080" },
  connect: { usage: "agent", scope: "write", verbs: [], days: 90 },
};
const check: MCPCheck = { url: "", state: "not_configured", version: "", kagu_tools: 0, checked_at: "2026-10-31T11:59:00Z", suggested_url: "http://127.0.0.1:3000" };
const gestures: Gesture[] = [
  { id: "start-service", label: "Relancer un service", object: "service", level: 1, token: true, verb: "start-service", route: null, right: "", reason: "", reason_text: "" },
];

vi.mock("../api/apiTokens", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/apiTokens")>()),
  useAPITokens: () => ({ data: tokens, error: null, reload: () => {} }),
}));
vi.mock("../api/agentActivity", () => ({ useAgentActivity: () => ({ data: null, error: null, reload: () => {} }) }));
vi.mock("../api/mcpCheck", () => ({ useMCPCheck: () => ({ data: check, error: null, reload: () => {} }) }));
vi.mock("../api/gestures", () => ({ useGestures: () => ({ data: { gestures }, error: null, reload: () => {} }) }));

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <AgentsPage />
    </MemoryRouter>,
  );
}

const request: VerbRequest = {
  id: "r1",
  verb: "machine.delete",
  object: { id: "m1", name: "nas" },
  token_name: "agent",
  on_behalf_of: "",
  erases: true,
  body: {},
  fields: [],
  declaration: null,
  adds: null,
  created_at: "2026-10-31T11:50:00Z",
  expires_at: "2026-10-31T12:05:00Z",
};

// R-G2-1 : la page a ses cinq blocs, dans cet ordre.
test("R-G2-1 : les blocs Jetons, Activité, Point MCP et Gestes, dans cet ordre", () => {
  shown.requests = [];
  const markup = render();
  const order = ["demandes", "jetons", "activite", "point-mcp", "gestes"].map((id) => markup.indexOf(`id="${id}"`));
  expect(order.every((index) => index >= 0)).toBe(true);
  expect([...order].sort((a, b) => a - b)).toEqual(order);
});

// Le bloc Demandes est masqué sans demande ; avec une, il est le premier.
test("R-G2-2 : sans demande, le bloc Demandes n'a rien à montrer ; avec une, elle s'y confirme", () => {
  shown.requests = [];
  expect(render()).not.toContain("verb_request.title");
  shown.requests = [request];
  const markup = render();
  expect(markup).toContain("verb_request.title");
  expect(markup.indexOf("verb_request.title")).toBeLessThan(markup.indexOf('id="jetons"'));
});

// Sans jeton d'agent IA, le bloc Jetons s'ouvre sur « Brancher un agent IA ».
test("R-G2-10 : sans jeton d'agent IA, la page s'ouvre sur « Brancher un agent IA »", () => {
  shown.requests = [];
  expect(render()).toContain("api_token.connect_title");
});
