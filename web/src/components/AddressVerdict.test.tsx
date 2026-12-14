/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { Address } from "../api/directory";
import { AddressesTab } from "../pages/services/AddressesTab";
import { AddressVerdict } from "./AddressVerdict";

// R-D5-11 : le verdict d'une adresse se lit dans la réponse du serveur ; l'écran
// ne passe jamais par l'inspecteur de certificat (POST /api/certificate/inspect,
// droit au réseau privé ouvert). Les espions voient le hook et l'appel réseau.
const inspector = vi.hoisted(() => ({ hook: vi.fn(), request: vi.fn() }));
vi.mock("../hooks/useCertificateInspector", () => ({ useCertificateInspector: inspector.hook }));
vi.mock("../api/certificate", () => ({ inspectCertificate: inspector.request }));
vi.mock("../i18n/context", async () => {
  const { label } = await import("../../e2e/support/catalog");
  const { format } = await import("../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t };
});

const fetched = vi.fn();
vi.stubGlobal("fetch", fetched);

const good = { tone: "ok", reason: "", todo: null } as const;
const address: Address = {
  id: "adr_1", host: "wiki.example.org", path: "/", kind: "checked", sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "ok",
  route: null,
  verdict: { checked_at: "2026-11-30T12:00:00Z", name: good, certificate: { ...good, not_after: "2027-03-01T00:00:00Z" }, answer: { ...good, code: 200, received: "" } },
};

test("AddressVerdict et AddressesTab n'appellent jamais l'inspecteur de certificat", () => {
  const verdict = renderToStaticMarkup(<AddressVerdict address={address} />);
  const tab = renderToStaticMarkup(<MemoryRouter><AddressesTab serviceID="svc_1" machineID="m_1" proposedAddress="" addresses={[address]} protection={{ sso: false, password: true }} /></MemoryRouter>);

  expect(verdict).toContain("wiki.example.org");
  expect(tab).toContain("wiki.example.org");
  expect(inspector.hook).not.toHaveBeenCalled();
  expect(inspector.request).not.toHaveBeenCalled();
  expect(fetched).not.toHaveBeenCalled();
});

test("les sources de l'écran du verdict ne nomment ni l'inspecteur ni sa route", () => {
  for (const file of ["components/AddressVerdict.tsx", "pages/services/AddressesTab.tsx"]) {
    // Le code seul : un commentaire peut dire pourquoi on ne l'appelle pas.
    const source = readFileSync(join(import.meta.dirname, "..", file), "utf8").replace(/^\s*\/\/.*$/gm, "");
    expect(source, file).not.toMatch(/useCertificateInspector|inspectCertificate|certificate\/inspect|CertificateInspector/);
  }
});

test("un contrôle bon n'a pas de phrase, un contrôle à faire dit la sienne, un contrôle pas essayé le dit", () => {
  const todo: Address = {
    ...address, tone: "warn",
    route: null,
    verdict: {
      ...address.verdict!, name: { tone: "warn", reason: "elsewhere", todo: { key: "address.todo_elsewhere", args: { host: "wiki.example.org", ip: "198.51.100.4" } } },
    },
  };
  expect(renderToStaticMarkup(<AddressVerdict address={address} />)).not.toContain("note-");
  expect(renderToStaticMarkup(<AddressVerdict address={todo} />)).toContain("198.51.100.4");
  const idle: Address = { ...address, tone: "danger", verdict: { ...address.verdict!, name: { tone: "danger", reason: "unresolved", todo: null }, certificate: { tone: "idle", reason: "", todo: null, not_after: null } } };
  expect(renderToStaticMarkup(<AddressVerdict address={idle} />)).toContain("Pas essayé : la ligne Nom est rouge.");
});
