import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { LogViewer } from "./LogViewer";

const offline = vi.hoisted(() => ({ machines: null as string[] | null }));

vi.mock("../i18n/context", () => ({
  useT: () => (key: string) => key,
}));

vi.mock("./AgentGate", () => ({
  useOfflineMachines: () => offline.machines,
}));

// Les journaux passent par l'agent de la machine : tant qu'il ne répond pas,
// ou que la liste des machines n'est pas lue, aucun flux ne s'ouvre et la
// visionneuse ne se pose pas.
test("une machine hors ligne : la raison, et aucune visionneuse", () => {
  offline.machines = ["m1"];
  const markup = renderToStaticMarkup(<LogViewer containerID="ctr_1" machineID="m1" />);
  expect(markup).toContain("agent.offline_reason");
  expect(markup).not.toContain("logs-pane");
});

test("machines pas encore lues : rien", () => {
  offline.machines = null;
  expect(renderToStaticMarkup(<LogViewer containerID="ctr_1" machineID="m1" />)).toBe("");
});

test("machine en ligne : la visionneuse", () => {
  offline.machines = [];
  const markup = renderToStaticMarkup(<LogViewer containerID="ctr_1" machineID="m1" />);
  expect(markup).toContain("logs-pane");
  expect(markup).not.toContain("agent.offline_reason");
});
