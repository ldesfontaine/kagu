import { expect, test } from "vitest";

import type { VerbRequest } from "../api/verbRequests";
import type { Translate } from "../i18n/context";
import { addServiceAddress, declarationLine, requestedBy, requestExpiry, requestKeepsHistory, requestPhrase } from "./verbRequests";

// Un faux catalogue : la clé et ses arguments, pour lire ce qui est demandé.
const t: Translate = (key, ...args) => [key, ...args].join(":");

const request: VerbRequest = {
  id: "r1",
  verb: "machine.delete",
  object: { id: "m1", name: "nas" },
  token_name: "agent",
  on_behalf_of: "alice",
  erases: false,
  body: {},
  fields: [],
  declaration: null,
  adds: null,
  created_at: "2026-10-31T12:00:00Z",
  expires_at: "2026-10-31T12:15:00Z",
};

test("a known verb is said with the name of its object, an unknown one by its identifier", () => {
  expect(requestPhrase(t, request)).toBe("verb_request.machine_delete:nas");
  expect(requestPhrase(t, { ...request, verb: "thing.remove" })).toBe("thing.remove : nas");
});

test("the base domain request says the value it sets, or that it removes it", () => {
  const setting: VerbRequest = { ...request, verb: "machine.base_domain.set", body: { base_domain: "apps.example.org" } };
  expect(requestPhrase(t, setting)).toBe("verb_request.machine_base_domain:apps.example.org:nas");
  expect(requestPhrase(t, { ...setting, body: { base_domain: "" } })).toBe("verb_request.machine_base_domain_clear:nas");
  expect(requestPhrase(t, { ...setting, body: {} })).toBe("verb_request.machine_base_domain_clear:nas");
});

test("a request that keeps the history is said as an archive; only a real true counts", () => {
  expect(requestKeepsHistory(request)).toBe(false);
  expect(requestKeepsHistory({ ...request, body: { keep_history: true } })).toBe(true);
  expect(requestKeepsHistory({ ...request, body: { keep_history: "oui" } })).toBe(false);
  expect(requestPhrase(t, { ...request, body: { keep_history: true } })).toBe("verb_request.machine_archive:nas");
});

test("the request names the token, and the person it calls for when it said so", () => {
  expect(requestedBy(t, request)).toBe("verb_request.by_for:agent:alice");
  expect(requestedBy(t, { ...request, on_behalf_of: "" })).toBe("verb_request.by:agent");
});

test("the expiry counts down, then says it is over", () => {
  const start = Date.parse("2026-10-31T12:00:00Z");
  expect(requestExpiry(t, request, start)).toBe("verb_request.expires_in:time.minutes:15");
  expect(requestExpiry(t, request, start + 14 * 60_000 + 30_000)).toBe("verb_request.expires_in:time.seconds:30");
  expect(requestExpiry(t, request, start + 15 * 60_000)).toBe("verb_request.expired_now");
});

test("a declaration is a creation without an object id, a change with one", () => {
  const declaring: VerbRequest = { ...request, verb: "service.declare", object: { id: "", name: "blog" } };
  expect(requestPhrase(t, declaring)).toBe("verb_request.service_create:blog");
  expect(requestPhrase(t, { ...declaring, object: { id: "svc_1", name: "blog" } })).toBe("verb_request.service_declare:blog");
});

test("a line of the diff says both sides, an empty one by its word", () => {
  expect(declarationLine(t, { field: "units[app].image", before: "ghost", after: "ghcr.io/x/debug" })).toBe(
    "verb_request.declaration_change:units[app].image:ghost:ghcr.io/x/debug",
  );
  expect(declarationLine(t, { field: "units[db]", before: "", after: "postgres:16" })).toBe(
    "verb_request.declaration_change:units[db]:verb_request.declaration_empty:postgres:16",
  );
});

test("a cut value says how many bytes are hidden", () => {
  expect(declarationLine(t, { field: "units[db].env", before: "", after: "abc", after_cut: 7 })).toBe(
    "verb_request.declaration_change:units[db].env:verb_request.declaration_empty:abc verb_request.value_cut:7",
  );
});

test("an address added to a service says the host and the path, the path defaulting to /", () => {
  const adding: VerbRequest = {
    ...request,
    verb: addServiceAddress,
    object: { id: "svc_1", name: "wiki" },
    body: { host: "x.autre-domaine.example.org", path: "/" },
  };
  expect(requestPhrase(t, adding)).toBe("verb_request.service_address_add:x.autre-domaine.example.org:/:wiki");
  expect(requestPhrase(t, { ...adding, body: { host: "x.autre-domaine.example.org" } })).toBe("verb_request.service_address_add:x.autre-domaine.example.org:/:wiki");
});

test("an unknown verb is said with each field of its body, labelled", () => {
  const restoring: VerbRequest = {
    ...request,
    verb: "restic.backup.restore",
    body: { snapshot: "abc", path: "/data" },
    fields: [
      { name: "snapshot", label: "Instantané", value: "abc" },
      { name: "path", label: "Chemin", value: "/data" },
    ],
  };
  expect(requestPhrase(t, restoring)).toBe("restic.backup.restore : nas (Instantané : abc, Chemin : /data)");
});
