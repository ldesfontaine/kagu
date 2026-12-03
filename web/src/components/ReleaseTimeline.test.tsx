import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { expect, test, vi } from "vitest";

import type { ServiceRelease } from "../api/directory";
import { ReleaseTimeline } from "./ReleaseTimeline";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));
vi.mock("../api/refresh", () => ({ useRefresh: () => ({ refresh: () => undefined }) }));
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));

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
    ...over,
  };
}

function render(releases: ServiceRelease[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <ReleaseTimeline serviceID="svc_blog" releases={releases} now={Date.parse("2026-11-13T10:00:00Z")} />
    </MemoryRouter>,
  );
}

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
