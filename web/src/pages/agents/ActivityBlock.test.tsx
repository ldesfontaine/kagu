import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { AgentActivity } from "../../api/agentActivity";
import type { APIToken } from "../../api/apiTokens";
import { ActivityBlock } from "./ActivityBlock";

vi.mock("../../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
  useI18n: () => ({ language: "fr" }),
}));

const shown = vi.hoisted(() => ({ activity: null as AgentActivity | null }));
vi.mock("../../api/agentActivity", () => ({ useAgentActivity: () => ({ data: shown.activity, error: null, reload: () => {} }) }));

function token(id: string): APIToken {
  return { id, name: `jeton-${id}` } as APIToken;
}

const line = {
  id: 7,
  at: "2026-10-31T11:00:00Z",
  actor_kind: "api" as const,
  actor_name: "t1",
  actor_label: "jeton-t1",
  action: "verb.request",
  object_kind: "verb",
  object_id: "req1",
  object_name: "vps-paris-1",
  details: {},
  apply_id: null,
  diagnosis: "/api/machines/m1/diagnosis",
  screen: "/machines/m1",
};

function render(tokens: APIToken[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <ActivityBlock tokens={tokens} />
    </MemoryRouter>,
  );
}

test("R-OBJ-10 : un seul jeton, ni colonne « Jeton » ni filtre", () => {
  shown.activity = { lines: [line], next_before: null };
  const html = render([token("t1")]);
  expect(html).not.toContain("agents.activity_col_token");
  expect(html).not.toContain("agents.activity_all_tokens");
  expect(html).toContain('href="/machines/m1"');
});

test("deux jetons : la colonne et le filtre paraissent", () => {
  shown.activity = { lines: [line], next_before: null };
  const html = render([token("t1"), token("t2")]);
  expect(html).toContain("agents.activity_col_token");
  expect(html).toContain("agents.activity_all_tokens");
  expect(html).toContain("jeton-t1");
});

test("sans ligne, le bloc le dit", () => {
  shown.activity = { lines: [], next_before: null };
  expect(render([])).toContain("agents.activity_empty");
});
