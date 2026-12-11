import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { Finding } from "../api/containers";
import { ExposureFindings } from "./ExposureFindings";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

const warn: Finding = { kind: "privileged", level: "warn" };
const info: Finding = { kind: "port_public", level: "info", port: 8080, protocol: "tcp" };

test("un constat warn se dit en note, un info en texte secondaire", () => {
  const markup = renderToStaticMarkup(<ExposureFindings findings={[warn, info]} />);
  expect(markup).toContain("note");
  expect(markup).toContain("network.exposure_privileged");
  expect(markup).toContain('<span class="secondary">network.exposure_port_public(8080/tcp)</span>');
});

test("la liste vide dit « aucun constat » seulement si la propriété le demande", () => {
  expect(renderToStaticMarkup(<ExposureFindings findings={[]} showNone />)).toContain("network.exposure_none");
  expect(renderToStaticMarkup(<ExposureFindings findings={[]} />)).toBe("");
});

test("« aucun constat » ne s'ajoute pas à des constats", () => {
  expect(renderToStaticMarkup(<ExposureFindings findings={[info]} showNone />)).not.toContain("network.exposure_none");
});
