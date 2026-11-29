import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { Alert } from "../../api/alerts";
import { SelectableAlerts } from "./SelectableAlerts";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useThresholds: () => ({ cpu: { attention: 95, danger: 99 }, memory: { attention: 90, danger: 99 }, disk: { attention: 85, danger: 95 } }),
}));

vi.mock("../../api/refresh", () => ({ useRefresh: () => ({ refresh: () => undefined }) }));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

const unread: Alert = {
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
};

test("rien n'est coché : « Tout marquer comme lu » seul, aucun bouton grisé ni principal", () => {
  const markup = renderToStaticMarkup(
    <MemoryRouter>
      <SelectableAlerts alerts={[unread]} notice={null} setNotice={() => undefined} />
    </MemoryRouter>,
  );
  expect(markup).toContain("alerts.acknowledge_all");
  expect(markup).not.toContain("alerts.acknowledge_selection");
  expect(markup).not.toContain("disabled");
  expect(markup).not.toContain("btn-primary");
});
