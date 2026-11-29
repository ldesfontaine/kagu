import { expect, test } from "vitest";

import type { Container } from "../api/containers";
import type { Edge, NetworkResponse } from "../api/network";
import type { Probe } from "../api/probes";
import type { Translate } from "../i18n/context";
import { fitPorts, fitView, internetID, layoutNetwork, linksFrom, modeText, nodeHeight, nodeWidth, peersOf, probesOf, publicPorts, zoomView } from "./network";

function container(id: string, name: string, extra: Partial<Container> = {}): Container {
  return {
    id,
    machine_id: "m",
    machine_name: "vps",
    kind: "container",
    name,
    group: "ocfix",
    container_id: id,
    image: "alpine:3.20",
    image_id: "",
    image_short_name: "alpine",
    image_is_database: false,
    compose_service: "",
    compose_dir: "",
    compose_file: "",
    update_policy: "watch",
    declared_service_id: "",
    image_check: null,
    state: "running",
    observed: true,
    machine_last_seen_at: "2026-09-19T09:00:00Z",
    exit_code: 0,
    oom_killed: false,
    killed: false,
    stop_requested: false,
    health: "",
    restart_count: 0,
    ports: [],
    network_mode: "ocfix_back",
    privileged: false,
    networks: [],
    depends_on: [],
    exposure: [],
    created_at: "2026-09-19T09:00:00Z",
    started_at: null,
    finished_at: null,
    first_seen_at: "2026-09-19T09:00:00Z",
    last_seen_at: "2026-09-19T09:00:00Z",
    archived_at: null,
    current: null,
    ...extra,
  };
}

const back = { network_id: "back", name: "ocfix_back", ip: "172.20.0.2", aliases: [] };
const front = { network_id: "front", name: "ocfix_front", ip: "172.22.0.2", aliases: [] };

// web publié et hors groupe ; db et cache dans le réseau interne ; lonely
// arrêté sur le bridge.
const response: NetworkResponse = {
  machine_id: "m",
  machine_name: "vps",
  online: true,
  engine: null,
  containers: [
    container("web", "web", { networks: [front], depends_on: [{ name: "db", source: "compose" }] }),
    container("db", "db", { networks: [back] }),
    container("cache", "cache", { networks: [back] }),
    container("lonely", "lonely", { state: "exited", network_mode: "bridge" }),
  ],
  groups: [{ network_id: "back", name: "ocfix_back", internal: true, members: ["db", "cache"] }],
  edges: [
    { from: internetID, to: "web", kind: "public", port: 18081, protocol: "tcp" },
    { from: "web", to: "db", kind: "depends", link_id: "l1", nature: "order", proof: "declared", signal: "depends_on" },
    { from: "cache", to: "db", kind: "depends", link_id: "l2", nature: "order", proof: "declared", signal: "container_link", stale: true },
  ],
};

test("layoutNetwork met Internet, puis ce qu'il atteint, puis le reste", () => {
  const layout = layoutNetwork(response, "all");
  const byID = new Map(layout.nodes.map((node) => [node.id, node]));
  const internet = byID.get(internetID)!;
  const web = byID.get("web")!;
  const lonely = byID.get("lonely")!;
  const db = byID.get("db")!;
  expect(internet.x).toBeLessThan(web.x);
  // Internet est en face de la colonne qu'il atteint.
  expect(internet.y + nodeHeight / 2).toBeCloseTo(web.y + nodeHeight / 2);
  expect(web.public).toBe(true);
  // Le groupe sans membre publié et le conteneur seul vont dans la
  // dernière colonne, le groupe d'abord.
  expect(db.x).toBe(lonely.x);
  expect(db.x).toBeGreaterThan(web.x + nodeWidth);
  expect(db.y).toBeLessThan(lonely.y);
  expect(layout.groups).toHaveLength(1);
  const group = layout.groups[0]!;
  expect(db.x).toBeGreaterThan(group.x);
  expect(db.y).toBeGreaterThan(group.y);
  expect(db.y + nodeHeight).toBeLessThan(group.y + group.height);
  expect(layout.width).toBeGreaterThan(group.x + group.width);
  expect(layout.height).toBeGreaterThanOrEqual(group.y + group.height);
});

test("layoutNetwork garde dans la première colonne un groupe qui abrite un container publié", () => {
  const grouped: NetworkResponse = {
    ...response,
    groups: [{ network_id: "back", name: "ocfix_back", internal: true, members: ["web", "db", "cache"] }],
  };
  const layout = layoutNetwork(grouped, "all");
  const byID = new Map(layout.nodes.map((node) => [node.id, node]));
  const group = layout.groups[0]!;
  expect(byID.get("web")!.x).toBe(group.x + 14);
  expect(byID.get("web")!.y).toBeLessThan(byID.get("db")!.y);
  expect(byID.get("lonely")!.x).toBeGreaterThan(group.x + group.width);
});

