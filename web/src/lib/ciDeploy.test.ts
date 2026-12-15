import { readFileSync } from "node:fs";

import { expect, it } from "vitest";

import type { APIToken } from "../api/apiTokens";
import type { DeclaredService } from "../api/directory";
import { ciExample, ciExamples, ciTokenOf, ciTokenRequest, deployLine, deployScript, waitLine } from "./ciDeploy";
import { showsCIDeploy } from "./serviceSheet";

const t = (key: string) => key;
const target = { address: "https://kagu.exemple.fr", serviceID: "svc_7f3k2q", unit: "app" };

function service(patch: Partial<DeclaredService>): DeclaredService {
  return { mark: "", origin: "compose", model: null, ...patch } as DeclaredService;
}

it("TestR_D8_8_TheBlockIsAbsentForAModelAndForAnUnmanagedService : seule une image à soi, gérée, l'a", () => {
  expect(showsCIDeploy(service({}))).toBe(true);
  expect(showsCIDeploy(service({ model: { name: "ghost", version: 1, digest: "sha256:a" } }))).toBe(false);
  expect(showsCIDeploy(service({ mark: "unmanaged" }))).toBe(false);
  expect(showsCIDeploy(service({ mark: "free" }))).toBe(false);
  expect(showsCIDeploy(service({ origin: "container" }))).toBe(false);
});

it("TestR_D8_4_TheCITokenRequestAsksForTheDeployVerbOnOneServiceForTheLongestLifetime : la demande de l'écran", () => {
  expect(ciTokenRequest("svc_1", "wiki", [7, 30, 90])).toEqual({
    name: "ci-wiki",
    client: "ci-wiki",
    scope: "write",
    usage: "ci",
    verbs: ["service.deploy"],
    services: ["svc_1"],
    expires_in_days: 90,
  });
});

it("ciTokenOf ne reconnaît que le jeton de CI de ce service", () => {
  const token = (patch: Partial<APIToken>) => ({ id: "t", usage: "ci", services: ["svc_1"], ...patch }) as APIToken;
  expect(ciTokenOf([token({ usage: "agent" }), token({ services: ["svc_2"] }), token({ services: null })], "svc_1")).toBeUndefined();
  expect(ciTokenOf([token({ id: "good" })], "svc_1")?.id).toBe("good");
});

it("TestR_D8_8_TheCurlLineCarriesTheServiceIDAndTheAddress : la ligne, le script et l'attente", () => {
  const line = deployLine(target);
  expect(line).toContain('"https://kagu.exemple.fr/api/directory/services/svc_7f3k2q/actions/deploy"');
  expect(waitLine(target.address)).toContain("https://kagu.exemple.fr/api/actions/$RUN_ID?wait=60");
  const script = deployScript(target, t);
  expect(script).toContain('KAGU="https://kagu.exemple.fr"; SVC="svc_7f3k2q"');
  expect(script).toContain("exit 1");
});

it("le corps du déploiement se fabrique par jq, jamais par une chaîne collée", () => {
  for (const text of [deployLine(target), deployScript(target, t)]) {
    expect(text).toContain("jq -n --arg u");
    expect(text).not.toContain('\\"version\\"');
  }
});

it("TestR_D8_10_TheLineAndTheScriptCarryTheLabel : le tag Git part dans label, par jq", () => {
  for (const text of [deployLine(target), deployScript(target, t)]) {
    expect(text).toContain('--arg l "$LABEL"');
    expect(text).toContain("label: $l");
  }
  for (const example of ciExamples) {
    expect(ciExample(example)).toMatch(/LABEL: (\$\{\{ github\.ref_name \}\}|\$CI_COMMIT_TAG)/);
  }
});

it("un nom d'unité à apostrophe reste une seule valeur pour le shell", () => {
  expect(deployLine({ ...target, unit: "it's" })).toContain(`UNIT='it'\\''s'`);
});

it("chaque exemple de job lance le script", () => {
  for (const example of ciExamples) {
    expect(ciExample(example)).toContain("sh deploy-kagu.sh");
  }
});

// Ce que le script exécute : sans commentaire ni message (ceux-ci passent par
// le catalogue, la page les écrit en français).
function executableLines(script: string): string[] {
  return script
    .split("\n")
    .filter((line) => !line.startsWith("#") && !line.includes("echo "))
    .map((line) => line.replace(/\s+#.*$/, "").trimEnd());
}

it("TestR_D8_10_ThePageHoldsTheScriptTheBlockGives : la page de la CI et le bloc disent la même chose", () => {
  const page = readFileSync(new URL("../../../docs/deployer-depuis-la-ci.md", import.meta.url), "utf8");
  const documented = /```sh\n(#!\/bin\/sh\n[\s\S]*?)\n```/.exec(page)?.[1] ?? "";
  expect(executableLines(documented)).toEqual(executableLines(deployScript(target, t)));
});
