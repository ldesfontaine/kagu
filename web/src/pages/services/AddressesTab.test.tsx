import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { Address, AddressLine } from "../../api/directory";
import { AddressesTab } from "./AddressesTab";

// Les phrases du verdict se lisent dans le catalogue français du serveur : c'est
// le texte que l'opérateur lit qui est jugé, pas les clés.
vi.mock("../../i18n/context", async () => {
  const { label } = await import("../../../e2e/support/catalog");
  const { format } = await import("../../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t };
});

const good: AddressLine = { tone: "ok", reason: "", todo: null };
const idle: AddressLine = { tone: "idle", reason: "", todo: null };

// Le ton de l'adresse vient du serveur : le banc le donne, l'écran ne le déduit pas.
function address(verdict: Address["verdict"], tone: Address["tone"] = "ok"): Address {
  return { id: "adr_1", host: "wiki.example.org", path: "/", kind: "checked", tone, verdict };
}

function render(addresses: Address[]): string {
  return renderToStaticMarkup(<AddressesTab serviceID="svc_1" addresses={addresses} />);
}

test("un service sans adresse le dit, sans bouton Vérifier", () => {
  const markup = render([]);
  expect(markup).toContain("Ce service n&#x27;a pas d&#x27;adresse.");
  expect(markup).not.toContain("Vérifier");
});

test("un nom qui ne résout pas donne la phrase de l'enregistrement A, les autres lignes pas essayées", () => {
  const markup = render([
    address({
      checked_at: "2026-11-30T12:00:00Z",
      name: { tone: "danger", reason: "unresolved", todo: { key: "address.todo_a_record", args: { host: "wiki.example.org", ip: "203.0.113.7" } } },
      certificate: { ...idle, not_after: null },
      answer: { ...idle, code: null, received: "" },
    }, "danger"),
  ]);
  expect(markup).toContain("enregistrement A : wiki.example.org vers 203.0.113.7.");
  expect(markup).toContain("Pas essayé : la ligne Nom est rouge.");
  expect(markup).toContain("Vérifier");
});

test("un nom ailleurs est orange, jamais rouge, et une adresse bonne n'a pas de phrase", () => {
  const elsewhere = render([
    address({
      checked_at: "2026-11-30T12:00:00Z",
      name: { tone: "warn", reason: "elsewhere", todo: { key: "address.todo_elsewhere", args: { host: "wiki.example.org", ip: "198.51.100.4" } } },
      certificate: { ...good, not_after: null },
      answer: { ...good, code: 200, received: "" },
    }),
  ]);
  expect(elsewhere).toContain("note-warn");
  expect(elsewhere).not.toContain("note-danger");
  expect(elsewhere).toContain("198.51.100.4");

  const fine = render([
    address({ checked_at: "2026-11-30T12:00:00Z", name: good, certificate: { ...good, not_after: null }, answer: { ...good, code: 200, received: "" } }),
  ]);
  expect(fine).not.toContain("note-");
});

test("le texte reçu du service s'affiche en texte brut, jamais en balise", () => {
  const markup = render([
    address({
      checked_at: "2026-11-30T12:00:00Z",
      name: good,
      certificate: { ...good, not_after: null },
      answer: { tone: "danger", reason: "status", todo: { key: "address.todo_answer_status", args: { host: "wiki.example.org", code: "502" } }, code: 502, received: "<script>x</script>" },
    }),
  ]);
  expect(markup).not.toContain("<script>");
  expect(markup).toContain("&lt;script&gt;");
  expect(markup).toContain("wiki.example.org répond 502");
});

test("l'onglet offre d'ajouter une adresse, même sans adresse, et de retirer chacune", () => {
  const empty = render([]);
  expect(empty).toContain("Ajouter une adresse");
  expect(empty).toContain("xn--");
  const filled = render([address(null, "idle")]);
  expect(filled).toContain("Retirer");
});
