/// <reference types="node" />
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../e2e/support/catalog";
import type { DeclaredServiceDetail, Project, ShownProject } from "../api/directory";
import { adoptPath } from "../lib/serviceSheet";
import { DeclaredServicePage } from "./DeclaredService";
import { Projects } from "./Projects";

// C1 §8, première moitié : un petit VPS (une machine, deux projets d'un
// service chacun) ne voit ni « production », ni « environnement », ni la
// machine. Les pages se rendent avec le catalogue français du serveur :
// c'est le texte que l'opérateur lit qui est jugé, pas les clés.
vi.mock("../i18n/context", async () => {
  const { label } = await import("../../e2e/support/catalog");
  const { format } = await import("../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }), useIsVerbRoute: () => () => false };
});

// Le service que la fiche montre : un test le change, la page le lit par useDeclaredService.
const shown = { service: undefined as unknown as DeclaredServiceDetail };

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

function project(id: string, name: string, serviceID: string): ShownProject {
  return {
    id,
    name,
    title: "",
    service_ids: [serviceID],
    environments: [{ id: `env_${id}`, name: "production", main: true, service_ids: [serviceID] }],
    publication: null,
    created_at: "",
    updated_at: "",
    base: false,
  };
}

const blog = project("prj_blog", "blog", "svc_ghost");
const nextcloud = project("prj_nc", "nextcloud", "svc_nc");

const ghost: DeclaredServiceDetail = {
  id: "svc_ghost",
  machine_id: "m1",
  machine_name: "vps-1",
  name: "ghost",
  title: "",
  nature: "application",
  category: "",
  category_deduced: "web",
  category_shown: "web",
  origin: "container",
  compose_project: "",
  public_url: "",
  declared_by: "operator",
  provides: [],
  units: [],
  environment_id: "env_prj_blog",
  project_id: "prj_blog",
  state: "running",
  mark: "",
  adopting: false, model: null, first_account: null,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
  variables: [],
  links: { probes: [], components: [] },
  addresses: [],
  proposed_address: "",
  public_url_settlement: "",
  address_protection: { sso: false, password: true },
};

shown.service = ghost;

vi.mock("../api/counts", () => ({ useCounts: () => loaded({ machines: { total: 1, online: 1 }, modules: [], verb_requests: { pending: 0 } }) }));
vi.mock("../api/alerts", () => ({ useAlerts: () => loaded({ alerts: [] }), acknowledgeAlert: () => Promise.resolve() }));
vi.mock("../components/ServiceLinks", () => ({ ServiceLinks: () => null }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useShownProjects: () => loaded({ projects: [blog, nextcloud], unfiled: 0 }),
  useProjects: () => loaded({ projects: [blog, nextcloud] as Project[] }),
  useDeclaredServices: () => loaded({ services: [ghost, { ...ghost, id: "svc_nc", name: "nextcloud", project_id: "prj_nc", environment_id: "env_prj_nc" }] }),
  usePlacementChoices: () => loaded({ choices: [] }),
  useDeclaredService: () => loaded(shown.service),
  useGaps: () => loaded({ services: [], undeclared: [] }),
}));

// Le texte que la page montre, sans les balises ni les attributs.
function textOf(markup: string): string {
  return markup.replace(/<[^>]*>/g, " ");
}

function renderAt(path: string, element: React.ReactNode, pattern: string): string {
  return textOf(
    renderToStaticMarkup(
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path={pattern} element={element} />
        </Routes>
      </MemoryRouter>,
    ),
  );
}

function expectNoLevelWithOneItem(text: string) {
  expect(text).not.toMatch(/production/i);
  expect(text).not.toMatch(/environnement/i);
  expect(text).not.toContain("vps-1");
  expect(text).not.toMatch(/sur quelle machine/i);
  expect(text).not.toContain(label("directory.machine_tip"));
}

describe("R-C1-10", () => {
  test("TestR_C1_10_ASmallVPSSeesNoLevelWithOneItem : Projets et la fiche d'un service se taisent sur l'environnement et la machine", () => {
    const projects = renderAt("/projets", <Projects />, "/projets");
    expect(projects).toContain("blog");
    expect(projects).toContain("nextcloud");
    expectNoLevelWithOneItem(projects);

    const sheet = renderAt("/services/annuaire/svc_ghost", <DeclaredServicePage />, "/services/annuaire/:id");
    // Le fil : Projets › blog › ghost, sans environnement ni machine.
    expect(sheet).toMatch(/Projets\s+blog\s+ghost/);
    expectNoLevelWithOneItem(sheet);
  });
});

describe("D5 : la fiche lit les Adresses", () => {
  const address = { id: "adr_1", host: "wiki.example.org", path: "/", kind: "checked" as const, sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "ok" as const, verdict: null, route: null };
  const sheet = () => renderAt("/services/annuaire/svc_ghost", <DeclaredServicePage />, "/services/annuaire/:id");

  test("une adresse et une public_url vide : la bande montre l'hôte de l'Adresse, et l'onglet Adresses est là", () => {
    shown.service = { ...ghost, public_url: "", addresses: [address] };
    const text = sheet();
    expect(text).toContain("wiki.example.org");
    expect(text).toContain(label("address.tab"));
  });

  test("sans adresse : ni onglet, la public_url d'un service pas migré en bande, « – » sans rien", () => {
    shown.service = { ...ghost, public_url: "https://old.example.org/x", addresses: [] };
    const text = sheet();
    expect(text).toContain("old.example.org");
    expect(text).not.toContain(label("address.tab"));
    shown.service = { ...ghost, public_url: "", addresses: [] };
    expect(sheet()).toContain(label("directory.fact_address_none"));
  });
});

describe("R-MODE-5 : la fiche garde « Prendre en main » tant que le service n'a pas démarré", () => {
  const sheet = () =>
    renderToStaticMarkup(
      <MemoryRouter initialEntries={["/services/annuaire/svc_ghost"]}>
        <Routes>
          <Route path="/services/annuaire/:id" element={<DeclaredServicePage />} />
        </Routes>
      </MemoryRouter>,
    );

  test("pris en main, pas encore démarré (adopting) : le lien vers la page est là, sans marque", () => {
    shown.service = { ...ghost, origin: "compose", mark: "", adopting: true };
    expect(sheet()).toContain(`href="${adoptPath("svc_ghost")}"`);
  });

  test("géré et démarré : plus de lien", () => {
    shown.service = { ...ghost, origin: "compose", mark: "", adopting: false };
    expect(sheet()).not.toContain(`href="${adoptPath("svc_ghost")}"`);
  });
});
