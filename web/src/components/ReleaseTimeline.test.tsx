import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import type { ServiceRelease } from "../api/directory";
import { ReleaseTimeline, RevertWindow } from "./ReleaseTimeline";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));
vi.mock("../api/refresh", () => ({ useRefresh: () => ({ refresh: () => undefined }) }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));

function renderWindow(name: string, over: Partial<ServiceRelease> = {}): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <RevertWindow serviceID="svc_1" serviceName="blog" release={release(1, name, { revertible: true, ...over })} onStarted={() => undefined} onClose={() => undefined} />
    </MemoryRouter>,
  );
}

// Les boutons radio de la fenêtre, dans l'ordre.
function radios(markup: string): string[] {
  return markup.match(/<input[^>]*type="radio"[^>]*>/g) ?? [];
}

describe("RevertWindow", () => {
  // R-D2-14 : « Revenir à la 5.94 ? » offre deux choix par PickList.
  // « Garder les données d'aujourd'hui » est coché ; « Revenir aussi aux
  // données d'avant » est grisé avec la raison que le serveur rend, sans que
  // l'écran la recalcule.
  test("TestR_D2_14_RevertOffersTwoChoicesTheSecondGreyedWithTheServerReason : le second choix est grisé avec la raison du serveur", () => {
    const markup = renderWindow("5.94", { revert_data_refusal: "restic.restore_no_point" });
    expect(markup).toContain("service.revert_title(5.94)");
    // PickList, pas une copie : son groupe de boutons radio.
    expect(markup).toContain('role="radiogroup"');
    const [keep, withData, ...others] = radios(markup);
    expect(others).toEqual([]);
    expect(keep).toContain('checked=""');
    expect(keep).not.toContain("disabled");
    expect(withData).toContain('disabled=""');
    expect(withData).not.toContain("checked");
    expect(markup).toContain("service.revert_keep_data");
    expect(markup).toContain("service.revert_with_data");
    // La raison du grisé, à la place du détail (PickOption.unfit.reason).
    expect(markup).toContain("restic.restore_no_point");
    expect(markup).not.toContain("service.revert_with_data_detail");
    // Ce qui reste : les données et les valeurs des secrets d'aujourd'hui.
    expect(markup).toContain("service.revert_data");
    expect(markup).toContain("service.revert_to(5.94)");
    expect(markup).not.toContain("href=");
  });

  // R-VIE-10 : le second choix s'ouvre quand le serveur ne rend aucun refus ;
  // il dit ce qu'il perd, mais n'est jamais coché d'office, et ne montre pas le
  // nom à retaper tant qu'il n'est pas choisi.
  test("TestR_VIE_10_TheSecondChoiceOpensWhenTheServerGivesNoRefusal : le second choix s'ouvre sans refus, jamais coché d'office", () => {
    const markup = renderWindow("5.94");
    const [keep, withData, ...others] = radios(markup);
    expect(others).toEqual([]);
    expect(keep).toContain('checked=""');
    expect(withData).not.toContain("disabled");
    expect(withData).not.toContain("checked");
    expect(markup).toContain("service.revert_with_data_detail");
    expect(markup).not.toContain("service.revert_with_data_type");
  });

  // Sécurité : le nom d'une version peut venir d'une CI (T06-21, R-GESTE-7) :
  // il s'affiche en texte brut.
  test("le nom de la version s'affiche en texte brut", () => {
    const markup = renderWindow('<img src=x onerror="alert(1)">');
    expect(markup).not.toContain("<img");
    expect(markup).toContain("&lt;img");
  });
});

// Des rangs qu'aucun autre texte de la ligne ne peut porter.
function release(number: number, shown: string, over: Partial<ServiceRelease> = {}): ServiceRelease {
  return {
    number,
    state: "superseded",
    image_digests: null,
    judged_by: "none",
    reason: "",
    run_id: null,
    actor_kind: "operator",
    actor_name: "lucas",
    compose_sha256: "",
    snapshot: {},
    requested_at: "2026-11-12T10:00:00Z",
    settled_at: "2026-11-12T10:01:00Z",
    label: "5.96",
    shown_label: shown,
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
      <ReleaseTimeline serviceID="svc_blog" serviceName="blog" releases={releases} now={Date.parse("2026-11-13T10:00:00Z")} />
    </MemoryRouter>,
  );
}

describe("ReleaseTimeline", () => {
  // R-D2-9 : « Revenir à cette version » sur une version que le serveur dit
  // reprenable, et sur elle seule.
  test("R-D2-9 : seule une version que le serveur dit reprenable offre « Revenir »", () => {
    const markup = render([
      release(5, "5.98", { state: "pending" }),
      release(4, "5.97", { state: "active" }),
      release(3, "5.96", { state: "refused", reason: "disk_full" }),
      release(2, "5.95", { state: "failed", reason: "compose_failed" }),
      release(1, "5.94", { revertible: true }),
    ]);
    expect(markup.match(/>service\.revert</g) ?? []).toHaveLength(1);
  });

  // R-D2-9, G-9 : une version que le serveur dit non reprenable, avec sa
  // raison, montre « Revenir » grisé et cette raison ; sans raison rendue,
  // pas de bouton.
  test("TestR_D2_9_AReleaseWithoutDigestIsShownNotRevertible : « Revenir » grisé avec sa raison", () => {
    const markup = render([
      release(2, "5.95", { state: "failed", reason: "compose_failed" }),
      release(1, "5.94", { revert_refusal: "deploy.release_unpinned" }),
    ]);
    expect(markup.match(/<button[^>]*disabled=""[^>]*>service\.revert</g) ?? []).toHaveLength(1);
    expect(markup).toContain("deploy.release_unpinned");
  });

  // R-D2-9, « une règle, un côté » : l'écran ne juge pas l'état. Un refus
  // rendu par le serveur s'affiche tel quel, quel que soit l'état de la ligne.
  test("TestR_D2_9_TheScreenShowsTheServerRefusalWhateverTheState : le refus du serveur s'affiche sans filtre d'état", () => {
    const markup = render([release(1, "5.94", { state: "active", revert_refusal: "deploy.release_not_superseded" })]);
    expect(markup.match(/<button[^>]*disabled=""[^>]*>service\.revert</g) ?? []).toHaveLength(1);
    expect(markup).toContain("deploy.release_not_superseded");
  });
});

test("TestR_VIE_9_NoScreenNorCatalogShowsTheRank : chaque ligne dit shown_label tel que le serveur le rend, jamais le rang", () => {
  const markup = render([
    release(4243, "5.96 · réglages du 12 nov.", { state: "active" }),
    release(4242, "5.96", { requested_at: "2026-11-10T09:00:00Z" }),
  ]);
  expect(markup).toContain("5.96 · réglages du 12 nov.");
  expect(markup).toContain(">5.96<");
  expect(markup).not.toContain("4242");
  expect(markup).not.toContain("4243");
});

test("TestR_D2_12_TheFrontDoesNotRedoTheShownLabel : le front montre shown_label, pas label recomposé", () => {
  const markup = render([release(4244, "nom du serveur", { label: "5.96" })]);
  expect(markup).toContain("nom du serveur");
});

test("TestR_D2_12_EveryReleaseCanBeRenamed : « Renommer » sur chaque ligne", () => {
  const markup = render([release(4246, "5.97", { state: "active" }), release(4245, "5.96")]);
  expect(markup.split("release.rename").length - 1).toBe(2);
});
