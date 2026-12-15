import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { AttentionGroup, AttentionKind, AttentionLine } from "../api/attention";
import type { Counts } from "../api/counts";
import type { ShownProject } from "../api/directory";
import type { FirstStepLine } from "../api/firstSteps";
import type { Machine } from "../api/machines";
import { Overview } from "./Overview";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ t: (key: string) => key, language: "fr" }),
  useIsVerbRoute: () => () => false,
  useThresholds: () => ({}),
  useCertificateThresholds: () => ({}),
}));

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

let groups: AttentionGroup[] = [];
let steps: FirstStepLine[] = [];
let machines: Machine[] = [];
let projects: ShownProject[] = [];
let counts: Counts | null = null;

vi.mock("../api/attention", () => ({ useAttention: () => loaded({ groups }) }));
vi.mock("../api/firstSteps", () => ({ useFirstSteps: () => loaded({ steps }) }));
vi.mock("../api/machines", () => ({ useMachines: () => loaded({ machines, pending: [], join: { ready: true } }) }));
vi.mock("../api/counts", () => ({ useCounts: () => loaded(counts) }));
vi.mock("../api/backups", () => ({ useBackupOverview: () => loaded({ sources: [], targets: [], machines: [] }) }));
vi.mock("../api/resources", () => ({ useCurrentResources: () => loaded({ machines: [] }) }));
vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useShownProjects: () => loaded({ projects, unfiled: 0 }),
  useDeclaredServices: () => loaded({ services: [] }),
}));
vi.mock("../api/verbRequests", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/verbRequests")>()),
  // Une demande attend : l'accueil ne la montre plus, la page « Agents IA » est son seul écran (R-G2-2).
  useVerbRequests: () => loaded({ requests: [{ id: "r1", verb: "machine.delete", object: { id: "m1", name: "nas" }, token_name: "agent" }] }),
}));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../hooks/useAgentHint", () => ({ useAgentHint: () => () => undefined }));

function machine(id: string): Machine {
  return {
    id,
    name: id,
    hostname: id,
    address: "203.0.113.4",
    os: "Debian 12",
    arch: "amd64",
    online: true,
    presence: "online",
    report_rejected: [],
    update_last: false,
    last_seen_at: null,
    agent: null,
    proxmox: { declared: false, guests: 0, last_error: "", backup_blind: false, node: "", cluster: null, guest_list: [], hosted: null },
    roles: [],
    role: "generic",
    modules: [],
    base_domain: "",
    public_name: "",
    kind: "vps",
    kind_override: "",
    security_pending: null,
    host: null,
  };
}

function project(id: string, name: string): ShownProject {
  return {
    id,
    name,
    title: "",
    service_ids: [],
    environments: [{ id: `env_${id}`, name: "production", main: true, service_ids: [] }],
    publication: null,
    created_at: "",
    updated_at: "",
    base: false,
  };
}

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

