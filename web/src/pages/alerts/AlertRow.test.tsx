import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { Alert } from "../../api/alerts";
import { AlertRow } from "./AlertRow";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useThresholds: () => ({ cpu: { attention: 95, danger: 99 }, memory: { attention: 90, danger: 99 }, disk: { attention: 85, danger: 95 } }),
}));

vi.mock("../../api/refresh", () => ({ useRefresh: () => ({ refresh: () => undefined }) }));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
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

function alert(over: Partial<Alert> = {}): Alert {
  return {
    id: 7,
    kind: "disk_full",
    severity: "danger",
    status: "open",
    muted: false,
    object: { kind: "machine", id: "m1", name: "vps-1" },
    machine_id: "m1",
    machine_name: "vps-1",
    service_id: "",
    details: {},
    opened_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-01T10:00:00Z",
    resolved_at: null,
    acknowledged_at: null,
    ...over,
  };
}

function render(row: Alert, props: { compact?: boolean; detailed?: boolean; onSelect?: () => void } = {}): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <AlertRow alert={row} {...props} />
    </MemoryRouter>,
  );
}

test("non lue : le titre est en gras, aucune pastille d'état, les gestes sont au menu", () => {
  const markup = render(alert());
  expect(markup).toMatch(/<a [^>]*class="alert-fact unread"/);
  expect(markup).not.toContain("alert.state_");
  expect(markup).not.toContain("pill");
  expect(markup).not.toContain("<button");
  const menu = markup.slice(markup.indexOf('<ul data-testid="menu">'));
  expect(menu).toContain("<li>alert.acknowledge</li>");
  expect(menu).toContain("alerts.silence");
});

test("lue : le titre n'est plus en gras et « Marquer comme lue » n'est plus proposé", () => {
  const markup = render(alert({ acknowledged_at: "2026-11-01T11:00:00Z" }));
  expect(markup).not.toContain("unread");
  expect(markup).not.toContain("<li>alert.acknowledge</li>");
  expect(markup).toContain("alerts.silence");
});

test("résolue : pas de menu", () => {
  const markup = render(alert({ status: "resolved", resolved_at: "2026-11-01T12:00:00Z" }));
  expect(markup).not.toContain("data-testid");
});

test("compacte : la ligne seule, sans menu ni case", () => {
  const markup = render(alert(), { compact: true });
  expect(markup).not.toContain("data-testid");
  expect(markup).not.toContain("checkbox");
});

test("la ligne ne porte ni l'objet ni le geste ; la fiche, si", () => {
  expect(render(alert())).not.toContain("alert-detail");
  const detailed = render(alert(), { detailed: true });
  expect(detailed).toContain("alert-detail");
  expect(detailed).toContain("alert.state_unseen");
});

test("avec une sélection : la case porte le nom de l'alerte", () => {
  const markup = render(alert(), { onSelect: () => undefined });
  expect(markup).toContain('type="checkbox"');
  expect(markup).toContain('aria-label="alerts.select_alert(');
});
