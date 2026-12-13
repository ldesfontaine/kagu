import type { ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, test, vi } from "vitest";

import type { DeclaredService } from "../../api/directory";
import { VariablesTab } from "./VariablesTab";

// R-D3-12 (FIX-REVUE-T06-37) : le vrai chemin du navigateur, de la fenêtre
// « Coller un .env » jusqu'aux requêtes. Rien n'est lu dans le source : la
// page et la fenêtre sont rendues, leurs boutons appelés, et ce qui part vers
// le serveur est relevé à l'endroit où le client HTTP le prend.

const witness = "TEMOIN-t0637-sk-collee-dans-le-navigateur"; // gitleaks:allow
const pasted = `APP_URL=https://monsite.exemple.fr\nSTRIPE_SECRET_KEY=${witness}\n`;

// Les requêtes qui partent : la route et le corps, tels que le client les reçoit.
const sent: { path: string; body: unknown }[] = [];
// Le plan du déploiement lu par la page : déployé, c'est « redeploy ».
let deployed = true;

vi.mock("../../api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/client")>()),
  api: {
    get: () => Promise.resolve({}),
    send: (write: { path: string }, body?: unknown) => {
      sent.push({ path: write.path, body });
      return Promise.resolve({ id: "svc_1" });
    },
  },
}));

vi.mock("../../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/directory")>()),
  useDeployPlan: () => ({ data: { deployed }, error: null, reload: () => {} }),
}));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({
    run: (perform: () => Promise<unknown>) => void perform(),
    busy: false,
    error: null,
  }),
}));

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string) => key,
}));

// Les boutons rendus, avec ce qu'ils font au clic : un rendu statique ne clique pas.
const clicks = new Map<string, () => void>();
vi.mock("../../components/Button", () => ({
  Button: ({ children, onClick }: { children?: unknown; onClick?: () => void }) => {
    if (typeof children === "string" && onClick !== undefined) {
      clicks.set(children, onClick);
    }
    return null;
  },
}));

// Un rendu statique ne tape rien : le seul état de la page qui part de faux
// (la fenêtre ouverte) part de vrai, et le texte de la fenêtre part du .env
// collé. Les autres états gardent leur valeur.
vi.mock("react", async (importOriginal) => {
  const original = await importOriginal<typeof import("react")>();
  return {
    ...original,
    useState: (initial: unknown) => {
      if (initial === false) {
        return [true, () => {}];
      }
      if (initial === "") {
        return [pasted, () => {}];
      }
      return (original.useState as (value: unknown) => unknown)(initial);
    },
  };
});

const service = {
  id: "svc_1",
  machine_id: "m1",
  name: "site",
  title: "Site",
  nature: "app",
  category: "",
  origin: "compose",
  compose_project: "site",
  provides: [],
  environment_id: "env_1",
  variables: [],
  units: [
    {
      id: "u1",
      name: "app",
      image: "nextcloud",
      version: "29",
      digest: "",
      container_name: "",
      systemd_unit: "",
      ports: [],
      data_mounts: [],
      env: {},
      update_policy: "watch",
    },
  ],
} as unknown as DeclaredService;

function render(element: ReactElement): void {
  renderToStaticMarkup(<MemoryRouter>{element}</MemoryRouter>);
}

async function flush(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

function routeOf(index: number): string {
  return sent[index]?.path ?? "";
}

describe("R-D3-12 : une valeur collée n'atteint que le déploiement", () => {
  beforeEach(() => {
    sent.length = 0;
    clicks.clear();
    deployed = true;
    render(<VariablesTab service={service} variables={[]} />);
  });

  test("TestR_D3_12_APastedValueLeavesTheBrowserOnlyInTheDeployBody : Appliquer", async () => {
    clicks.get("variables.paste_apply")?.();
    await flush();
    expect(sent.map((request) => request.path)).toEqual(["/api/directory/services/svc_1"]);
    expect(JSON.stringify(sent[0]?.body)).not.toContain(witness);
    expect(JSON.stringify(sent[0]?.body)).toContain("STRIPE_SECRET_KEY");
  });

  test("TestR_D3_12_APastedValueLeavesTheBrowserOnlyInTheDeployBody : Appliquer et déployer (redéploiement)", async () => {
    clicks.get("variables.paste_apply_deploy")?.();
    await flush();
    expect(routeOf(0)).toBe("/api/directory/services/svc_1");
    expect(JSON.stringify(sent[0]?.body)).not.toContain(witness);
    expect(routeOf(1)).toBe("/api/directory/services/svc_1/actions/redeploy");
    expect(sent[1]?.body).toMatchObject({ variables: { STRIPE_SECRET_KEY: witness } });
    // La valeur n'est nulle part ailleurs que dans ce corps.
    expect(JSON.stringify(sent[0])).not.toContain(witness);
  });

  test("un service pas encore déployé passe par deploy, la valeur dans le même corps", async () => {
    deployed = false;
    sent.length = 0;
    clicks.clear();
    render(<VariablesTab service={service} variables={[]} />);
    clicks.get("variables.paste_apply_deploy")?.();
    await flush();
    expect(routeOf(1)).toBe("/api/directory/services/svc_1/actions/deploy");
    expect(sent[1]?.body).toMatchObject({ variables: { STRIPE_SECRET_KEY: witness } });
  });
});