// Ce que la carte « À traiter » montre : chaque pli (titre du genre, compte),
// puis ses lignes (titre, objet, adresse du lien).
function shownAttention(markup: string): string[] {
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

// Les lignes de « Premiers pas » : le libellé, cochée ou non, son lien.
function shownSteps(markup: string): string[] {
  return [...markup.matchAll(/<li class="checklist-item( done)?"><label><input type="checkbox" class="checkbox" disabled=""( checked="")?\/>([^<]+)<\/label>(?:<div class="checklist-body"><a[^>]*href="([^"]+)")?/g)].map(
    (match) => `${match[3] ?? "?"} | ${match[2] === undefined ? "à faire" : "faite"}${match[1] === undefined ? "" : " grisée"} | ${match[4] ?? ""}`,
  );
}

beforeEach(() => {
  groups = [];
  steps = [];
  machines = [machine("vps-paris-1")];
  projects = [];
  counts = null;
});

describe("Overview", () => {
  // R-G1-11, décision du 29/11/2026 : l'accueil rend les groupes de
  // GET /api/attention dans l'ordre reçu, un pli par genre avec son compte, et
  // dans chaque pli les lignes reçues, sans en ajouter, en retirer ni en
  // réordonner. Une alerte se lit par son titre.
  it("R-G1-11 : « À traiter » rend GET /api/attention ligne pour ligne, dans son ordre", () => {
    // L'ordre du serveur, ni alphabétique ni par date : un tri de l'écran se verrait.
    groups = [
      { kind: "machine_offline", lines: [line("machine_offline", "m2", "vps-lyon-2", "/machines/m2"), line("machine_offline", "m1", "vps-annecy-1", "/machines/m1")] },
      { kind: "alert_open", lines: [line("alert_open", "p2", "site", "/alertes/alerte/1", "cert_expiring"), line("alert_open", "p1", "base nextcloud", "/alertes/alerte/3", "probe_password_removed")] },
    ];
    const markup = render();
    expect(markup).toContain("attention.title");
    expect(shownAttention(markup)).toEqual([
      "attention.kind_machine_offline (2)",
      "  vps-lyon-2 |  | /machines/m2",
      "  vps-annecy-1 |  | /machines/m1",
      "attention.kind_alert_open (2)",
      "  alert.kind_cert_expiring | site | /alertes/alerte/1",
      "  alert.kind_probe_password_removed | base nextcloud | /alertes/alerte/3",
    ]);
    expect(markup).not.toContain("attention.empty");
  });

  // R-OBJ-10 : une seule machine et aucun projet ; « Ce qui tourne » montre la
  // tuile de la machine et « Ajouter », et rien n'y parle de projet ni
  // d'environnement.
  it("R-OBJ-10 : une machine et aucun projet, l'accueil montre sa tuile et « Ajouter », sans projet ni environnement", () => {
    const markup = render();
    const running = markup.slice(markup.indexOf("home.running"));
    expect(running).toMatch(/<a class="tile-name linked" href="\/machines\/vps-paris-1"[^>]*>vps-paris-1<\/a>/);
    expect(running).toContain('class="tile tile-add"');
    expect(running).toContain("project.new_service");
    expect(running).toContain("home.running_add_text");
    expect(running).not.toMatch(/project\.tile|environment|href="\/projets/);
  });

  it("les plis sont fermés : un clic déplie un genre", () => {
    groups = [{ kind: "machine_offline", lines: [line("machine_offline", "m1", "vps-paris-1", "/machines/m1")] }];
    const markup = render();
    expect(markup).toContain('<details class="fold">');
    expect(markup).not.toContain('<details class="fold" open');
  });

  it("une liste vide le dit : « Rien ne vous attend. »", () => {
    const markup = render();
    expect(markup).toContain("attention.empty");
    expect(markup).not.toContain("attention.kind_");
  });

  // Le nom d'un objet vient d'ailleurs : il s'affiche en texte, jamais en balise.
  it("le nom d'un objet s'affiche en texte brut", () => {
    groups = [{ kind: "machine_offline", lines: [line("machine_offline", "m1", "<img src=x>", "/machines/m1")] }];
    const markup = render();
    expect(markup).not.toContain("<img src=x>");
    expect(markup).toContain("&lt;img src=x&gt;");
  });

  it("l'accueil ne dessine plus la carte du réseau", () => {
    expect(render()).not.toContain("netmap");
  });

  // « Premiers pas » rend les lignes du serveur telles quelles : la faite
  // cochée et grisée, sans geste ; chaque autre avec le lien de son geste.
  it("« Premiers pas » rend les lignes du serveur, cochées comme il le dit", () => {
    steps = [
      { step: "followed", done: true, screen: "/machines" },
      { step: "backup", done: false, screen: "/sauvegardes/destinations/nouvelle" },
      { step: "deploy", done: false, screen: "/catalogue" },
      { step: "totp", done: false, screen: "/parametres#acces" },
    ];
    const markup = render();
    expect(markup).toContain("home.first_steps");
    expect(shownSteps(markup)).toEqual([
      "home.step_followed | faite grisée | ",
      "home.step_backup | à faire | /sauvegardes/destinations/nouvelle",
      "home.step_deploy | à faire | /catalogue",
      "home.step_totp | à faire | /parametres#acces",
    ]);
  });

  // En SSO, le serveur ne rend pas la ligne du code : l'écran n'en ajoute pas.
  it("« Premiers pas » en SSO : trois lignes, sans le code", () => {
    steps = [
      { step: "followed", done: true, screen: "/machines" },
      { step: "backup", done: false, screen: "/sauvegardes/destinations/nouvelle" },
      { step: "deploy", done: true, screen: "/catalogue" },
    ];
    const markup = render();
    expect(shownSteps(markup)).toHaveLength(3);
    expect(markup).not.toContain("home.step_totp");
  });

  it("tout est fait : le serveur rend une liste vide, la carte n'est pas là", () => {
    expect(render()).not.toContain("home.first_steps");
  });

  // L'ordre de la page : la bande, « Premiers pas », « À traiter », la carte
  // des demandes, « Ce qui tourne ». Aucune carte « À configurer ».
  it("de haut en bas : la bande, « Premiers pas », « À traiter », « Ce qui tourne »", () => {
    steps = [{ step: "backup", done: false, screen: "/sauvegardes/destinations/nouvelle" }];
    const markup = render();
    const order = ['class="overview-stats"', "home.first_steps", "attention.title", "home.running"].map((needle) => markup.indexOf(needle));
    expect(order.every((index) => index > -1)).toBe(true);
    expect([...order].sort((first, second) => first - second)).toEqual(order);
    expect(markup).not.toMatch(/to_configure|setup_hint/);
  });

  it("six machines au plus, puis « Tout voir »", () => {
    machines = ["a", "b", "c", "d", "e", "f", "g"].map((id) => machine(`vps-${id}`));
    projects = [project("prj_blog", "blog")];
    const markup = render();
    expect(markup.match(/href="\/machines\/vps-/g)).toHaveLength(6);
    expect(markup).not.toContain(">vps-g<");
    expect(markup).toMatch(/<a href="\/machines"[^>]*>overview\.see_all<\/a>/);
    expect(markup).toContain(">blog<");
    expect(markup).not.toContain('class="tile tile-add"');
  });

  it("R-G2-2 : une demande en attente n'est plus sur l'accueil", () => {
    counts = null;
    const markup = render();
    expect(markup).not.toContain("verb_request.title");
    expect(markup).not.toContain("verb_request.confirm");
  });

  // La tuile Alertes dit ce qui reste à lire ; laquelle presse, « À traiter »
  // le dit (R-G1-11) : aucune alerte n'est rangée ici.
  it("la tuile Alertes compte, sans choisir de plus urgente", () => {
    counts = {
      machines: { total: 1, online: 1 },
      projects: 0,
      jobs: { total: 0, attention: 0 },
      containers: { total: 0, attention: 0, unknown: 0, updates: 0 },
      probes: { total: 0, attention: 0 },
      certificates: { total: 0, expiring: 0, expired: 0, soonest_expires_at: null },
      status: { open_incidents: 0 },
      alerts: { open: 3, unacknowledged: 2 },
      modules: [],
      verb_requests: { pending: 0 },
    };
    const markup = render();
    expect(markup).toContain("overview.alerts_unacknowledged(2)");
    // Le pied ne nomme aucune alerte : ni fait, ni objet.
    expect(markup).not.toMatch(/alert\.fact_|alerts_top/);
  });
});
