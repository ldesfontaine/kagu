import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import type { ReleaseState, ServiceRelease } from "../api/directory";
import { ReleaseTimeline, RevertWindow } from "./ReleaseTimeline";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

function renderWindow(name: string): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <RevertWindow serviceID="svc_1" number={1} name={name} onClose={() => undefined} />
    </MemoryRouter>,
  );
}

// Les boutons radio de la fenêtre, dans l'ordre.
function radios(markup: string): string[] {
  return markup.match(/<input[^>]*type="radio"[^>]*>/g) ?? [];
}

describe("RevertWindow", () => {
  // R-D2-14 (étape 6) : « Revenir à la 5.94 ? » offre deux choix par
  // PickList. « Garder les données d'aujourd'hui » est coché ; « Revenir
  // aussi aux données d'avant » est grisé, avec sa raison, jusqu'à T09-15.
  // Ni lien ni droit à poser : rien ne le lève aujourd'hui.
  test("TestR_D2_14_RevertOffersTwoChoicesTheSecondGreyedUntilStepNine : « Revenir » offre deux choix, le second grisé jusqu'à l'étape 9", () => {
    const markup = renderWindow("5.94");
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
    expect(markup).toContain("service.revert_with_data_later");
    // Ce qui reste : les données et les valeurs des secrets d'aujourd'hui.
    expect(markup).toContain("service.revert_data");
    expect(markup).toContain("service.revert_to(5.94)");
    expect(markup).not.toContain("href=");
  });

  // Sécurité : le nom d'une version peut venir d'une CI (T06-21, R-GESTE-7) :
  // il s'affiche en texte brut.
  test("le nom de la version s'affiche en texte brut", () => {
    const markup = renderWindow('<img src=x onerror="alert(1)">');
    expect(markup).not.toContain("<img");
    expect(markup).toContain("&lt;img");
  });
});

const at = "2026-11-24T10:00:00Z";

function release(number: number, state: ReleaseState, revertible: boolean, reason = "", refusal = ""): ServiceRelease {
  return {
    number, state, image_digests: null, judged_by: "none", reason, run_id: null, actor_kind: "operator", actor_name: "lucas",
    compose_sha256: "", snapshot: {}, requested_at: at, settled_at: null, reverts_number: null, revertible, revert_refusal: refusal,
  };
}

describe("ReleaseTimeline", () => {
  // R-D2-9 : « Revenir à cette version » sur une version que le serveur dit
  // reprenable, et sur elle seule ; l'écran ne juge pas l'état.
  test("R-D2-9 : seule une version que le serveur dit reprenable offre « Revenir »", () => {
    const releases = [
      release(5, "pending", false),
      release(4, "active", false),
      release(3, "refused", false, "disk_full"),
      release(2, "failed", false, "compose_failed"),
      release(1, "superseded", true),
    ];
    const markup = renderToStaticMarkup(
      <MemoryRouter>
        <ReleaseTimeline serviceID="svc_1" releases={releases} now={Date.parse(at)} />
      </MemoryRouter>,
    );
    expect(markup.match(/>service\.revert</g) ?? []).toHaveLength(1);
  });

  // R-D2-9, G-9 : une ancienne version que le serveur dit non reprenable
  // montre « Revenir » grisé, avec la raison que le serveur donne ; une
  // version en échec n'a pas de bouton.
  test("TestR_D2_9_AReleaseWithoutDigestIsShownNotRevertible : « Revenir » grisé avec sa raison", () => {
    const releases = [release(2, "failed", false, "compose_failed", "deploy.release_failed"), release(1, "superseded", false, "", "deploy.release_unpinned")];
    const markup = renderToStaticMarkup(
      <MemoryRouter>
        <ReleaseTimeline serviceID="svc_1" releases={releases} now={Date.parse(at)} />
      </MemoryRouter>,
    );
    expect(markup.match(/<button[^>]*disabled=""[^>]*>service\.revert</g) ?? []).toHaveLength(1);
    expect(markup).toContain("deploy.release_unpinned");
    expect(markup).not.toContain("deploy.release_failed");
  });
});
