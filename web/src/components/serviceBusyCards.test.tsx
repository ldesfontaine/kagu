/// <reference types="node" />
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../e2e/support/catalog";
import type { Container } from "../api/containers";
import type { ContainerDirectory, DeployPlan } from "../api/directory";
import { DeployCard } from "./DeployCard";
import { UpdateCard } from "./UpdateCard";

// HC-1076, ARB-46 : sur une machine muette (dernier signal plus vieux que
// LostAfter, flux ouvert) l'état se tait, mais le plan dit que le verrou est
// pris : « Passer à » et « Redéployer » restent grisés avec deploy.service_busy.
vi.mock("../i18n/context", async () => {
  const { label } = await import("../../e2e/support/catalog");
  const { format } = await import("../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }), useIsVerbRoute: () => () => false };
});
vi.mock("../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../api/machines", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/machines")>()),
  useMachines: () => ({ data: null, error: null, reload: () => {} }),
}));

const shown = { plan: null as DeployPlan | null };
vi.mock("../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/directory")>()),
  useDeployPlan: () => ({ data: shown.plan, error: null, reload: () => {} }),
}));

function planOf(overrides: Partial<DeployPlan>): DeployPlan {
  return {
    service_id: "svc_1", machine_id: "m1", machine_name: "vps", root_dir: "/srv", path: "/srv/cloud/app", deployed: true, right: "ok",
    compose: "", data_dirs: [], shared_with: [], missing_variables: [], state: "", service_busy: false, last_run: null, rollback_capable: true, active_release: null, latest_release: null, latest_change: null, gestures: [],
    default_label: "29.0.4", backup_before: "", backup_before_failed: null, ...overrides,
  };
}

const container = {
  machine_id: "m1", update_policy: "watch", compose_service: "", compose_dir: "",
  image_check: { checked_at: "", outcome: "ok", local_digest: "", remote_digest: "", newer_tag: "1.2", newer_digest: "", kind: "minor", target: "app:1.2", command: "" },
} as unknown as Container;

const directory = {
  declared: true, service_id: "svc_1", service_name: "app", unit_id: "unit_1", unit_name: "app",
} as unknown as ContainerDirectory;

// Le bouton dont le texte est donné : sa balise ouvrante, pour y lire disabled.
function buttonTag(markup: string, text: string): string {
  const chunk = markup.split("<button").find((part) => part.replace(/<[^>]*>/g, "").includes(text));
  if (chunk === undefined) {
    throw new Error(`aucun bouton « ${text} »`);
  }
  return chunk.slice(0, chunk.indexOf(">"));
}

const renderUpdate = () =>
  renderToStaticMarkup(
    <MemoryRouter>
      <UpdateCard container={container} directory={directory} reload={() => {}} />
    </MemoryRouter>,
  );
const renderDeploy = () =>
  renderToStaticMarkup(
    <MemoryRouter>
      <DeployCard serviceID="svc_1" serviceName="app" />
    </MemoryRouter>,
  );

describe("R-D1-6", () => {
  test("TestR_D1_6_UpdateCardStaysGreyedWhileTheLockIsHeldOnAMuteMachine : « Passer à » grisé, raison deploy.service_busy", () => {
    shown.plan = planOf({ state: "", service_busy: true });
    const markup = renderUpdate();
    expect(buttonTag(markup, label("update.upgrade_to").replace("%s", "1.2"))).toContain("disabled");
    expect(markup).toContain(label("deploy.service_busy"));
  });

  test("TestR_D1_6_DeployCardStaysGreyedWhileTheLockIsHeldOnAMuteMachine : « Redéployer » grisé, raison deploy.service_busy", () => {
    shown.plan = planOf({ state: "", service_busy: true });
    const markup = renderDeploy();
    expect(buttonTag(markup, label("deploy.redeploy"))).toContain("disabled");
    expect(markup).toContain(label("deploy.service_busy"));
  });

  test("TestR_D1_6_TheCardsStayOpenWithoutTheLock : verrou libre, les deux boutons restent actifs, sans la raison", () => {
    shown.plan = planOf({ state: "", service_busy: false });
    const update = renderUpdate();
    const deploy = renderDeploy();
    expect(buttonTag(update, "1.2")).not.toContain("disabled");
    expect(buttonTag(deploy, label("deploy.redeploy"))).not.toContain("disabled");
    expect(update).not.toContain(label("deploy.service_busy"));
    expect(deploy).not.toContain(label("deploy.service_busy"));
  });
});
