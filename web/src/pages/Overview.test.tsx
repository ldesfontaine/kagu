import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { AttentionGroup, AttentionKind, AttentionLine } from "../api/attention";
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

let groups: AttentionGroup[] = [];

vi.mock("../api/attention", () => ({ useAttention: () => loaded({ groups }) }));
vi.mock("../api/machines", () => ({ useMachines: () => loaded({ machines: [], tokens: [], join: { ready: true } }) }));
vi.mock("../api/counts", () => ({ useCounts: () => loaded(null) }));
vi.mock("../api/alerts", () => ({ useAlerts: () => loaded(null) }));
vi.mock("../api/resources", () => ({ useCurrentResources: () => loaded(null) }));
vi.mock("../api/verbRequests", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/verbRequests")>()),
  useVerbRequests: () => loaded({ requests: [] }),
}));

function line(kind: AttentionKind, id: string, name: string, screen: string, alertKind?: string): AttentionLine {
  return {
    kind,
    object: { type: kind === "machine_offline" ? "machine" : "probe", id, name },
    since: "2026-11-29T09:54:00Z",
    screen,
    ...(alertKind === undefined ? {} : { alert_kind: alertKind }),
  };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <Overview />
    </MemoryRouter>,
  );
}

// Ce que la carte montre : chaque pli (titre du genre, compte), puis ses
// lignes (titre, objet, adresse du lien).
function shown(markup: string): string[] {
  const found: string[] = [];
  for (const fold of markup.split('<details class="fold"').slice(1)) {
    const summary = /<\/span>([^<]+)<span class="fold-hint">(\d+)<\/span><\/summary>/.exec(fold);
    found.push(`${summary?.[1] ?? "?"} (${summary?.[2] ?? "?"})`);
    for (const match of fold.matchAll(/<a href="([^"]+)"[^>]*>([^<]+)<\/a><\/b>(?:<span>([^<]*)<\/span>)?/g)) {
      found.push(`  ${match[2]} | ${match[3] ?? ""} | ${match[1]}`);
    }
  }
  return found;
}

// R-G1-11, décision du 29/11/2026 : l'accueil rend les groupes de
// GET /api/attention dans l'ordre reçu, un pli par genre avec son compte, et
// dans chaque pli les lignes reçues, sans en ajouter, en retirer ni en
// réordonner. Une alerte se lit par son titre.
test("« À traiter » rend les groupes reçus, leur compte et leurs lignes, dans l'ordre", () => {
  groups = [
    { kind: "alert_open", lines: [line("alert_open", "p1", "base nextcloud", "/alertes/alerte/3", "probe_password_removed"), line("alert_open", "p2", "site", "/alertes/alerte/1", "cert_expiring")] },
    { kind: "machine_offline", lines: [line("machine_offline", "m1", "vps-paris-1", "/machines/m1")] },
  ];
  const markup = render();
  expect(markup).toContain("attention.title");
  expect(shown(markup)).toEqual([
    "attention.kind_alert_open (2)",
    "  alert.kind_probe_password_removed | base nextcloud | /alertes/alerte/3",
    "  alert.kind_cert_expiring | site | /alertes/alerte/1",
    "attention.kind_machine_offline (1)",
    "  vps-paris-1 |  | /machines/m1",
  ]);
  expect(markup).not.toContain("attention.empty");
});

test("les plis sont fermés : un clic déplie un genre", () => {
  groups = [{ kind: "machine_offline", lines: [line("machine_offline", "m1", "vps-paris-1", "/machines/m1")] }];
  const markup = render();
  expect(markup).toContain('<details class="fold">');
  expect(markup).not.toContain('<details class="fold" open');
});

test("une liste vide le dit : « Rien ne t'attend. »", () => {
  groups = [];
  const markup = render();
  expect(markup).toContain("attention.empty");
  expect(markup).not.toContain("attention.kind_");
});

// Le nom d'un objet vient d'ailleurs : il s'affiche en texte, jamais en balise.
test("le nom d'un objet s'affiche en texte brut", () => {
  groups = [{ kind: "machine_offline", lines: [line("machine_offline", "m1", "<img src=x>", "/machines/m1")] }];
  const markup = render();
  expect(markup).not.toContain("<img src=x>");
  expect(markup).toContain("&lt;img src=x&gt;");
});

// La carte du réseau est la vue « Carte » de Machines : l'accueil ne la garde pas.
test("l'accueil ne dessine plus la carte du réseau", () => {
  groups = [];
  expect(render()).not.toContain("netmap");
});
