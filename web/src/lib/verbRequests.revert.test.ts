import { expect, test } from "vitest";

import type { VerbRequest } from "../api/verbRequests";
import type { Translate } from "../i18n/context";
import { declarationWording, requestPhrase, showsDeclaration } from "./verbRequests";

// Une demande de retour (service.revert) arrive avec la différence entre la
// version active et la version visée, dans le même champ declaration que
// service.declare (R-D2-13). La carte l'ouvre dans la même confirmation,
// avec le diff, la dit par une phrase et par les mots d'un redéploiement.

const t: Translate = (key, ...args) => [key, ...args].join(":");

const revert: VerbRequest = {
  id: "r1",
  verb: "service.revert",
  object: { id: "svc_1", name: "nextcloud" },
  token_name: "agent",
  on_behalf_of: "",
  erases: false,
  body: { number: 1 },
  fields: [],
  adds: null, declaration: { redefines: [{ field: "units[app].image", before: "ghcr.io/x/cloud", after: "nextcloud" }], safe: [], files: [] },
  created_at: "2026-12-01T12:00:00Z",
  expires_at: "2026-12-01T12:15:00Z",
};

test("a revert request opens the confirmation with its difference, like a declaration", () => {
  expect(showsDeclaration(revert)).toBe(true);
  expect(showsDeclaration({ ...revert, verb: "service.declare" })).toBe(true);
  expect(showsDeclaration({ ...revert, verb: "machine.delete", declaration: null })).toBe(false);
});

test("a revert is confirmed by the words of a redeployment, not of a declaration", () => {
  expect(declarationWording(revert).question).toBe("verb_request.revert_question");
  expect(declarationWording({ ...revert, verb: "service.declare" }).question).toBe("verb_request.declaration_question");
});

test("a revert request is said by a phrase, not by its identifier", () => {
  expect(requestPhrase(t, revert)).toBe("verb_request.service_revert:nextcloud");
});
