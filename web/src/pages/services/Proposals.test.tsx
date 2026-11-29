import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { UndeclaredGroup } from "../../api/directory";
import { Proposals } from "./Proposals";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

vi.mock("../../hooks/useProposalActions", () => ({
  useProposalActions: () => ({ accept: () => {}, acceptAll: () => {}, ignore: () => {}, stopIgnoring: () => {}, busy: false, error: null, all: null }),
}));

// Le menu est fermé au rendu statique : on le remplace par la liste de ses choix.
vi.mock("../../components/MoreMenu", () => ({
  MoreMenu: ({ actions }: { actions: { label: string }[] }) => (
    <ul data-testid="menu">
      {actions.map((action) => (
        <li key={action.label}>{action.label}</li>
      ))}
    </ul>
  ),
}));

function group(name: string, over: Partial<UndeclaredGroup> = {}): UndeclaredGroup {
  return {
    machine_id: "m1",
    machine_name: "vps-1",
    key_kind: "compose_service",
    key_value: name,
    ignored: false,
    project: "blog",
    compose_service: name,
    adoptable: true,
    containers: [{ id: `c-${name}`, name: `${name}-1`, label_problem: "" }],
    ...over,
  } as UndeclaredGroup;
}

function render(groups: UndeclaredGroup[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <Proposals groups={groups} />
    </MemoryRouter>,
  );
}

function rows(markup: string): string[] {
  return markup.split("<tr>").slice(1);
}

test("une ligne = un bouton visible, « Accepter », jamais principal ; le reste au menu", () => {
  const markup = render([group("traefik"), group("authelia")]);
  expect(markup).not.toContain("btn-primary");
  for (const row of rows(markup)) {
    expect(row.match(/<button/g)).toHaveLength(1);
    expect(row).toContain("gap.accept");
    const menu = row.slice(row.indexOf('<ul data-testid="menu">'));
    expect(menu).toContain("gap.edit_before_accept");
    expect(menu).toContain("gap.ignore");
  }
});

test("un groupe d'orphelins ne s'accepte pas : le menu ne porte que « Ignorer »", () => {
  const markup = render([group("traefik", { adoptable: false })]);
  const [row] = rows(markup);
  expect(row).not.toContain("<button");
  expect(row).toContain("<li>gap.ignore</li>");
  expect(row).not.toContain("gap.edit_before_accept");
});

test("« Tout accepter » est dans l'en-tête de la carte, à partir de deux propositions acceptables", () => {
  const two = render([group("traefik"), group("authelia")]);
  expect(two.indexOf("gap.accept_all")).toBeGreaterThan(-1);
  expect(two.indexOf("gap.accept_all")).toBeLessThan(two.indexOf("<table"));
  expect(render([group("traefik")])).not.toContain("gap.accept_all");
  expect(render([group("traefik"), group("authelia", { adoptable: false })])).not.toContain("gap.accept_all");
});

test("les noms sont en texte courant, pas en monospace", () => {
  const [row] = rows(render([group("traefik")]));
  expect(row).not.toMatch(/class="mono[^"]*">traefik</);
});
