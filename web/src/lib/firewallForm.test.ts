import { expect, test } from "vitest";

import { isHTTPSAddress } from "./firewallForm";

test("l'adresse de l'API est en https et nomme un hôte", () => {
  expect(isHTTPSAddress("https://192.0.2.1")).toBe(true);
  expect(isHTTPSAddress("  https://fw.lan:8443 ")).toBe(true);
  expect(isHTTPSAddress("http://fw.lan")).toBe(false);
  expect(isHTTPSAddress("https://")).toBe(false);
  expect(isHTTPSAddress("")).toBe(false);
});
