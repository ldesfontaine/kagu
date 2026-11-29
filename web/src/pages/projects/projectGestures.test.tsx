import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { label } from "../../../e2e/support/catalog";
import type { Project } from "../../api/directory";
import { useProjectGestures } from "./projectGestures";

// Le texte vient du catalogue français, tel que l'opérateur le lit.
vi.mock("../../i18n/context", () => ({
  useT: () => (key: string) => label(key),
}));

const project: Project = {
  id: "prj_1",
  name: "blog",
  title: "Blog",
  service_ids: [],
  environments: [],
  publication: null,
  created_at: "",
  updated_at: "",
};

function Probe() {
  const { actions } = useProjectGestures(project);
  return <ul>{actions.map((action) => <li key={action.label} data-danger={action.danger === true}>{action.label}</li>)}</ul>;
}

// R-OBJ-11 : le geste qui retire un projet se dit « Retirer » (05 : « Supprimer »
// est réservé à ce qui ne laisse rien derrière), dans le menu de la tuile, de
// la page du projet et de la fiche de son service.
test("R-OBJ-11 : le menu d'un projet dit Retirer, pas Supprimer", () => {
  const html = renderToStaticMarkup(<Probe />);
  expect(html).toContain('<li data-danger="true">Retirer</li>');
  expect(html).not.toContain("Supprimer");
});
