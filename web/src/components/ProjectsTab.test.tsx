import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { MoveDestination, PlacementChoice } from "../api/directory";
import { validatePlacements } from "../lib/projects";
import { ProjectsTab } from "./ProjectsTab";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

vi.mock("../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

vi.mock("../hooks/useAgentHint", () => ({ useAgentHint: () => () => undefined }));

// La liste du serveur : « Tout valider » la vide en rangeant chaque service.
let choices: PlacementChoice[] = [];

vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useProjects: () => ({ data: { projects: [] }, error: null, reload: () => {} }),
  usePlacementChoices: () => ({ data: { choices }, error: null, reload: () => {} }),
}));

function choice(over: Partial<PlacementChoice>): PlacementChoice {
  return {
    service_id: "svc_1",
    service_name: "matomo",
    machine_name: "vps-1",
    former_name: "",
    former_projects: ["blog", "shop"],
    proposed_project: "blog",
    applied: false,
    options: [
      { project_name: "blog", environment_id: "env_blog" },
      { project_name: "shop", environment_id: "env_shop" },
    ],
    ...over,
  };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <ProjectsTab />
    </MemoryRouter>,
  );
}

// Le bandeau d'après la mise à jour : une ligne par service, ses anciens
// projets, le proposé coché ; « Tout valider » range chacun dans le projet
// coché (un projet qui n'existe plus se crée) et le bandeau disparaît avec la
// liste vide.
test("« Tout valider » vide la liste des choix, et le bandeau part avec elle", async () => {
  choices = [
    choice({}),
    choice({ service_id: "svc_2", service_name: "redis", former_name: "redis", proposed_project: "socle", options: [{ project_name: "socle", environment_id: "" }, { project_name: "blog", environment_id: "env_blog" }] }),
  ];
  const banner = render();
  expect(banner).toContain("placement.title(2)");
  expect(banner).toContain("placement.validate_all");
  expect(banner).toContain("placement.former_projects(blog, shop)");
  expect(banner).toContain("placement.renamed(redis|redis)");
  expect(banner).toMatch(/<input type="radio" name="placement-svc_1" checked=""\/><span>blog</);
  expect(banner).toMatch(/<input type="radio" name="placement-svc_2" checked=""\/><span>socle</);

  const moves: [string, MoveDestination][] = [];
  await validatePlacements(choices, { svc_1: "shop" }, async (serviceID, to) => {
    moves.push([serviceID, to]);
    choices = choices.filter((candidate) => candidate.service_id !== serviceID);
  });
  expect(moves).toEqual([
    ["svc_1", { environment_id: "env_shop" }],
    ["svc_2", { project_name: "socle" }],
  ]);
  expect(choices).toEqual([]);
  expect(render()).not.toContain("placement.");
});
