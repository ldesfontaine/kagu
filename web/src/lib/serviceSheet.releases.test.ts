import { describe, expect, it } from "vitest";

import { serviceTabsOf } from "./serviceSheet";

const paths = (tabs: { to: string }[]) => tabs.map((tab) => tab.to);

describe("serviceTabsOf, onglet Versions (QA-35)", () => {
  it("TestR_G_19_NoVersionsTabBeforeTheFirstRelease : pas d'onglet Versions avant la première version", () => {
    expect(paths(serviceTabsOf("svc_1", 1, 0, 0, 0, 0))).toEqual(["/services/annuaire/svc_1", "/services/annuaire/svc_1/journaux"]);
  });

  it("TestR_G_19_VersionsComeAfterView : Vue, Versions, Journaux, dans l'ordre de 06 §4.6", () => {
    expect(paths(serviceTabsOf("svc_1", 1, 1, 0, 0, 0))).toEqual([
      "/services/annuaire/svc_1",
      "/services/annuaire/svc_1/versions",
      "/services/annuaire/svc_1/journaux",
    ]);
  });

  it("TestR_G_19_VersionsWithoutContainer : une version sans conteneur montre Versions sans Journaux", () => {
    expect(paths(serviceTabsOf("svc_1", 0, 3, 0, 0, 0))).toEqual(["/services/annuaire/svc_1", "/services/annuaire/svc_1/versions"]);
  });

  it("chaque onglet a sa clé de catalogue, distincte", () => {
    const keys = serviceTabsOf("svc_1", 1, 1, 0, 0, 0).map((tab) => tab.key);
    expect(new Set(keys).size).toBe(3);
  });
});
