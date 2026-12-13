import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { AgentRights, Machine } from "../api/machines";
import { MachinePage } from "./Machine";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../i18n/context", () => {
  const t = (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`);
  return {
    useT: () => t,
    useI18n: () => ({ t, language: "fr" }),
    useIsVerbRoute: () => () => false,
    useThresholds: () => ({}),
    useRightNames: () => [],
  };
});

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

let machines: Machine[] = [];

vi.mock("../api/machines", () => ({
  useMachines: () => loaded({ machines, pending: [], join: { ready: true } }),
  useMachineSheet: () => loaded({ arrival: [] }),
  deleteMachine: () => Promise.resolve(),
}));
vi.mock("../api/resources", () => ({ useMachineResources: () => loaded(null) }));

function machine(id: string, over: Partial<Machine> = {}): Machine {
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
    ...over,
  };
}

function render(path: string): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/machines/:id/:tab?" element={<MachinePage />} />
      </Routes>
    </MemoryRouter>,
  );
}

// Les segments du fil, dans l'ordre : leur texte et leur lien (vide pour du texte).
function crumbsOf(markup: string): string[] {
  const trail = /<nav class="breadcrumb"[\s\S]*?<\/nav>/.exec(markup)?.[0] ?? "";
  return [...trail.matchAll(/<li>(?:<a href="([^"]*)"[^>]*>|<span[^>]*>)([^<]*)/g)].map((match) => `${match[2] ?? ""}${match[1] === undefined ? "" : ` → ${match[1]}`}`);
}

// Les onglets de la fiche : leur adresse et leur libellé.
function tabsOf(markup: string): string[] {
  const nav = /<nav class="tabs[^"]*"[\s\S]*?<\/nav>/.exec(markup)?.[0] ?? "";
  return [...nav.matchAll(/<a[^>]*href="([^"]*)"[^>]*>([^<]*)<\/a>/g)].map((match) => `${match[2] ?? ""} → ${match[1] ?? ""}`);
}

// La bande de faits : ce qui va de son début aux onglets.
function factStripOf(markup: string): string {
  return /<div class="fact-strip">[\s\S]*?(?=<nav class="tabs)/.exec(markup)?.[0] ?? "";
}

const rights: AgentRights = {
  set: "manage",
  set_lines: [],
  root_here: false,
  root_equivalent: false,
  groups: (["see", "deploy", "backup", "enter", "network"] as const).map((name, index) => ({
    name,
    state: index < 3 ? "ok" : "missing",
    until: null,
    worth_root: false,
    host_terminal: false,
    rights: [],
    grant_line: "",
    request_right: "",
    revoke_line: "",
  })),
  prepare_line: "",
};

beforeEach(() => {
  machines = [machine("vps-1")];
});

describe("Machine", () => {
  it("R-OBJ-10 : la fiche d'une machine seule ne dit ni projet ni environnement, et son fil est « Machines › nom »", () => {
    const markup = render("/machines/vps-1/droits");
    expect(crumbsOf(markup)).toEqual(["nav.machines → /machines", "vps-1"]);
    expect(markup).not.toMatch(/project|environment/);
    // L'en-tête d'objet : le dessin, le nom, la puce, la ligne de faits.
    expect(markup).toContain('class="glyph machine"');
    expect(markup).toMatch(/<h1>vps-1<\/h1><span class="machine-state">/);
    expect(markup).toContain('<p class="sub">machine.kind_vps · Debian 12</p>');
  });

  it("le sélecteur de machine ouvre les actions de l'en-tête", () => {
    machines = [machine("vps-1"), machine("vps-2")];
    const actions = /<div class="actions">[\s\S]*?<\/header>/.exec(render("/machines/vps-1/droits"))?.[0] ?? "";
    expect(actions).toMatch(/^<div class="actions"><button[^>]*class="select"[^>]*role="combobox"[^>]*aria-label="machine.select"/);
    expect(actions).toContain("machine.reenroll");
  });

  it("la bande garde le débit du réseau, reçu et émis, en ligne sous ses cases", () => {
    const strip = factStripOf(render("/machines/vps-1/droits"));
    expect(strip).toMatch(/<p class="fact-strip-line">[\s\S]*resource\.network[\s\S]*<b>–<\/b><span>resource\.unavailable_text<\/span><\/p>/);
  });

  it("le fil d'un invité passe par son hôte : « Machines › pve › dns »", () => {
    machines = [machine("pve"), machine("dns", { kind: "vm", host: { machine_id: "pve", machine_name: "pve", node: "pve", source: "guest" } })];
    expect(crumbsOf(render("/machines/dns/droits"))).toEqual(["nav.machines → /machines", "pve → /machines/pve", "dns"]);
  });

  it("la machine Kagu le dit sur sa ligne de faits", () => {
    machines = [machine("local", { name: "kagu" })];
    expect(render("/machines/local/droits")).toContain('<p class="sub">machine.kind_vps · Debian 12 · machine.carries_server</p>');
  });

  it("l'onglet Droits a sa place parmi les onglets du jour, et la bande de faits y mène", () => {
    machines = [machine("vps-1", { modules: ["containers", "probes", "ssh_keys", "systemd_units", "hypervisor"] })];
    const markup = render("/machines/vps-1/droits");
    expect(tabsOf(markup)).toEqual([
      "tab.summary → /machines/vps-1",
      "module.containers → /machines/vps-1/services",
      "module.probes → /machines/vps-1/disponibilite",
      "tab.network → /machines/vps-1/reseau",
      "tab.maintenance → /machines/vps-1/entretien",
      "module.ssh_keys → /machines/vps-1/ssh",
      "module.systemd_units → /machines/vps-1/systemd",
      "tab.exposure → /machines/vps-1/exposition",
      "module.hypervisor → /machines/vps-1/hyperviseur",
      "tab.logs → /machines/vps-1/journaux",
      "tab.rights → /machines/vps-1/droits",
      "tab.agent → /machines/vps-1/agent",
    ]);
    const strip = factStripOf(markup);
    expect(strip.match(/class="card-b stat stat-compact stat-wide-foot"/g)).toHaveLength(4);
    expect(strip).toMatch(/<a class="stat-link" href="\/machines\/vps-1\/droits"[^>]*>[\s\S]*?tab\.rights[\s\S]*?rights\.fact_no_agent/);
  });

  it("la case Droits dit le jeu posé et combien de groupes il permet, tels que le serveur les juge", () => {
    const agent = { revoked_at: null, rights } as unknown as Machine["agent"];
    machines = [machine("vps-1", { agent })];
    const strip = factStripOf(render("/machines/vps-1/journaux"));
    expect(strip).toContain("rights.manage");
    expect(strip).toContain("rights.fact_groups(3|5)");
  });
});
