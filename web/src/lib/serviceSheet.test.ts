import { describe, expect, it } from "vitest";

import type { BackupSource } from "../api/backups";
import { addressHost, backupSourceOf, backupWord, distinctVersions, memoryOf, serviceTabsOf } from "./serviceSheet";

const t = (key: string) => key;

describe("serviceTabsOf", () => {
  it("TestR_G_19_AnEmptyTabIsNotShown : sans conteneur, Vue seule", () => {
    expect(serviceTabsOf("svc_1", 0).map((tab) => tab.key)).toEqual(["directory.tab_view"]);
  });

  it("TestR_G_19_LogsAppearWithTheFirstContainer : Journaux dès qu'un conteneur existe", () => {
    expect(serviceTabsOf("svc_1", 1)).toEqual([
      { to: "/services/annuaire/svc_1", key: "directory.tab_view" },
      { to: "/services/annuaire/svc_1/journaux", key: "tab.logs" },
    ]);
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
