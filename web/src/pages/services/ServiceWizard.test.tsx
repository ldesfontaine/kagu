import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { expect, test, vi } from "vitest";

import type { ApiError } from "../../api/client";
import { ServiceWizard } from "./ServiceWizard";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string) => key,
}));

const empty = { data: null, error: null, reload: () => {} };

vi.mock("../../api/directory", () => ({
  saveDeclaredService: () => Promise.resolve(),
  useDeclaredService: () => empty,
  useProposal: () => empty,
  useAddressProposal: () => empty,
  // Rien à choisir parmi les conteneurs : l'assistant s'ouvre tout de suite.
  useGaps: () => ({ data: { undeclared: [] }, error: null, reload: () => {} }),
  useProjects: () => ({ data: { projects: [], main_environment_name: "" }, error: null, reload: () => {} }),
}));

vi.mock("../../api/machines", () => ({
  useMachines: () => ({ data: { machines: [{ id: "m1", name: "vps-1", kind: "vm" }] }, error: null, reload: () => {} }),
}));

// Le refus que l'écriture vient de recevoir.
const refusal = vi.hoisted(() => ({ code: "" }));
vi.mock("../../hooks/useAction", async () => {
  const { ApiError: Refusal } = await import("../../api/client");
  return { useAction: () => ({ run: () => {}, busy: false, error: new Refusal(422, refusal.code) }) };
});

// La question ouverte suit le refus (sendAsking, testé à part) : la doublure
// l'ouvre quand l'écriture vient d'être refusée faute d'accord.
vi.mock("../../hooks/useLocalRegistryQuestions", () => ({
  useLocalRegistryQuestions: () => ({
    current: refusal.code === "directory.registry_local" ? { key: 1, name: "", body: {} } : null,
    clear: () => {},
    send: () => Promise.resolve(),
    confirm: () => {},
    cancel: () => {},
  }),
}));

// Le récapitulatif ne s'atteint pas au rendu statique : la doublure rend
// l'erreur de l'écriture finale et ce qui la suit.
vi.mock("../../components/Wizard", () => ({
  Wizard: ({ error, errorAside }: { error: ApiError | null; errorAside?: ReactNode }) => (
    <div>
      <p data-testid="failure">{error?.code}</p>
      {errorAside}
    </div>
  ),
}));

function render(code: string): string {
  refusal.code = code;
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/services/annuaire/nouveau"]}>
      <Routes>
        <Route path="/services/annuaire/nouveau" element={<ServiceWizard />} />
      </Routes>
    </MemoryRouter>,
  );
}

// R-D1-16 : une image d'un registre local, refusée faute d'accord, ouvre la
// question avec « Confirmer » et « Annuler », pas un refus seul.
test("le refus du registre local pose la question", () => {
  const markup = render("directory.registry_local");
  expect(markup).toContain("directory.registry_local_question");
  expect(markup).toContain("confirm.yes");
  expect(markup).toContain("confirm.cancel");
});

test("un autre refus reste une note", () => {
  const markup = render("directory.name_taken");
  expect(markup).toContain("directory.name_taken");
  expect(markup).not.toContain("directory.registry_local_question");
});
