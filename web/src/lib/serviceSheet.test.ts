import { describe, expect, it } from "vitest";

import type { BackupSource } from "../api/backups";
import { addressFactOf, addressHost, backupSourceOf, backupWord, distinctVersions, memoryOf, serviceTabsOf } from "./serviceSheet";

const t = (key: string) => key;

describe("serviceTabsOf", () => {
  it("TestR_G_19_AnEmptyTabIsNotShown : sans conteneur, Vue seule", () => {
    expect(serviceTabsOf("svc_1", 0, 0, 0, 0, 0).map((tab) => tab.key)).toEqual(["directory.tab_view"]);
  });

  it("TestR_G_19_LogsAppearWithTheFirstContainer : Journaux dès qu'un conteneur existe", () => {
    expect(serviceTabsOf("svc_1", 1, 0, 0, 0, 0)).toEqual([
      { to: "/services/annuaire/svc_1", key: "directory.tab_view" },
      { to: "/services/annuaire/svc_1/journaux", key: "tab.logs" },
    ]);
  });
});

describe("serviceTabsOf : Adresses", () => {
  it("TestR_G_19_AddressesAppearWithTheFirstAddress : pas d'onglet sans adresse, l'onglet après Journaux avec une", () => {
    expect(serviceTabsOf("svc_1", 1, 0, 0, 0, 0).map((tab) => tab.key)).toEqual(["directory.tab_view", "tab.logs"]);
    expect(serviceTabsOf("svc_1", 1, 0, 1, 0, 0)).toEqual([
      { to: "/services/annuaire/svc_1", key: "directory.tab_view" },
      { to: "/services/annuaire/svc_1/journaux", key: "tab.logs" },
      { to: "/services/annuaire/svc_1/adresses", key: "address.tab" },
    ]);
    expect(serviceTabsOf("svc_1", 0, 0, 2, 0, 0).map((tab) => tab.key)).toEqual(["directory.tab_view", "address.tab"]);
  });
});

describe("serviceTabsOf : Variables", () => {
  it("TestR_G_19_VariablesAppearWithTheFirstVariable : pas d'onglet sans variable, l'onglet en dernier avec une", () => {
    expect(serviceTabsOf("svc_1", 1, 0, 0, 0, 0).map((tab) => tab.key)).toEqual(["directory.tab_view", "tab.logs"]);
    expect(serviceTabsOf("svc_1", 1, 0, 1, 2, 0).map((tab) => tab.to)).toEqual([
      "/services/annuaire/svc_1",
      "/services/annuaire/svc_1/journaux",
      "/services/annuaire/svc_1/adresses",
      "/services/annuaire/svc_1/variables",
    ]);
  });
});

describe("serviceTabsOf : Fichiers", () => {
  it("TestR_G_19_FilesAppearWithTheFirstFile : pas d'onglet sans fichier, l'onglet après Variables avec un", () => {
    expect(serviceTabsOf("svc_1", 0, 0, 0, 0, 0).map((tab) => tab.key)).toEqual(["directory.tab_view"]);
    expect(serviceTabsOf("svc_1", 0, 0, 0, 2, 1).map((tab) => tab.key)).toEqual(["directory.tab_view", "variables.tab", "files.tab"]);
    expect(serviceTabsOf("svc_1", 0, 0, 0, 0, 1).map((tab) => tab.to)).toEqual(["/services/annuaire/svc_1", "/services/annuaire/svc_1/fichiers"]);
  });
});

describe("addressFactOf", () => {
  const address = (host: string, path: string) => ({ id: "adr_1", host, path, kind: "checked" as const, sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "ok" as const, verdict: null, route: null });
  it("lit la première Adresse, le chemin seulement s'il n'est pas « / »", () => {
    expect(addressFactOf({ addresses: [address("wiki.example.org", "/")], public_url: "" })).toEqual({ value: "wiki.example.org", footKey: "address.object" });
    expect(addressFactOf({ addresses: [address("wiki.example.org", "/blog")], public_url: "https://old.example.org" }).value).toBe("wiki.example.org/blog");
  });
  it("sans Adresse, la public_url d'un service pas migré ; sans rien, « – »", () => {
    expect(addressFactOf({ addresses: [], public_url: "https://old.example.org/x" })).toEqual({ value: "old.example.org", footKey: "directory.field_public_url" });
    expect(addressFactOf({ addresses: [], public_url: "" })).toEqual({ value: "–", footKey: "directory.fact_address_none" });
  });
});

describe("addressHost", () => {
  it("garde l'hôte, sans schéma ni chemin", () => {
    expect(addressHost("https://wiki.example.org/accueil")).toBe("wiki.example.org");
  });

  it("rend telle quelle une adresse qui n'en est pas une", () => {
    expect(addressHost("pas une adresse")).toBe("pas une adresse");
  });
});

describe("distinctVersions", () => {
  it("retire les vides et les doublons, dans l'ordre déclaré", () => {
    expect(distinctVersions([{ version: "1.2" }, { version: "" }, { version: " 1.2 " }, { version: "16" }])).toEqual(["1.2", "16"]);
  });
});

describe("memoryOf", () => {
  const sample = (used: number) => ({ current: { sampled_at: "", cpu_percent: 0, mem_used: used, mem_limit: 0 } });

  it("additionne les mesures fraîches et ignore les conteneurs sans mesure", () => {
    expect(memoryOf([sample(100), { current: null }, sample(50)])).toEqual({ used: 150, measured: 2 });
  });

  it("ne mesure rien sans mesure", () => {
    expect(memoryOf([{ current: null }])).toEqual({ used: 0, measured: 0 });
  });
});

describe("backup fact", () => {
  const source = (kind: BackupSource["kind"], serviceID: string | null, state: "ok" | "failed"): BackupSource =>
    ({ kind, service_id: serviceID, observed_unknown: false, protections: [{ state }] }) as unknown as BackupSource;

  it("ne prend que la source de service portant cet identifiant", () => {
    const sources = [source("vm", "svc_1", "ok"), source("service", "svc_2", "ok"), source("service", "svc_1", "failed")];
    expect(backupSourceOf(sources, "svc_1")).toBe(sources[2]);
  });

  it("sans source, le service n'est pas sauvegardé : le mot du serveur, pas un « jamais » inventé", () => {
    expect(backupWord(t, undefined)).toBe("backup.status_none");
  });

  it("un échec se dit (état jugé par sourceStatus)", () => {
    expect(backupWord(t, source("service", "svc_1", "failed"))).toBe("backup.status_failed");
  });
});
