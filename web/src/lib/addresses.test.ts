import { expect, test } from "vitest";

import { drawnTone, todoArguments } from "./addresses";

test("les arguments d'une phrase suivent l'ordre du catalogue, quel que soit l'ordre du serveur", () => {
  expect(todoArguments({ key: "k", args: { ip: "203.0.113.7", host: "wiki.example.org" } })).toEqual(["wiki.example.org", "203.0.113.7"]);
  expect(todoArguments({ key: "k", args: { code: "502", host: "wiki.example.org" } })).toEqual(["wiki.example.org", "502"]);
});

test("un ton pas essayé se dessine neutre, jamais bon ; les autres tels que le serveur les rend", () => {
  expect(drawnTone("idle")).toBe("neutral");
  expect(drawnTone("ok")).toBe("ok");
  expect(drawnTone("warn")).toBe("warn");
  expect(drawnTone("danger")).toBe("danger");
});
