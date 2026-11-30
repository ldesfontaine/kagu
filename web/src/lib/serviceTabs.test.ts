import { describe, expect, test } from "vitest";

import { isServiceTab, serviceTabPath, serviceTabsOf } from "./serviceTabs";

describe("G-19", () => {
  test("TestR_G_19_LogsTabWaitsForAContainer : sans conteneur, Vue seule ; dès le premier, Journaux suit", () => {
    expect(serviceTabsOf(0).map((tab) => tab.slug)).toEqual([""]);
    expect(serviceTabsOf(1).map((tab) => tab.slug)).toEqual(["", "journaux"]);
    expect(serviceTabsOf(3).map((tab) => tab.label)).toEqual(["tab.view", "tab.logs"]);
  });
});

test("un segment inconnu n'est pas un onglet ; Journaux reste une adresse connue", () => {
  expect(isServiceTab("")).toBe(true);
  expect(isServiceTab("journaux")).toBe(true);
  expect(isServiceTab("versions")).toBe(false);
  expect(isServiceTab("modifier")).toBe(false);
});

test("le chemin d'un onglet part de celui de la fiche", () => {
  expect(serviceTabPath("svc_1", "")).toBe("/services/annuaire/svc_1");
  expect(serviceTabPath("svc_1", "journaux")).toBe("/services/annuaire/svc_1/journaux");
});
