import { describe, expect, test } from "vitest";

import type { Project } from "../api/directory";
import { projectHasPage, projectPagePath, projectTarget, serviceCrumbs, servicePath, showsEnvironments, showsMachine, unfiledPath } from "./hierarchy";

const t = (key: string) => key;

function project(id: string, name: string, environments: { name: string; services: string[] }[]): Project {
  const shaped = environments.map((environment, index) => ({ id: `env_${id}_${environment.name}`, name: environment.name, main: index === 0, service_ids: environment.services }));
  return { id, name, title: "", service_ids: shaped.flatMap((environment) => environment.service_ids), environments: shaped, publication: null, created_at: "", updated_at: "" };
}

// La base témoin du petit VPS (C1 §8) : une machine, deux projets d'un
// service chacun ; « nextcloud » porte le nom de son service, « blog » non.
const nextcloud = project("prj_nc", "nextcloud", [{ name: "production", services: ["svc_nc"] }]);
const blog = project("prj_blog", "blog", [{ name: "production", services: ["svc_ghost"] }]);

describe("R-C1-10, R-OBJ-10", () => {
  test("TestR_C1_10_ASmallVPSSeesNoLevelWithOneItem : ni environnement, ni machine, ni page de projet d'un seul service", () => {
    expect(showsMachine(1)).toBe(false);
    for (const one of [nextcloud, blog]) {
      expect(showsEnvironments(one)).toBe(false);
      expect(projectHasPage(one)).toBe(false);
    }
    // La tuile ouvre le service.
    expect(projectTarget(nextcloud)).toBe(servicePath("svc_nc"));
    // `Projets › nextcloud` : le projet se tait, il porte le nom du service.
    expect(serviceCrumbs(t, { name: "nextcloud", environment_id: "env_prj_nc_production" }, nextcloud)).toEqual([{ label: "nav.projects", to: "/projets" }, { label: "nextcloud" }]);
    // `Projets › blog › ghost` : « blog » n'est pas un lien, il n'a pas de page.
    expect(serviceCrumbs(t, { name: "ghost", environment_id: "env_prj_blog_production" }, blog)).toEqual([{ label: "nav.projects", to: "/projets" }, { label: "blog" }, { label: "ghost" }]);
  });

  test("cas B : un projet de deux services a sa page, et son segment devient un lien", () => {
    const two = project("prj_blog", "blog", [{ name: "production", services: ["svc_ghost", "svc_mysql"] }]);
    expect(projectHasPage(two)).toBe(true);
    expect(projectTarget(two)).toBe(projectPagePath("prj_blog"));
    expect(serviceCrumbs(t, { name: "ghost", environment_id: "env_prj_blog_production" }, two)).toEqual([
      { label: "nav.projects", to: "/projets" },
      { label: "blog", to: "/projets/prj_blog" },
      { label: "ghost" },
    ]);
  });

  test("cas C : un second environnement fait paraître le sélecteur et son segment, même pour un seul service par environnement", () => {
    const staged = project("prj_blog", "blog", [
      { name: "production", services: ["svc_ghost"] },
      { name: "staging", services: ["svc_ghost_staging"] },
    ]);
    expect(showsEnvironments(staged)).toBe(true);
    expect(projectHasPage(staged)).toBe(true);
    expect(serviceCrumbs(t, { name: "ghost", environment_id: "env_prj_blog_staging" }, staged)).toEqual([
      { label: "nav.projects", to: "/projets" },
      { label: "blog", to: "/projets/prj_blog" },
      { label: "staging", to: "/projets/prj_blog?environnement=staging" },
      { label: "ghost" },
    ]);
    expect(showsMachine(2)).toBe(true);
  });

  test("un service non rangé passe par la liste des non rangés ; la machine n'est jamais un segment", () => {
    const crumbs = serviceCrumbs(t, { name: "whoami", environment_id: "" }, undefined);
    expect(crumbs).toEqual([{ label: "nav.projects", to: "/projets" }, { label: "project.unfiled_crumb", to: unfiledPath }, { label: "whoami" }]);
  });

  test("un projet vide garde sa page : c'est là qu'on lui ajoute un service", () => {
    const empty = project("prj_new", "client-a", [{ name: "production", services: [] }]);
    expect(projectHasPage(empty)).toBe(true);
    expect(projectTarget(empty)).toBe(projectPagePath("prj_new"));
  });
});
