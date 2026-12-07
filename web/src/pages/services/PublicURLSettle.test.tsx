import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { PublicURLSettle } from "./PublicURLSettle";

// Les phrases se lisent dans le catalogue français du serveur : c'est le texte
// que l'opérateur lit qui est jugé.
vi.mock("../../i18n/context", async () => {
  const { label } = await import("../../../e2e/support/catalog");
  const { format } = await import("../../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t };
});

test("rien à régler : aucun bloc, aucun bouton", () => {
  expect(renderToStaticMarkup(<PublicURLSettle serviceID="svc_1" publicURL="" settlement="" />)).toBe("");
});

test("une adresse qui se lit se reprend, une autre s'efface : le geste est nommé par le serveur", () => {
  const take = renderToStaticMarkup(<PublicURLSettle serviceID="svc_1" publicURL="https://wiki.example.org/docs" settlement="take" />);
  expect(take).toContain("https://wiki.example.org/docs");
  expect(take).toContain("Reprendre en adresse");
  const clear = renderToStaticMarkup(<PublicURLSettle serviceID="svc_1" publicURL="https://café.example.org" settlement="clear" />);
  expect(clear).toContain("Effacer l&#x27;ancienne adresse");
  expect(clear).not.toContain("Reprendre en adresse");
});
