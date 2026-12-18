import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../../e2e/support/catalog";
import type { Project } from "../../api/directory";
import { NewEnvironment } from "./NewEnvironment";

// C2 §3 : « Ajouter un environnement » propose « Copier production » quand le
// principal a des services, et le nom « staging » prérempli ; sans service, il
// n'y a rien à copier et l'écran reste celui de l'environnement vide.
vi.mock("../../i18n/context", async () => {
  const { label } = await import("../../../e2e/support/catalog");
  const { format } = await import("../../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }), useIsVerbRoute: () => () => false };
});

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

vi.mock("../../api/counts", () => ({ useCounts: () => loaded({ machines: { total: 1, online: 1 }, modules: [], verb_requests: { pending: 0 } }) }));
vi.mock("../../api/machines", () => ({ useMachines: () => loaded({ machines: [] }) }));
vi.mock("../../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/directory")>()),
  useFilteredServices: () => loaded({ services: [{ id: "svc_wiki", machine_id: "m1", machine_name: "vps-1" }] }),
}));

const project = (serviceIDs: string[]): Project => ({
  id: "prj_wiki",
  name: "wiki",
  title: "",
  service_ids: serviceIDs,
  environments: [{ id: "env_wiki", name: "production", main: true, service_ids: serviceIDs }],
  publication: null,
  created_at: "",
  updated_at: "",
});

function render(shown: Project): string {
  const markup = renderToStaticMarkup(
    <MemoryRouter>
      <NewEnvironment project={shown} onClose={() => {}} />
    </MemoryRouter>,
  );
  return markup.replace(/<[^>]*>/g, " ").replace(/&#x27;/g, "'").replace(/\s+/g, " ");
}

describe("C2 ajouter un environnement", () => {
  test("TestR_C2_1_AProjectWithServicesOffersToCopyTheMainEnvironment : « Copier production » et le nom « staging » prérempli", () => {
    const markup = renderToStaticMarkup(
      <MemoryRouter>
        <NewEnvironment project={project(["svc_wiki"])} onClose={() => {}} />
      </MemoryRouter>,
    );
    const text = markup.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
    expect(text).toContain("Copier production");
    expect(text).toContain(label("project.environment_kind_empty"));
    expect(text).toContain(label("project.environment_copy_plan"));
    expect(markup).toContain('value="staging"');
  });

  test("TestR_C2_1_AProjectWithoutServicesOnlyAddsAnEmptyEnvironment : rien à copier, pas de choix", () => {
    const text = render(project([]));
    expect(text).not.toContain("Copier production");
    expect(text).toContain(label("project.environment_add_submit"));
  });
});
