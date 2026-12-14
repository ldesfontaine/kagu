import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { PasteChanges } from "../lib/dotenv";
import { PasteEnvModal } from "./PasteEnvModal";

// R-D3-12 (FIX-REVUE-T06-37) : la fenêtre rendue avec un .env collé, ses
// boutons appelés. « Appliquer » rend la main sans aucune valeur de secret ;
// « Appliquer et déployer » est le seul à la porter.

const witness = "TEMOIN-t0637-sk-collee-dans-le-navigateur"; // gitleaks:allow
const pasted = `APP_URL=https://monsite.exemple.fr\nSTRIPE_SECRET_KEY=${witness}\n`;

vi.mock("../i18n/context", () => ({
  useT: () => (key: string) => key,
}));

const clicks = new Map<string, () => void>();
vi.mock("./Button", () => ({
  Button: ({ children, onClick }: { children?: unknown; onClick?: () => void }) => {
    if (typeof children === "string" && onClick !== undefined) {
      clicks.set(children, onClick);
    }
    return null;
  },
}));

// Un rendu statique ne tape rien : le texte de la fenêtre part du .env collé.
vi.mock("react", async (importOriginal) => {
  const original = await importOriginal<typeof import("react")>();
  return {
    ...original,
    useState: (initial: unknown) => (initial === "" ? [pasted, () => {}] : (original.useState as (value: unknown) => unknown)(initial)),
  };
});

const units = [{ name: "app", env: {} }];
const applied: PasteChanges[] = [];
const appliedAndDeployed: PasteChanges[] = [];

function render(withDeploy: boolean): void {
  renderToStaticMarkup(
    <PasteEnvModal
      units={units}
      variables={[]}
      busy={false}
      onApply={(changes) => applied.push(changes)}
      onApplyAndDeploy={withDeploy ? (changes) => appliedAndDeployed.push(changes) : undefined}
      onClose={() => {}}
    />,
  );
}

beforeEach(() => {
  clicks.clear();
  applied.length = 0;
  appliedAndDeployed.length = 0;
});

test("TestR_D3_12_APastedValueLeavesTheModalOnlyByApplyAndDeploy : Appliquer ne reçoit aucune valeur", () => {
  render(true);
  clicks.get("variables.paste_apply")?.();
  expect(applied).toHaveLength(1);
  expect(JSON.stringify(applied)).not.toContain(witness);
  expect(applied[0]?.secrets.map((secret) => secret.name)).toEqual(["STRIPE_SECRET_KEY"]);
  expect(appliedAndDeployed).toHaveLength(0);
});

test("TestR_D3_12_APastedValueLeavesTheModalOnlyByApplyAndDeploy : Appliquer et déployer porte la valeur", () => {
  render(true);
  clicks.get("variables.paste_apply_deploy")?.();
  expect(appliedAndDeployed[0]?.secretValues).toEqual({ STRIPE_SECRET_KEY: witness });
  expect(JSON.stringify(appliedAndDeployed[0]?.secrets)).not.toContain(witness);
});

test("sans « Appliquer et déployer », la fenêtre ne garde aucune valeur, même un instant", () => {
  render(false);
  expect(clicks.has("variables.paste_apply_deploy")).toBe(false);
  clicks.get("variables.paste_apply")?.();
  expect(JSON.stringify(applied)).not.toContain(witness);
});
