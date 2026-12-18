/// <reference types="node" />
import { renderToStaticMarkup } from "react-dom/server";
import type { ReactElement } from "react";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../e2e/support/catalog";
import type { ActionRun } from "../api/actions";
import type { DeployPlan } from "../api/directory";
import { DeployCard } from "./DeployCard";

// R-SAUV-7, R-D2-10 : la carte Déploiement dit la sauvegarde d'avant que le
// serveur a jugée ; sans destination, elle prévient et propose d'en ajouter
// une ; ratée, elle dit sa raison.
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

// Le rendu, apostrophes rendues telles quelles : le catalogue en est plein.
const render = (element: ReactElement) => renderToStaticMarkup(<MemoryRouter>{element}</MemoryRouter>).replaceAll("&#x27;", "'");

const renderCard = (plan: DeployPlan) => {
  shown.plan = plan;
  return render(<DeployCard serviceID="svc_1" serviceName="app" />);
};

describe("R-SAUV-7", () => {
  test("TestR_SAUV_7_WithoutADestinationTheScreenWarnsAndOffersOne : service.no_backup_warning et « Ajouter une destination »", () => {
    const markup = renderCard(planOf({ backup_before: "no_destination" }));
    expect(markup).toContain(label("service.no_backup_warning"));
    expect(markup).toContain(label("backup.external_add"));
  });

  test("TestR_SAUV_7_ABackupBeforeIsSaidBeforeTheOrder : la sauvegarde part d'abord, sans avertissement", () => {
    const markup = renderCard(planOf({ backup_before: "backup" }));
    expect(markup).toContain(label("deploy.backup_before").split("{product}")[0]);
    expect(markup).not.toContain(label("service.no_backup_warning"));
  });

  test("TestR_SAUV_7_NothingIsSaidWhenTheServerSaysNothing : pas de base, environnement décoché", () => {
    const markup = renderCard(planOf({ backup_before: "" }));
    expect(markup).not.toContain(label("deploy.backup_before").split("{product}")[0]);
    expect(markup).not.toContain(label("service.no_backup_warning"));
  });
});

describe("R-D2-10", () => {
  test("TestR_D2_10_AFailedBackupBeforeIsSaidWithItsReason : la carte dit la sauvegarde ratée et sa raison", () => {
    const failed = { id: "run_1", state: "failed", reason: "restic_failed", fix: null } as unknown as ActionRun;
    const markup = renderCard(planOf({ backup_before: "backup", backup_before_failed: failed }));
    expect(markup).toContain(label("deploy.backup_before_failed").split("%s")[0]);
    expect(markup).not.toContain(label("deploy.backup_before").split("{product}")[0]);
  });
});
