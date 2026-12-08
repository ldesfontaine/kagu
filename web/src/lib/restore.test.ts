import { describe, expect, it } from "vitest";

import { restoreDestination, restoreSourcePath, restoreStamp, trialFindings } from "./restore";

describe("restoreStamp", () => {
  it("écrit AAAAMMJJ-HHMMSS, zéros compris", () => {
    expect(restoreStamp(new Date(2026, 8, 2, 4, 5, 6))).toBe("20260902-040506");
  });
});

describe("restoreDestination", () => {
  it("pose la copie à côté de l'original", () => {
    expect(restoreDestination("/srv/appli/config", "20260912-140000")).toBe("/srv/appli/config.restaure-20260912-140000");
  });
});

describe("restoreSourcePath", () => {
  it("un seul nom coché, sinon le dossier ouvert, jamais la racine ni plusieurs", () => {
    expect(restoreSourcePath("/srv/appli", ["config"])).toBe("/srv/appli/config");
    expect(restoreSourcePath("/srv/appli", [])).toBe("/srv/appli");
    expect(restoreSourcePath("/", [])).toBeNull();
    expect(restoreSourcePath("/srv", ["a", "b"])).toBeNull();
  });
});

describe("trialFindings", () => {
  it("reads one finding per part, in the order the source wrote them", () => {
    const lines = [
      { line: "path direct reachable" },
      { line: "trial folder files=2 bytes=44" },
      { line: "trial volume app_data bytes=4096" },
      { line: "trial database db-1 bytes=900 complete=yes" },
      { line: "trial database cache bytes=0 complete=no" },
      { line: "trial database mongo-1 bytes=12 complete=unchecked" },
    ];
    expect(trialFindings(lines)).toEqual([
      { kind: "folder", files: 2, bytes: 44 },
      { kind: "volume", name: "app_data", bytes: 4096 },
      { kind: "database", name: "db-1", bytes: 900, complete: "yes" },
      { kind: "database", name: "cache", bytes: 0, complete: "no" },
      { kind: "database", name: "mongo-1", bytes: 12, complete: "unchecked" },
    ]);
  });

  it("ignores a line outside its form: text from elsewhere is never read loosely", () => {
    const lines = [{ line: "trial database db-1 bytes=9 complete=maybe" }, { line: "trial folder files=x bytes=1" }, { line: "trial database a b bytes=1 complete=yes" }];
    expect(trialFindings(lines)).toEqual([]);
  });
});
