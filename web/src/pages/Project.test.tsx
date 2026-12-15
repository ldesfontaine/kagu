/// <reference types="node" />
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../e2e/support/catalog";
import type { Project } from "../api/directory";
import { ProjectPage } from "./Project";

// E05-05 : un projet vide ne dit « environnement » que s'il en a plusieurs
// (R-OBJ-10). La page se rend avec le catalogue français du serveur.
vi.mock("../i18n/context", async () => {
  const { label } = await import("../../e2e/support/catalog");
  const { format } = await import("../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }), useIsVerbRoute: () => () => false };
});

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

const docs: Project = {
  id: "prj_docs",
  name: "docs",
  title: "",
  service_ids: [],
  environments: [{ id: "env_docs", name: "production", main: true, service_ids: [] }],
  publication: null,
  created_at: "",
  updated_at: "",
};

const shown = { project: docs };

vi.mock("../api/counts", () => ({ useCounts: () => loaded({ machines: { total: 1, online: 1 }, modules: [], verb_requests: { pending: 0 } }) }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useProject: () => loaded(shown.project),
  useFilteredServices: () => loaded({ services: [] }),
}));

function renderProject(): string {
  const markup = renderToStaticMarkup(
    <MemoryRouter initialEntries={["/projets/prj_docs"]}>
      <Routes>
        <Route path="/projets/:id" element={<ProjectPage />} />
      </Routes>
    </MemoryRouter>,
  );
  return markup.replace(/<[^>]*>/g, " ");
}

describe("R-OBJ-10", () => {
  test("TestR_OBJ_10_AnEmptyProjectOfOneEnvironmentSaysProject : « Aucun service dans ce projet », aucun « environnement »", () => {
    shown.project = docs;
    const text = renderProject();
    expect(text).toContain(label("project.services_empty"));
    expect(text).not.toMatch(/environnement/i);
    expect(text).not.toMatch(/production/i);
  });

  test("TestR_OBJ_10_AnEmptyProjectOfTwoEnvironmentsKeepsTheWord : le mot reste avec un second environnement", () => {
    shown.project = { ...docs, environments: [...docs.environments, { id: "env_staging", name: "staging", main: false, service_ids: [] }] };
    const text = renderProject();
    expect(text).toContain(label("project.environment_empty"));
    expect(text).toMatch(/environnement/i);
  });
});

// C2 critère 6 : avant un deuxième environnement le projet n'affiche aucun
// sélecteur ; après, il l'affiche, le principal choisi d'abord.
describe("C2", () => {
  // Le sélecteur est ce qui nomme les environnements : les noms n'en
  // paraissent nulle part ailleurs sur la page.
  test("TestR_C2_10_OneEnvironmentShowsNoSelector : un seul environnement, aucun sélecteur", () => {
    shown.project = docs;
    expect(renderProject()).not.toMatch(/production/);
  });

  test("TestR_C2_10_TwoEnvironmentsShowTheSelector : le deuxième environnement fait paraître le sélecteur", () => {
    shown.project = { ...docs, environments: [...docs.environments, { id: "env_staging", name: "staging", main: false, service_ids: [] }] };
    const text = renderProject();
    expect(text).toContain("production");
    expect(text).toContain("staging");
  });
});
