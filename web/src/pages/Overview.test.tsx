import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { AttentionLine } from "../api/attention";
import { Overview } from "./Overview";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ language: "fr" }),
  useIsVerbRoute: () => () => false,
  useThresholds: () => ({}),
  useCertificateThresholds: () => ({}),
}));

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

let lines: AttentionLine[] = [];

vi.mock("../api/attention", () => ({ useAttention: () => loaded({ lines }) }));
vi.mock("../api/machines", () => ({ useMachines: () => loaded({ machines: [], tokens: [], join: { ready: true } }) }));
vi.mock("../api/counts", () => ({ useCounts: () => loaded(null) }));
vi.mock("../api/alerts", () => ({ useAlerts: () => loaded(null) }));
vi.mock("../api/resources", () => ({ useCurrentResources: () => loaded(null) }));
vi.mock("../api/verbRequests", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/verbRequests")>()),
  useVerbRequests: () => loaded({ requests: [] }),
}));

function line(kind: AttentionLine["kind"], id: string, name: string, screen: string): AttentionLine {
  return { kind, object: { type: kind === "machine_offline" ? "machine" : "probe", id, name }, since: "2026-11-29T09:54:00Z", screen };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <Overview />
    </MemoryRouter>,
  );
}

// R-G1-11 : l'accueil rend les lignes de GET /api/attention dans l'ordre reçu,
// sans en ajouter, en retirer ni en réordonner.
test("« À traiter » rend les lignes reçues, dans l'ordre, ni plus ni moins", () => {
  lines = [
    line("alert_open", "p1", "base nextcloud", "/alertes/alerte/3"),
    line("machine_offline", "m1", "vps-paris-1", "/machines/m1"),
    line("alert_open", "p2", "site", "/alertes/alerte/1"),
  ];
  const markup = render();
  expect(markup).toContain("attention.title");
  const links = [...markup.matchAll(/<a href="([^"]+)"[^>]*>(attention\.kind_[a-z_]+)<\/a><\/b><span>([^<]*)<\/span>/g)].map((match) => `${match[2]} ${match[3]} ${match[1]}`);
  expect(links).toEqual([
    "attention.kind_alert_open base nextcloud /alertes/alerte/3",
    "attention.kind_machine_offline vps-paris-1 /machines/m1",
    "attention.kind_alert_open site /alertes/alerte/1",
  ]);
  expect(markup).not.toContain("attention.empty");
});

test("une liste vide le dit : « Rien ne t'attend. »", () => {
  lines = [];
  const markup = render();
  expect(markup).toContain("attention.empty");
  expect(markup).not.toContain("attention.kind_");
});

// Le nom d'un objet vient d'ailleurs : il s'affiche en texte, jamais en balise.
test("le nom d'un objet s'affiche en texte brut", () => {
  lines = [line("machine_offline", "m1", "<img src=x>", "/machines/m1")];
  const markup = render();
  expect(markup).not.toContain("<img src=x>");
  expect(markup).toContain("&lt;img src=x&gt;");
});
