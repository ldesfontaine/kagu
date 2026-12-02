import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

// PREP T06-13 : `NewServiceImage.tsx` n'existe pas encore (PREP-T06-13.md,
// étape 5). Les champs se retrouvent par leur id (proposition de la PREP) ;
// le plus visible est ce qui n'est pas sous « Plus de réglages » (un <details>,
// dont le contenu reste dans le balisage même fermé).
const modulePath = "./NewServiceImage";
const exists = existsSync(fileURLToPath(new URL(`${modulePath}.tsx`, import.meta.url)));

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

// Le serveur propose le port (une règle, un côté) : le hook est celui de la
// PREP (useProposedPort) ; ce que l'écran en montre, il ne le recalcule pas.
let machineCount = 1;
let viaProxy = false;
const projects = [{ id: "prj_1", name: "blog", environments: [{ id: "env_1", name: "production", main: true }], service_ids: [] }];

vi.mock("../../api/machines", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/machines")>()),
  useMachines: () => ({
    data: { machines: Array.from({ length: machineCount }, (_, index) => ({ id: `m${String(index)}`, name: `vps-${String(index)}`, kind: "remote" })) },
    error: null,
    reload: () => {},
  }),
}));

vi.mock("../../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/directory")>()),
  useProjects: () => ({ data: { projects, main_environment_name: "production" }, error: null, reload: () => {} }),
  useProposedPort: () => ({ data: { host_port: 8082, via_proxy: viaProxy }, error: null, reload: () => {} }),
}));

async function render(count: number, proxy = false, initialImage = ""): Promise<string> {
  machineCount = count;
  viaProxy = proxy;
  const { NewServiceImage } = (await import(/* @vite-ignore */ modulePath)) as { NewServiceImage: (props: { initialImage?: string }) => React.ReactElement };
  return renderToStaticMarkup(
    <MemoryRouter>
      <NewServiceImage initialImage={initialImage} />
    </MemoryRouter>,
  );
}

// Ce qui se voit sans ouvrir « Plus de réglages ».
function shown(markup: string): string {
  return markup.replace(/<details[\s\S]*<\/details>/, "");
}

function input(markup: string, id: string): string {
  return new RegExp(`<(?:input|button)[^>]*id="${id}"[^>]*>`).exec(markup)?.[0] ?? "";
}

describe.skipIf(!exists)("Nouveau service › Une image", () => {
  test("quatre champs visibles : image, port, projet, environnement", async () => {
    const visible = shown(await render(1));
    for (const id of ["new-service-image", "new-service-port", "new-service-project", "new-service-environment"]) {
      expect(input(visible, id), id).not.toBe("");
    }
    // Le reste est replié, pas absent.
    expect(visible).not.toContain("new-service-name");
    expect(await render(1)).toContain("new-service-name");
  });

  test("TestR_OBJ_10_NewServiceAlwaysShowsProjectAndEnvironment : une seule machine, jamais la question", async () => {
    const one = shown(await render(1));
    expect(input(one, "new-service-machine")).toBe("");
    // L'exception de R-OBJ-10 : « Projet » et « Environnement » se montrent même à un seul.
    expect(input(one, "new-service-project")).not.toBe("");
    expect(input(one, "new-service-environment")).not.toBe("");
  });

  test("à plusieurs machines, la machine se demande", async () => {
    const many = shown(await render(2));
    expect(input(many, "new-service-machine")).not.toBe("");
  });

  test("« Environnement » est prérempli « production », jamais vide", async () => {
    const field = input(shown(await render(1)), "new-service-environment");
    expect(field).toContain('value="production"');
  });

  test("« Projet » est prérempli au nom du service (app)", async () => {
    const field = input(shown(await render(1)), "new-service-project");
    expect(field).toContain('value="app"');
  });

  test("le champ Port est celui de l'application ; le port publié vient du serveur, jamais 8080", async () => {
    const visible = shown(await render(1));
    expect(input(visible, "new-service-port")).not.toContain('value="8082"');
    expect(visible).toContain("service.port_only_alone(8082)");
    expect(visible).not.toContain("8080");
  });

  test("TestR_ADR_3_WithoutProxyTheScreenSaysPortOnly : sans proxy, l'écran dit le port", async () => {
    const without = shown(await render(2, false));
    expect(without).toContain("service.port_only(8082|vps-0)");
    const with_ = shown(await render(2, true));
    expect(with_).not.toContain("service.port_only");
  });

  test("latest est refusé sous le champ, avec un exemple ; une image datée ne l'est pas", async () => {
    const refused = shown(await render(1, false, "ghcr.io/moi/app:latest"));
    expect(refused).toContain("directory.version_latest service.image_example");
    const accepted = shown(await render(1, false, "ghcr.io/moi/app:1.4"));
    expect(accepted).not.toContain("directory.version_");
  });
});
