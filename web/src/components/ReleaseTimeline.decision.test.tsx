import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import type { ReleaseState, ServiceRelease } from "../api/directory";
import { ReleaseTimeline } from "./ReleaseTimeline";

vi.mock("../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
}));
vi.mock("../api/refresh", () => ({ useRefresh: () => ({ refresh: () => undefined }) }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));

// La décision d'une version awaiting_decision (D2 §3, 06-interface.md §4.6) :
// les bandeaux service.no_auto_rollback puis service.decision_data, et deux
// boutons, release.keep et service.revert_to.

const at = "2026-11-24T10:00:00Z";

function release(number: number, state: ReleaseState, over: Partial<ServiceRelease> = {}): ServiceRelease {
  return {
    number,
    state,
    image_digests: null,
    judged_by: "healthcheck",
    reason: "",
    run_id: null,
    actor_kind: "operator",
    actor_name: "lucas",
    compose_sha256: "",
    snapshot: {},
    requested_at: at,
    settled_at: at,
    label: `5.9${number}`,
    shown_label: `5.9${number}`,
    reverts_number: null,
    pre_deploy_ran: false,
    revertible: false,
    revert_refusal: "",
    revert_data_refusal: "",
    ...over,
  };
}

function render(releases: ServiceRelease[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <ReleaseTimeline serviceID="svc_1" serviceName="blog" releases={releases} now={Date.parse(at)} />
    </MemoryRouter>,
  );
}

function decisionOf(markup: string): string {
  const start = markup.indexOf("service.no_auto_rollback");
  const end = markup.indexOf("</div>", start);
  return start < 0 ? "" : markup.slice(start, end);
}

describe("ReleaseTimeline, décision", () => {
  // R-VIE-4 : la dernière version attend une décision. L'écran dit que
  // l'outil ne revient pas seul, que la base ne reviendra pas, et offre deux
  // boutons, « Garder cette version » et « Revenir à la … » ; « Revenir » y
  // vise l'active (l'ancienne), que le serveur dit reprenable, jamais la
  // version qui attend.
  test("R-VIE-4 : une version qui attend une décision demande à une personne", () => {
    const markup = render([
      release(2, "awaiting_decision", { reason: "unhealthy_kept", pre_deploy_ran: true }),
      release(1, "active", { revertible: true }),
    ]);
    const noAuto = markup.indexOf("service.no_auto_rollback");
    const data = markup.indexOf("service.decision_data");
    expect(noAuto).toBeGreaterThanOrEqual(0);
    expect(data).toBeGreaterThan(noAuto);
    const decision = decisionOf(markup);
    expect(decision).toContain("release.keep");
    expect(decision).toContain("service.revert_to(5.91)");
    expect(decision).toContain("service.no_auto_rollback(5.92)");
    expect(decision).not.toContain("service.revert_to(5.92)");
    // Aucun lien hors de l'écran : la décision se prend ici.
    expect(markup).not.toContain("href=");
  });

  // Sans décision en attente, ni bandeau ni « Garder ».
  test("sans décision en attente, rien n'est demandé", () => {
    const markup = render([release(2, "active"), release(1, "superseded", { revertible: true })]);
    expect(markup).not.toContain("service.no_auto_rollback");
    expect(markup).not.toContain("release.keep");
  });

  // Une commande d'avant ratée : la version est en échec, avec sa raison ;
  // ni « Garder » ni « Revenir » vers elle (R-D2-9).
  test("R-D2-6 : une commande d'avant ratée est une version en échec, sans décision", () => {
    const markup = render([release(2, "failed", { reason: "pre_deploy_failed", pre_deploy_ran: true }), release(1, "active")]);
    expect(markup).toContain("action.reason_pre_deploy_failed");
    expect(markup).not.toContain("release.keep");
    expect(markup).not.toContain("service.no_auto_rollback");
  });
});
