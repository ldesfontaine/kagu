import { describe, expect, it } from "vitest";

import type { Project } from "../api/directory";
import { emptyProjectForm, mainEnvironmentOf, projectFormOf, projectLabel, projectRequestOf, publicAddressOf, slugSuggestionOf } from "./projects";

const published: Project = {
  id: "prj_1",
  name: "client-a",
  title: "Client A",
  service_ids: ["svc_1"],
  environments: [
    { id: "env_1", name: "prod", main: true, service_ids: ["svc_1"] },
    { id: "env_2", name: "preprod", main: false, service_ids: [] },
  ],
  publication: { slug: "client-a", announcement: "Travaux jeudi", language: "en", public_url: "https://exemple.fr/statut/client-a", published_at: "2026-10-18T09:00:00Z" },
  created_at: "2026-10-18T09:00:00Z",
  updated_at: "2026-10-18T09:00:00Z",
};
const draft: Project = { ...published, id: "prj_2", name: "brouillon", title: "", publication: null };

describe("projectFormOf et projectRequestOf", () => {
  it("renvoient au serveur le projet lu, sa page comprise, sans l'adresse complète ni les dates", () => {
    expect(projectRequestOf(projectFormOf(published))).toEqual({
      name: "client-a",
      title: "Client A",
      environment: "prod",
      publication: { slug: "client-a", announcement: "Travaux jeudi", language: "en" },
    });
  });

  it("n'envoient pas de page pour un projet non publié", () => {
    expect(projectFormOf(draft).published).toBe(false);
    expect(projectRequestOf(projectFormOf(draft))).toEqual({ name: "brouillon", title: "", environment: "prod", publication: null });
  });

  it("retirent la page d'un projet dépublié, même si l'adresse reste dans le formulaire", () => {
    const form = { ...projectFormOf(published), published: false };
    expect(projectRequestOf(form).publication).toBeNull();
  });

  it("partent d'un projet non publié, dans la langue de l'interface", () => {
    expect(emptyProjectForm("fr", "prod")).toEqual({ name: "", title: "", environment: "prod", published: false, slug: "", announcement: "", language: "fr" });
  });
});

describe("mainEnvironmentOf", () => {
  it("rend l'environnement que le serveur dit principal, où qu'il soit dans la liste", () => {
    expect(mainEnvironmentOf(published)?.id).toBe("env_1");
    expect(mainEnvironmentOf({ environments: [...published.environments].reverse() })?.id).toBe("env_1");
    expect(mainEnvironmentOf({ environments: [] })).toBeUndefined();
  });
});

describe("slugSuggestionOf", () => {
  it("change les tirets bas en tirets : un slug n'en admet pas", () => {
    expect(slugSuggestionOf(" client_a ")).toBe("client-a");
    expect(slugSuggestionOf("cloud")).toBe("cloud");
  });
});

describe("projectLabel et publicAddressOf", () => {
  it("nomment le projet par son titre, sinon son nom, et la page par son chemin", () => {
    expect(projectLabel(published)).toBe("Client A");
    expect(projectLabel(draft)).toBe("brouillon");
    expect(publicAddressOf("client-a")).toBe("/statut/client-a");
  });
});

// R-C1-1 : le nom du principal par défaut vient du serveur
// (main_environment_name) ; lib/ ne l'écrit pas une deuxième fois.
const libSources = import.meta.glob<string>(["./*.ts", "!./*.test.ts"], { eager: true, import: "default", query: "?raw" });

describe("R-C1-1 : le nom du principal", () => {
  it("n'est écrit nulle part dans lib/", () => {
    expect(Object.keys(libSources).length).toBeGreaterThan(0);
    const writing = Object.entries(libSources).filter(([, source]) => /["'`]production["'`]/.test(source));
    expect(writing.map(([file]) => file)).toEqual([]);
  });
});
