import { expect, test } from "vitest";

import type { DeclaredService, Project } from "../api/directory";
import { searchGroups } from "./search";

const blog = {
  id: "prj_blog",
  name: "blog",
  service_ids: ["svc_1", "svc_2"],
  environments: [
    { id: "env_prod", name: "production", main: true, service_ids: ["svc_1"] },
    { id: "env_staging", name: "staging", main: false, service_ids: ["svc_2"] },
  ],
} as unknown as Project;

const ghost = (id: string, environment: string) => ({ id, name: "ghost", project_id: "prj_blog", environment_id: environment, machine_name: "vps-1" }) as DeclaredService;

test("deux services du même nom se distinguent par leur environnement ; une seule machine se tait", () => {
  const groups = searchGroups("gh", { services: [ghost("svc_1", "env_prod"), ghost("svc_2", "env_staging")], projects: [blog], shownProjects: [blog], machines: [], showMachine: false }, "non rangé");
  expect(groups[0]?.hits.map((hit) => hit.where)).toEqual(["blog › production", "blog › staging"]);
});

test("un projet d'un seul environnement ne le nomme pas ; la machine paraît à partir de la deuxième", () => {
  const single = { ...blog, environments: [blog.environments[0]] } as Project;
  const groups = searchGroups("gh", { services: [ghost("svc_1", "env_prod")], projects: [single], shownProjects: [], machines: [], showMachine: true }, "non rangé");
  expect(groups[0]?.hits[0]?.where).toBe("blog · vps-1");
  expect(searchGroups("", { services: [ghost("svc_1", "env_prod")], projects: [single], shownProjects: [], machines: [], showMachine: true }, "")).toEqual([]);
});
