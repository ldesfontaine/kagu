import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { MoveDestination, PlacementChoice, ShownProject } from "../api/directory";
import { menuEntries } from "../lib/modules";
import { validatePlacements } from "../lib/projects";
import { Projects } from "./Projects";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

vi.mock("../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

vi.mock("../hooks/useAgentHint", () => ({ useAgentHint: () => () => undefined }));

vi.mock("../api/counts", () => ({ useCounts: () => ({ data: { machines: { total: 1, online: 1 } }, error: null, reload: () => {} }) }));

// La liste du serveur : « Tout valider » la vide en rangeant chaque service.
let choices: PlacementChoice[] = [];
let shown: { projects: ShownProject[]; unfiled: number; unfiled_seen: number } = { projects: [], unfiled: 0, unfiled_seen: 0 };

vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useShownProjects: () => ({ data: shown, error: null, reload: () => {} }),
  useDeclaredServices: () => ({ data: { services: [{ id: "svc_ghost", name: "ghost" }] }, error: null, reload: () => {} }),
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
      <Projects />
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

function shownProject(id: string, name: string, serviceIDs: string[], base = false): ShownProject {
  return {
    id,
    name,
    title: "",
    service_ids: serviceIDs,
    environments: [{ id: `env_${id}`, name: "production", main: true, service_ids: serviceIDs }],
    publication: null,
    created_at: "",
    updated_at: "",
    base,
  };
}

// R-OBJ-10 : les deux portes restent dans la barre et leur liste garde
// « Ajouter », même avec une seule machine et un seul projet. La liste
// Machines est tenue de même par Machines.test.tsx.
test("TestR_OBJ_10_ProjectsAndMachinesStayWithOneItem : Projets et Machines restent, avec leur « Ajouter »", () => {
  choices = [];
  const counts = { machines: { total: 1, online: 1 } } as Parameters<typeof menuEntries>[0];
  const keys = menuEntries(counts).map((entry) => entry.key);
  expect(keys.slice(0, 3)).toEqual(["home", "projects", "machines"]);

  shown = { projects: [shownProject("prj_blog", "blog", ["svc_ghost"])], unfiled: 0, unfiled_seen: 0 };
  const markup = render();
  expect(markup).toContain('class="tile tile-add"');
  expect(markup).toContain("project.add_tile_text");
  // Un projet d'un seul service : la tuile ouvre le service.
  expect(markup).toMatch(/<a class="tile-name linked" href="\/services\/annuaire\/svc_ghost"[^>]*>blog<\/a>/);

  shown = { projects: [], unfiled: 0, unfiled_seen: 0 };
  const empty = render();
  expect(empty).toContain('class="tile tile-add"');
  expect(empty).toContain("project.empty");
});

// R-OBJ-3 : les non rangés en tête, sur deux colonnes ; le socle en dernier,
// sous son titre, dans l'ordre que le serveur rend.
test("la tuile des non rangés est en tête, le socle en dernier", () => {
  choices = [];
  shown = { projects: [shownProject("prj_blog", "blog", ["svc_ghost"]), shownProject("prj_socle", "socle", ["svc_a", "svc_b"], true)], unfiled: 4, unfiled_seen: 0 };
  const markup = render();
  const unfiled = markup.indexOf("project.unfiled(4)");
  expect(unfiled).toBeGreaterThan(-1);
  expect(markup).toContain('<article class="card tile is-attention">');
  expect(unfiled).toBeLessThan(markup.indexOf(">blog<"));
  expect(markup.indexOf(">blog<")).toBeLessThan(markup.indexOf("project.base_title"));
  expect(markup.indexOf("project.base_title")).toBeLessThan(markup.indexOf(">socle<"));
  expect(markup).toMatch(/href="\/projets\/prj_socle"[^>]*>socle</);
});

// FIX-E0506 : la tuile dit qu'elle mêle déclarés et seulement vus.
test("la tuile des non rangés dit combien sont seulement vus", () => {
  choices = [];
  shown = { projects: [], unfiled: 3, unfiled_seen: 2 };
  expect(render()).toContain("project.unfiled_line_seen(2)");
  shown = { projects: [], unfiled: 3, unfiled_seen: 0 };
  const plain = render();
  expect(plain).toContain("project.unfiled_line");
  expect(plain).not.toContain("project.unfiled_line_seen");
});
