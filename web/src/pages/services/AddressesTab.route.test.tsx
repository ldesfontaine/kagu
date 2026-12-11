/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { Address } from "../../api/directory";
import { AddressesTab } from "./AddressesTab";

// T07-10, R-ADR-6 : la route à coller dans le proxy en place. Le serveur rend le
// texte exact ; l'écran le montre dans un bloc à copier, sans le recalculer.
// La forme de `route` est proposée (PREP-T07-10.md §2.3).
vi.mock("../../i18n/context", async () => {
  const { label } = await import("../../../e2e/support/catalog");
  const { format } = await import("../../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t };
});

interface Route {
  proxy: "traefik" | "nginx" | "caddy" | "unknown";
  host: string;
  path: string;
  target: string;
  reason: "" | "port_unknown" | "unsafe";
  forms: { form: "file" | "labels" | "server" | "site"; text: string }[];
  notes: { key: string; args: Record<string, string> }[];
}

const fileText = "http:\n  routers:\n    wiki:\n      rule: \"Host(`wiki.example.org`)\"\n";
const labelsText = "labels:\n  - \"traefik.http.routers.wiki.rule=Host(`wiki.example.org`)\"\n";

function withRoute(route: Route | null): Address {
  const address = { id: "adr_1", host: "wiki.example.org", path: "/", kind: "checked", sso: false, noindex: false, basic_user: "", tone: "idle", verdict: null, route };
  return address as unknown as Address;
}

function render(route: Route | null): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <AddressesTab serviceID="svc_1" machineID="m_1" proposedAddress="" addresses={[withRoute(route)]} protection={{ sso: false, password: true }} />
    </MemoryRouter>,
  );
}

const traefik: Route = {
  proxy: "traefik", host: "wiki.example.org", path: "/", target: "wiki-app:8080", reason: "", notes: [],
  forms: [{ form: "file", text: fileText }, { form: "labels", text: labelsText }],
};

test("Traefik : les deux formes se montrent, chacune avec son bouton Copier", () => {
  const markup = render(traefik);
  expect(markup).toContain("Route à coller");
  expect(markup).toContain("traefik.http.routers.wiki.rule");
  expect(markup).toContain("routers:");
  expect(markup.match(/Copier/g)?.length).toBeGreaterThanOrEqual(2);
});

test("nginx : un bloc server et la note du certificat ; aucune forme de Traefik", () => {
  const markup = render({
    proxy: "nginx", host: "wiki.example.org", path: "/", target: "127.0.0.1:8080", reason: "",
    forms: [{ form: "server", text: "server {\n    listen 80;\n}\n" }],
    notes: [{ key: "address.route_note_loopback", args: { target: "127.0.0.1:8080" } }, { key: "address.route_note_certificate_nginx", args: {} }],
  });
  expect(markup).toContain("listen 80;");
  expect(markup).not.toContain("traefik.http");
  expect(markup).toContain("127.0.0.1:8080");
});

test("un proxy inconnu : la cible et le nom, aucun bloc à copier", () => {
  const markup = render({ proxy: "unknown", host: "wiki.example.org", path: "/", target: "127.0.0.1:8080", reason: "", forms: [], notes: [] });
  expect(markup).toContain("wiki.example.org");
  expect(markup).toContain("127.0.0.1:8080");
  expect(markup).not.toContain("Copier");
});

test("un port inconnu ou un nom refusé : la phrase, jamais un texte", () => {
  expect(render({ ...traefik, reason: "port_unknown", forms: [] })).not.toContain("Copier");
  expect(render({ ...traefik, reason: "unsafe", forms: [] })).not.toContain("Copier");
});

test("une adresse sans route n'en montre pas", () => {
  expect(render(null)).not.toContain("Route à coller");
});

// R-ADR-6, une règle un côté : l'écran ne compose aucun texte de route, il
// montre celui du serveur dans un composant de bloc à copier.
test("TestR_ADR_6_TheScreenNeverWritesARoute", () => {
  const tab = readFileSync(join(import.meta.dirname, "AddressesTab.tsx"), "utf8");
  const block = readFileSync(join(import.meta.dirname, "../../components/RouteToPaste.tsx"), "utf8");
  expect(tab).toContain("RouteToPaste");
  for (const source of [tab, block]) {
    for (const marker of ["traefik.http", "reverse_proxy", "proxy_pass", "loadBalancer", "Host(`"]) {
      expect(source, marker).not.toContain(marker);
    }
    expect(source).not.toMatch(/<(pre|code|textarea)\b/);
  }
  expect(block).toMatch(/TokenBox|CommandLine/);
});
