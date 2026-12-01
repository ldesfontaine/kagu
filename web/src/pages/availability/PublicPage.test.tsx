import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, expect, test, vi } from "vitest";

import type { Project } from "../../api/directory";
import type { StatusComponent } from "../../api/status";
import { PublicPage } from "./PublicPage";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

vi.mock("../../hooks/useAgentHint", () => ({ useAgentHint: () => () => undefined }));

const project: Project = {
  id: "prj_blog",
  name: "blog",
  title: "",
  service_ids: [],
  environments: [],
  publication: { slug: "blog", announcement: "", language: "", public_url: "https://example.org/statut/blog", published_at: "2026-11-01T10:00:00Z" },
  created_at: "2026-11-01T10:00:00Z",
  updated_at: "2026-11-01T10:00:00Z",
};

function component(id: string, frozen: boolean): StatusComponent {
  return { id, project_id: "prj_blog", name: id, position: 0, members: [], implicit: false, frozen, derived: "", effective: "", created_at: "2026-11-01T10:00:00Z" };
}

let components: StatusComponent[] = [];

vi.mock("../../api/directory", () => ({ useProject: () => ({ data: project, error: null, reload: () => undefined }) }));
vi.mock("../../api/status", () => ({
  returnToAutomatic: () => Promise.resolve(),
  useStatusComponents: () => ({ data: { public_url: "", global: "", pages: {}, components }, error: null, reload: () => undefined }),
}));

beforeEach(() => {
  components = [];
});

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/disponibilite/pages/prj_blog"]}>
      <Routes>
        <Route path="/disponibilite/pages/:id" element={<PublicPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

test("R-C1-14 : une page dont tous les composants ont été gardés le dit et offre d'y revenir", () => {
  components = [component("Site", true), component("Courrier", true)];
  const markup = render();
  expect(markup).toContain("availability.frozen_note");
  expect(markup).toContain("availability.back_to_automatic");
  expect(markup).toContain("availability.frozen");
});

test("un seul composant saisi : ni la note ni le geste", () => {
  components = [component("Site", true), component("Courrier", false)];
  const markup = render();
  expect(markup).not.toContain("availability.frozen_note");
  expect(markup).not.toContain("availability.back_to_automatic");
});
