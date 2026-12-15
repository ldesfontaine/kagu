import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../../e2e/support/catalog";
import type { CopyPlan, PlannedCopy } from "../../api/directory";
import { CopyPlanView } from "./CopyPlan";

// C2 §3 : le plan dit « joignable sur le port » faute d'adresse, les ports
// pris, les variables à saisir, les sondes en pause, et nomme ce qui est à
// recréer. Il se rend avec le catalogue français du serveur.
vi.mock("../../i18n/context", async () => {
  const { label } = await import("../../../e2e/support/catalog");
  const { format } = await import("../../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }) };
});

const wiki: PlannedCopy = {
  source_id: "svc_wiki",
  name: "wiki",
  machine_id: "m1",
  machine_name: "vps-1",
  folder: "wiki/wiki-staging",
  compose_project: "wiki_wiki-staging",
  addresses: ["wiki-staging.apps.exemple.fr"],
  dropped_ports: [8081],
  port_only: [],
  variables: ["SMTP_PASSWORD"],
  paused_probes: ["wiki"],
  skipped_probes: ["wiki-lan"],
  passwords_not_copied: ["wiki.apps.exemple.fr"],
};

const plan: CopyPlan = {
  environment_id: "env_production",
  source_name: "production",
  project_id: "prj_wiki",
  project_name: "wiki",
  name: "staging",
  machine_id: "m1",
  services: [wiki],
  recreate: ["legacy"],
  copied_once: [],
  machines: [],
  conflicts: [],
  applicable: true,
  hash: "abc",
};

function text(shown: CopyPlan): string {
  return renderToStaticMarkup(<CopyPlanView plan={shown} />).replace(/<[^>]*>/g, " ").replace(/&quot;/g, '"').replace(/&#x27;/g, "'").replace(/\s+/g, " ");
}

describe("C2 plan de copie", () => {
  test("TestR_C2_3_ThePlanShowsTheFolderAndTheAddressOfTheCopy", () => {
    const shown = text(plan);
    expect(shown).toContain("Copier production vers staging, sur vps-1");
    expect(shown).toContain("wiki/wiki-staging");
    expect(shown).toContain("wiki-staging.apps.exemple.fr");
  });

  test("TestR_C2_5_ThePlanNamesATakenPort", () => {
    expect(text(plan)).toContain(label("copy_plan.port_taken_address").replace("%s", "8081").replace("%s", "vps-1"));
  });

  test("TestR_C2_2_ThePlanNamesTheVariableToType", () => {
    expect(text(plan)).toContain("SMTP_PASSWORD : à saisir avant le premier déploiement");
  });

  test("TestR_C2_6_ThePlanNamesThePausedAndTheSkippedProbes", () => {
    const shown = text(plan);
    expect(shown).toContain("copiée en pause");
    expect(shown).toContain("non copiée");
  });

  test("TestR_C2_4_WithoutAnAddressThePlanSaysTheServiceIsReachableOnItsPort", () => {
    const bare = { ...wiki, addresses: [], dropped_ports: [], port_only: [8082] };
    const shown = text({ ...plan, machine_id: "m2", services: [bare], machines: [{ machine_id: "m2", machine_name: "vps-2", kind: "no_base_domain" }] });
    expect(shown).toContain("wiki est joignable sur le port 8082");
    expect(shown).toContain("vps-2 n'a pas de domaine de base");
  });

  test("TestR_C2_7_AConflictBlocksThePlanAndNamesWhatIsTaken", () => {
    const shown = text({ ...plan, applicable: false, conflicts: [{ kind: "folder", subject: "wiki/wiki-staging" }] });
    expect(shown).toContain(label("copy_plan.blocked"));
    expect(shown).toContain("Le dossier wiki/wiki-staging est déjà pris");
  });

  test("TestR_C2_1_TheScreenNeverShowsTheInternalWords : le plan ne dit ni « mode », ni « observé », ni « géré », ni « libre »", () => {
    const shown = text(plan);
    expect(shown).not.toMatch(/\b(mode|observé|observée|géré|gérée|libre)\b/i);
    expect(shown).toContain("legacy");
  });
});
