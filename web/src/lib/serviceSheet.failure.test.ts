import { describe, expect, it } from "vitest";

import type { ReleaseState, ServiceRelease } from "../api/directory";
import { failureBandOf } from "./serviceSheet";

function release(number: number, state: ReleaseState, reason = ""): ServiceRelease {
  return {
    number, state, image_digests: null, judged_by: "none", reason, run_id: `run_${number}`, actor_kind: "operator", actor_name: "lucas",
    compose_sha256: "", snapshot: {}, requested_at: "2026-12-01T10:00:00Z", settled_at: null,
  };
}

// R-D2-11 : la bande d'un déploiement raté se lit dans l'état du service et
// la dernière version, que le serveur rend ; rien ne se recalcule.
describe("failureBandOf", () => {
  it("revenu à la version d'avant : la bande orange service.rolled_back, sur la version ratée", () => {
    const failed = release(2, "failed", "rolled_back_version");
    expect(failureBandOf("rolled_back", [failed, release(1, "active")])).toEqual({ tone: "warn", key: "service.rolled_back", release: failed });
  });

  it("premier déploiement en échec : la bande rouge service.first_failed", () => {
    expect(failureBandOf("failed", [release(1, "failed", "compose_failed")])?.key).toBe("service.first_failed");
  });

  it("le retour a échoué aussi : la bande dit la raison du run", () => {
    const band = failureBandOf("failed", [release(2, "failed", "rollback_failed"), release(1, "active")]);
    expect(band?.tone).toBe("danger");
    expect(band?.key).toBeNull();
  });

  it("rien n'a raté : pas de bande", () => {
    expect(failureBandOf("running", [release(2, "active"), release(1, "superseded")])).toBeNull();
    expect(failureBandOf("failed", [release(1, "refused", "disk_full")])).toBeNull();
    expect(failureBandOf("running", [release(2, "failed", "compose_failed"), release(1, "active")])).toBeNull();
    expect(failureBandOf("failed", [])).toBeNull();
  });
});
