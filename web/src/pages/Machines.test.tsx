import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Machine } from "../api/machines";
import type { ViewMode } from "../lib/viewMode";
import { Machines } from "./Machines";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ t: (key: string) => key, language: "fr" }),
  useIsVerbRoute: () => () => false,
  useThresholds: () => ({}),
}));

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

let machines: Machine[] = [];
let mode: ViewMode = "cards";

vi.mock("../api/machines", () => ({
  useMachines: () => loaded({ machines, pending: [], join: { ready: true } }),
  deleteMachineToken: () => Promise.resolve(),
}));
vi.mock("../api/counts", () => ({ useCounts: () => loaded({ modules: [] }) }));
vi.mock("../api/resources", () => ({ useCurrentResources: () => loaded({ machines: [] }) }));
vi.mock("../api/actions", () => ({ useAgentUpdatePlan: () => loaded(null) }));
vi.mock("../api/directory", () => ({ useDeclaredServices: () => loaded({ services: [{ machine_id: "m1" }, { machine_id: "m1" }] }) }));
vi.mock("../api/network", () => ({ useNetworkMap: () => ({ data: null, error: null, reload: () => {} }) }));
vi.mock("../hooks/useViewMode", () => ({ useViewMode: () => [mode, () => {}] }));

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

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <Machines tab="list" />
    </MemoryRouter>,
  );
}

// Les noms des vues offertes par la bascule, dans l'ordre.
function offeredViews(markup: string): string[] {
  const toggle = /<span class="seg view-toggle"[\s\S]*?<\/span><\/span>/.exec(markup)?.[0] ?? "";
  return [...toggle.matchAll(/aria-label="(entity\.view_[a-z]+)"/g)].map((match) => match[1] ?? "");
}

beforeEach(() => {
  machines = [machine("m1")];
  mode = "cards";
});

describe("Machines", () => {
  it("TestR_OBJ_10_ProjectsAndMachinesStayWithOneItem : avec une seule machine, la liste Machines se montre, avec « Ajouter », et ses tuiles ne disent ni projet ni environnement", () => {
    const markup = render();
    expect(markup).toContain('class="tile-grid"');
    expect(markup).toMatch(/<a class="tile-name linked" href="\/machines\/m1"[^>]*>m1<\/a>/);
    // La tuile « Ajouter » termine la grille : c'est par la liste qu'on ajoute.
    expect(markup).toContain("machines.add_tile_text");
    expect(markup).not.toMatch(/project|environment/);
  });

  it("une tuile de machine : son dessin, son type, son état, son système, deux jauges, ses services", () => {
    const markup = render();
    expect(markup).toContain('<span class="glyph machine" aria-hidden="true"><span class="glyph-dot ok"></span></span>');
    expect(markup).toContain("machine.kind_vps");
    expect(markup).toContain("state.online");
    expect(markup).toContain('<span class="tile-line">Debian 12</span>');
    expect(markup).toContain("resource.memory");
    expect(markup).toContain("resource.disk");
    expect(markup).not.toContain("resource.cpu");
    expect(markup).toContain("machines.tile_services(2)");
  });

  it("une machine qui ne répond pas prend deux colonnes, son point est rouge", () => {
    machines = [machine("m1", { online: false, presence: "offline" })];
    const markup = render();
    expect(markup).toContain('class="card tile is-attention"');
    expect(markup).toContain('<span class="glyph-dot danger"></span>');
  });

  it("trois vues, la carte en troisième", () => {
    expect(offeredViews(render())).toEqual(["entity.view_cards", "entity.view_table", "entity.view_map"]);
  });

  it("le tableau garde l'arbre, la carte dessine le réseau", () => {
    mode = "table";
    const table = render();
    expect(table).toContain("machines.col_machine");
    expect(table).not.toContain('class="tile-grid"');

    mode = "map";
    const map = render();
    expect(map).toContain('class="netmap"');
    expect(map).not.toContain('class="tile-grid"');
    expect(map).not.toContain("machines.col_machine");
  });
});
