import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { Gesture } from "../../api/gestures";
import { gesturesFiltered, levelsOf, objectsOf } from "../../lib/agentsPage";
import { GesturesBlock } from "./GesturesBlock";

vi.mock("../../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
}));

function gesture(over: Partial<Gesture>): Gesture {
  return { id: "x", label: "Un geste", object: "service", level: 1, token: true, verb: "", route: null, right: "", reason: "", reason_text: "", ...over };
}

const gestures: Gesture[] = [
  gesture({ id: "start-service", label: "Relancer un service", level: 1, verb: "start-service" }),
  gesture({ id: "remove-service", label: "Retirer un service", level: 2, verb: "remove-service" }),
  gesture({ id: "read-machine", label: "Lire une machine", object: "machine", level: 0, route: { method: "GET", path: "/api/machines/{id}" } }),
  gesture({ id: "open-terminal", label: "Terminal sur la machine", object: "machine", level: 4, token: false, reason: "r", reason_text: "Vaut root sur la machine" }),
];

// R-G2-5 : la table vient du serveur ; les niveaux et les objets du filtre sont ceux de la réponse.
test("les filtres offrent les niveaux et les objets que le serveur rend, rien d'autre", () => {
  expect(levelsOf(gestures)).toEqual([0, 1, 2, 4]);
  expect(objectsOf(gestures)).toEqual(["machine", "service"]);
});

test("le filtre garde le niveau et l'objet choisis", () => {
  expect(gesturesFiltered(gestures, { level: null, object: null })).toHaveLength(4);
  expect(gesturesFiltered(gestures, { level: 2, object: null }).map((one) => one.id)).toEqual(["remove-service"]);
  expect(gesturesFiltered(gestures, { level: null, object: "machine" }).map((one) => one.id)).toEqual(["read-machine", "open-terminal"]);
  expect(gesturesFiltered(gestures, { level: 4, object: "service" })).toEqual([]);
});

test("chaque geste dit comment : son verbe, sa route, ou pourquoi il est fermé", () => {
  const markup = renderToStaticMarkup(<GesturesBlock gestures={gestures} />);
  expect(markup).toContain("Relancer un service");
  expect(markup).toContain("start-service");
  expect(markup).toContain("GET /api/machines/{id}");
  expect(markup).toContain("Vaut root sur la machine");
  expect(markup).toContain("agents.level_4");
});
