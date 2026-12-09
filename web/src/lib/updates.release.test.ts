import { expect, test } from "vitest";

import type { ReleaseState, ServiceRelease } from "../api/directory";
import { failedUpdate, upgradeBlocker } from "./updates";

// R-D2-8, un seul historique écrit. « Passer à » et la note de la dernière
// montée lisent la version (service_releases), plus service_updates.

function release(state: ReleaseState, reason = ""): ServiceRelease {
  return {
    number: 2, label: "29.0.4", shown_label: "29.0.4", state, reason, image_digests: null, judged_by: "none", run_id: null, actor_kind: "operator", actor_name: "lucas",
    compose_sha256: "", snapshot: {}, requested_at: "2026-09-22T12:00:00Z", settled_at: null, reverts_number: null, pre_deploy_ran: false, revertible: false, revert_refusal: "", revert_data_refusal: "",
  };
}

test("R-D2-8 : « Passer à » reste grisé tant que la dernière version est jugée", () => {
  expect(upgradeBlocker({ rollback_capable: true, latest_release: release("pending") })).toBe("update.upgrade_judging");
});

test("R-D2-8 : une version close ne grise rien ; sans filet, la raison reste", () => {
  expect(upgradeBlocker({ rollback_capable: true, latest_release: null })).toBeNull();
  expect(upgradeBlocker({ rollback_capable: true, latest_release: release("active") })).toBeNull();
  expect(upgradeBlocker({ rollback_capable: true, latest_release: release("failed", "rolled_back_version") })).toBeNull();
  expect(upgradeBlocker({ rollback_capable: false, latest_release: null })).toBe("update.upgrade_rollback_unavailable");
});

test("R-D2-8 : une version revenue se dit « à surveiller », lue de la version", () => {
  expect(failedUpdate(release("failed", "rolled_back_version"))).toEqual({ tone: "warn", key: "update.failed_rolled_back" });
});

test("R-D2-8 : un retour raté, un refus, une version qui tient", () => {
  expect(failedUpdate(release("failed", "rollback_failed"))).toEqual({ tone: "danger", key: "update.failed_return" });
  expect(failedUpdate(release("refused", "docker_denied"))).toEqual({ tone: "warn", key: "update.failed_refused" });
  expect(failedUpdate(release("active"))).toBeNull();
  expect(failedUpdate(release("superseded"))).toBeNull();
  expect(failedUpdate(release("pending"))).toBeNull();
  // En échec sans que la machine revienne (Compose, coupée) : la fiche le dit,
  // pas la note d'une montée.
  expect(failedUpdate(release("failed", "compose_failed"))).toBeNull();
  expect(failedUpdate(release("failed", "timeout"))).toBeNull();
  expect(failedUpdate(null)).toBeNull();
});
