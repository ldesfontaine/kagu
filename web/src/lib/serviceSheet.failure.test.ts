import { describe, expect, it } from "vitest";

import type { FailureBandKind, ReleaseState, ServiceRelease } from "../api/directory";
import { failureBandOf } from "./serviceSheet";

function release(number: number, state: ReleaseState, reason = ""): ServiceRelease {
  return {
    number, label: "", shown_label: "", state, image_digests: null, judged_by: "none", reason, run_id: `run_${number}`, actor_kind: "operator", actor_name: "lucas",
    compose_sha256: "", snapshot: {}, requested_at: "2026-12-01T10:00:00Z", settled_at: null, reverts_number: null, pre_deploy_ran: false, revertible: false, revert_refusal: "deploy.release_failed", revert_data_refusal: "",
  };
}

function band(failure_band: FailureBandKind | null, releases: ServiceRelease[]) {
  return failureBandOf({ failure_band, releases });
}

// R-D2-11 : la sorte de bande vient du serveur (deploy.FailureBandOf) ;
// l'écran la lit en ton et en phrase, sur la dernière version, sans regarder
// l'état du service ni les autres versions.
describe("failureBandOf", () => {
  it("revenu à la version d'avant : la bande orange service.rolled_back, sur la version ratée", () => {
    const failed = release(2, "failed", "rolled_back_version");
    expect(band("rolled_back", [failed, release(1, "active")])).toEqual({ tone: "warn", key: "service.rolled_back", release: failed });
  });

  it("premier déploiement en échec : la bande rouge service.first_failed", () => {
    expect(band("first_failed", [release(1, "failed", "compose_failed")])?.key).toBe("service.first_failed");
  });

  it("le retour a échoué aussi : la bande dit la raison du run", () => {
    const failed = band("failed", [release(2, "failed", "rollback_failed"), release(1, "active")]);
    expect(failed?.tone).toBe("danger");
    expect(failed?.key).toBeNull();
  });

  it("le serveur ne rend pas de bande : pas de bande, quelles que soient les versions", () => {
    expect(band(null, [release(2, "failed", "compose_failed"), release(1, "active")])).toBeNull();
    expect(band(null, [])).toBeNull();
  });
});
