import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { Machine, MachinesResponse } from "../../api/machines";
import { RoutedMachine } from "./RoutedMachine";

let list: MachinesResponse | null = null;
const redirects: { to: string; replace?: boolean }[] = [];

vi.mock("react-router", () => ({
  useParams: () => ({ id: "m1" }),
  Navigate: (props: { to: string; replace?: boolean }) => {
    redirects.push(props);
    return null;
  },
}));

vi.mock("../../api/machines", () => ({
  useMachines: () => ({ data: list, error: null, reload: () => undefined }),
}));

beforeEach(() => {
  list = null;
  redirects.length = 0;
});

const machine = { id: "m1", name: "web-1" } as Machine;
const response = { machines: [machine] } as MachinesResponse;

function render(children = vi.fn((found: Machine) => <p>{found.name}</p>)) {
  const markup = renderToStaticMarkup(<RoutedMachine>{children}</RoutedMachine>);
  return { markup, children };
}

test("liste pas encore lue : rien n'est rendu, ni la fenêtre ni le retour", () => {
  const { markup, children } = render();
  expect(markup).toBe("");
  expect(children).not.toHaveBeenCalled();
  expect(redirects).toEqual([]);
});

test("machine trouvée : la fenêtre reçoit la machine et la liste lue", () => {
  list = response;
  const { markup, children } = render();
  expect(markup).toBe("<p>web-1</p>");
  expect(children).toHaveBeenCalledWith(machine, response);
  expect(redirects).toEqual([]);
});

test("liste lue sans la machine : retour à /machines en remplaçant l'entrée", () => {
  list = { machines: [{ id: "autre", name: "db-1" } as Machine] } as MachinesResponse;
  const { children } = render();
  expect(children).not.toHaveBeenCalled();
  expect(redirects).toEqual([{ to: "/machines", replace: true }]);
});