test("layoutNetwork trace une arête par lien visible, la boucle dans la colonne", () => {
  const layout = layoutNetwork(response, "all");
  expect(layout.edges).toHaveLength(3);
  const publicEdge = layout.edges.find((placed) => placed.edge.kind === "public")!;
  expect(publicEdge.path.startsWith("M")).toBe(true);
  expect(publicEdge.path).toContain("H");
  const loop = layout.edges.find((placed) => placed.edge.from === "cache")!;
  expect(loop.path).toContain("V");
  expect(loop.labelX).toBeGreaterThan(layout.nodes.find((node) => node.id === "cache")!.x + nodeWidth);
});

test("layoutNetwork cache ce que le filtre retire, groupes vides compris", () => {
  const layout = layoutNetwork(response, "stopped");
  expect(layout.nodes.map((node) => node.id)).toEqual([internetID, "lonely"]);
  expect(layout.groups).toHaveLength(0);
  expect(layout.edges).toHaveLength(0);
});

test("fitView fait tenir le graphe sans l'agrandir, zoomView reste borné", () => {
  const layout = layoutNetwork(response, "all");
  const fitted = fitView(layout, layout.width * 2, layout.height * 2);
  expect(fitted.scale).toBe(1);
  expect(fitted.x).toBeCloseTo(layout.width / 2);
  const cramped = fitView(layout, layout.width / 2, layout.height);
  expect(cramped.scale).toBeCloseTo(0.5);
  expect(zoomView(fitted, 100, 800, 600).scale).toBe(2);
  expect(zoomView(fitted, 0.01, 800, 600).scale).toBe(0.4);
  expect(fitView(layout, 0, 0)).toEqual({ scale: 1, x: 0, y: 0 });
});

test("peersOf et publicPorts lisent les faits du serveur", () => {
  const peers = peersOf(response.containers[1]!, response.containers);
  expect(peers).toHaveLength(1);
  expect(peers[0]!.network).toBe("ocfix_back");
  expect(peers[0]!.containers.map((peer) => peer.name)).toEqual(["cache"]);
  expect(peersOf(response.containers[3]!, response.containers)).toEqual([]);
  expect(publicPorts([...response.edges, { from: internetID, to: "web", kind: "public", port: 80 }])).toEqual([80, 18081]);
});

test("probesOf rend les sondes du service déclaré, et rien pour un conteneur non déclaré", () => {
  const probes = [{ id: "p1", service_id: "svc_1" }, { id: "p2", service_id: "svc_2" }, { id: "p3", service_id: "" }] as Probe[];
  expect(probesOf(probes, { declared_service_id: "svc_1" }).map((probe) => probe.id)).toEqual(["p1"]);
  // Une sonde sans conteneur ne se rattache pas à un conteneur sans service déclaré.
  expect(probesOf(probes, { declared_service_id: "" })).toEqual([]);
});

test("fitPorts écrit tous les ports quand la place suffit", () => {
  expect(fitPorts([80, 443], 40, 10)).toBe(":80 · :443");
  expect(fitPorts([], 40, 10)).toBe("");
});

test("fitPorts garde autant de ports que la place permet, puis compte le reste", () => {
  // Avec 5 signes de libellé : les trois ports font 18 signes, deux ports
  // et « +1 » en font 15, un port et « +2 » en font 8.
  expect(fitPorts([80, 443, 8080], 23, 5)).toBe(":80 · :443 · :8080");
  expect(fitPorts([80, 443, 8080], 22, 5)).toBe(":80 · :443 · +1");
  expect(fitPorts([80, 443, 8080], 20, 5)).toBe(":80 · :443 · +1");
  expect(fitPorts([80, 443, 8080], 19, 5)).toBe(":80 · +2");
});

test("fitPorts garde au moins un port, même quand la place manque", () => {
  expect(fitPorts([80, 443, 8080], 1, 10)).toBe(":80 · +2");
});

const modeTranslate: Translate = (key, ...args) => [key, ...args].join(":");

test("modeText traduit host et none, et dit un tiret quand le mode est vide", () => {
  expect(modeText(modeTranslate, { network_mode: "host" })).toBe("network.mode_host");
  expect(modeText(modeTranslate, { network_mode: "none" })).toBe("network.mode_none");
  expect(modeText(modeTranslate, { network_mode: "" })).toBe("–");
});

test("modeText rend le nom d'un réseau tel quel et raccourcit l'identifiant d'un conteneur partagé", () => {
  expect(modeText(modeTranslate, { network_mode: "ocfix_back" })).toBe("ocfix_back");
  expect(modeText(modeTranslate, { network_mode: "container:0123456789abcdef0123" })).toBe("network.mode_container:0123456789ab");
});

test("une route du proxy se lit à part des dépendances : le proxy n'attend pas l'application", () => {
  const order: Edge = { from: "proxy", to: "db", kind: "depends", nature: "order", proof: "declared" };
  const route: Edge = { from: "proxy", to: "app", kind: "depends", nature: "route", proof: "declared" };
  const other: Edge = { from: "app", to: "db", kind: "depends", nature: "order", proof: "declared" };
  const published: Edge = { from: "internet", to: "proxy", kind: "public", port: 443 };
  const { dependencies, routes } = linksFrom([order, route, other, published], "proxy");
  expect(dependencies).toEqual([order]);
  expect(routes).toEqual([route]);
});
