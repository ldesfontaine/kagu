import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { IncidentFields } from "./IncidentFields";

vi.mock("../../i18n/context", () => ({ useT: () => (key: string) => key }));
// Le sélecteur lit les listes du serveur : ici il ne montre que le nom d'une cible inconnue.
vi.mock("../../components/ObjectPicker", () => ({
  ObjectPicker: ({ value, nameOf }: { value: { kind: "probe"; id: string }[]; nameOf: (choice: { kind: "probe"; id: string }) => string }) => (
    <ul>{value.map((choice) => <li key={choice.id}>{nameOf(choice)}</li>)}</ul>
  ),
}));

const values = { title: "Coupure", targets: [{ kind: "probe" as const, id: "prb_1" }], startsAt: "2026-11-29T10:00", endsAt: "2026-11-29T12:00" };
const change = () => undefined;

test("à la création, les identifiants, les aides et le focus de la saisie", () => {
  const markup = renderToStaticMarkup(
    <IncidentFields values={values} change={change} idPrefix="incident" maintenance titleTip="incident.title_tip" windowHelp="incident.window_help" autoFocus nameOf={() => "component.missing"} />,
  );
  for (const id of ["incident-title", "incident-starts", "incident-ends"]) {
    expect(markup).toContain(`id="${id}"`);
    expect(markup).toContain(`for="${id}"`);
  }
  expect(markup).toContain("incident.title_tip");
  expect(markup).toContain("incident.window_help");
  expect(markup).toContain('autoComplete="off"');
  expect(markup).toContain("component.missing");
});

test("à la correction, d'autres identifiants, ni aide de saisie ni focus", () => {
  const markup = renderToStaticMarkup(<IncidentFields values={values} change={change} idPrefix="edit" maintenance nameOf={() => "Sonde web"} />);
  for (const id of ["edit-title", "edit-starts", "edit-ends"]) {
    expect(markup).toContain(`id="${id}"`);
  }
  expect(markup).not.toContain("incident-title");
  expect(markup).not.toContain("title_tip");
  expect(markup).not.toContain("window_help");
  expect(markup).not.toContain("autoComplete");
  expect(markup).toContain("Sonde web");
});

test("la fenêtre n'apparaît qu'en maintenance", () => {
  const markup = renderToStaticMarkup(<IncidentFields values={values} change={change} idPrefix="edit" maintenance={false} nameOf={() => "x"} />);
  expect(markup).toContain('id="edit-title"');
  expect(markup).not.toContain("edit-starts");
  expect(markup).not.toContain("edit-ends");
});

test("les champs propres à la création gardent leur place entre les nôtres", () => {
  const markup = renderToStaticMarkup(
    <IncidentFields values={values} change={change} idPrefix="incident" maintenance afterTitle={<i>APRES_TITRE</i>} afterWindow={<i>APRES_FENETRE</i>} nameOf={() => "x"} />,
  );
  const order = ["incident-title", "APRES_TITRE", "incident-starts", "APRES_FENETRE", "<ul>"].map((part) => markup.indexOf(part));
  expect(order.every((position) => position >= 0)).toBe(true);
  expect([...order].sort((a, b) => a - b)).toEqual(order);
});
