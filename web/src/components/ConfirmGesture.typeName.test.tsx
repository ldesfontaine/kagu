import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { ConfirmGesture } from "./ConfirmGesture";

// Le mode « typeName » de la brique B-4 (D1 « Écrans ») : la
// fenêtre montre le plan (children) puis fait taper le nom ; le geste ne
// part pas tant que le nom tapé n'est pas exactement celui de l'objet.

// Sans serveur, la traduction rend la clé, et ses arguments entre parenthèses.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ t: (key: string) => key, language: "fr" }),
}));

function renderPurge(): string {
  return renderToStaticMarkup(
    <ConfirmGesture
      confirm={{ mode: "typeName", name: "nextcloud" }}
      title="titre"
      question="question"
      confirmLabel="Purger"
      perform={() => Promise.resolve()}
      onDone={() => undefined}
      onClose={() => undefined}
    >
      <p>le plan de la purge</p>
    </ConfirmGesture>,
  );
}

// Le bouton qui lance le geste, repéré par son libellé.
function confirmButton(markup: string): string {
  const button = [...markup.matchAll(/<button[^>]*>.*?<\/button>/g)].map((match) => match[0]).find((tag) => tag.includes("Purger"));
  if (button === undefined) {
    throw new Error(`no confirm button in ${markup}`);
  }
  return button;
}

test("TestR_VIE_6 : en typeName, la fenêtre montre le plan puis demande le nom", () => {
  const markup = renderPurge();
  expect(markup).toContain("le plan de la purge");
  expect(markup).toMatch(/<input[^>]*type="text"/);
  expect(markup.indexOf("le plan de la purge")).toBeLessThan(markup.search(/<input/));
});

test("TestR_VIE_6 : rien de tapé, « Purger » reste grisé", () => {
  expect(confirmButton(renderPurge())).toMatch(/disabled=""/);
});
