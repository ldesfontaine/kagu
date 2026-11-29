import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { expect, test, vi } from "vitest";

import type { DeclaredService } from "../../api/directory";
import { ServiceLinks } from "../../components/ServiceLinks";
import { LinkModal } from "./LinkModal";

vi.mock("../../i18n/context", () => ({ useT: () => (key: string) => key }));

function service(id: string, name: string): DeclaredService {
  return { id, name, machine_id: "vps", machine_name: "vps", origin: "compose", units: [{ id: `${id}-unit`, name }] } as unknown as DeclaredService;
}

const wordpress = service("svc_wordpress", "wordpress");
const matomo = service("svc_matomo", "matomo");

vi.mock("../../api/directory", () => ({
  useDeclaredService: () => ({ data: { ...wordpress, links: { probes: [], components: [] } }, error: null, reload: () => {} }),
  useDeclaredServices: () => ({ data: { services: [wordpress, matomo] }, error: null, reload: () => {} }),
}));

// Le choix fermé ne rend que sa valeur : la doublure rend toutes les options.
vi.mock("../../components/Select", () => ({
  Select: ({ id, options }: { id: string; options: { value: string; label: string }[] }) => <span id={id}>{options.map((option) => option.label).join(" | ")}</span>,
}));

vi.mock("../../api/links", () => ({
  useServiceLinks: () => ({ data: null, error: null, reload: () => {} }),
}));

function renderAt(path: string): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/services/annuaire/:id" element={<ServiceLinks serviceID="svc_wordpress" />} />
        <Route path="/services/annuaire/:id/liens/nouveau" element={<LinkModal />} />
      </Routes>
    </MemoryRouter>,
  );
}

test("« Dépend de… » ouvre le choix du service utilisé", () => {
  const card = renderAt("/services/annuaire/svc_wordpress");
  expect(card).toContain("link.depends_on");
  expect(card).toContain('href="/services/annuaire/svc_wordpress/liens/nouveau"');

  const dialog = renderAt("/services/annuaire/svc_wordpress/liens/nouveau");
  expect(dialog).toContain('id="link-peer"');
  expect(dialog).toContain("matomo");
  expect(dialog).toContain("link.direction_outgoing");
});

// QA-31 : seul le libellé change, la fenêtre garde les deux sens.
test("le sens « est utilisé par » reste proposé", () => {
  expect(renderAt("/services/annuaire/svc_wordpress/liens/nouveau")).toContain("link.direction_incoming");
});
