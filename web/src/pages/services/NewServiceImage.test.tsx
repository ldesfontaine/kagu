import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { ApiError } from "../../api/client";
import { NewServiceImage } from "./NewServiceImage";

// Les champs se retrouvent par leur id ; le plus visible est ce qui n'est pas
// sous « Plus de réglages » (un <details>, dont le contenu reste dans le
// balisage même fermé).

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useFileReference: () => "{{kagu:%s}}",
}));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

// Le serveur propose le port (une règle, un côté) ; ce que l'écran en montre,
// il ne le recalcule pas.
let machineCount = 1;
let viaProxy = false;
let proposalRead: "answered" | "pending" | "failed" = "answered";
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
  useProposedPort: () => ({
    data: proposalRead === "answered" ? { host_port: 8082, via_proxy: viaProxy } : null,
    error: proposalRead === "failed" ? new ApiError(500, "internal") : null,
    reload: () => {},
  }),
}));

// Les réglages du pli au premier rendu : un rendu statique ne tape rien, il
// part de ce qu'on lui donne ici.
let initialMore: typeof import("../../lib/newServiceImage").noMoreSettings | null = null;

vi.mock("../../lib/newServiceImage", async (importOriginal) => {
  const original = await importOriginal<typeof import("../../lib/newServiceImage")>();
  return {
    ...original,
    get noMoreSettings() {
      return initialMore ?? original.noMoreSettings;
    },
  };
});

function render(count: number, proxy = false, initialImage = ""): string {
  machineCount = count;
  viaProxy = proxy;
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

describe("Nouveau service › Une image", () => {
  test("quatre champs visibles : image, port, projet, environnement", () => {
    const visible = shown(render(1));
    for (const id of ["new-service-image", "new-service-port", "new-service-project", "new-service-environment"]) {
      expect(input(visible, id), id).not.toBe("");
    }
    // Le reste est replié, pas absent.
    expect(visible).not.toContain("new-service-name");
    expect(render(1)).toContain("new-service-name");
  });

  test("TestR_OBJ_10_NewServiceAlwaysShowsProjectAndEnvironment : une seule machine, jamais la question", () => {
    const one = shown(render(1));
    expect(input(one, "new-service-machine")).toBe("");
    // L'exception de R-OBJ-10 : « Projet » et « Environnement » se montrent même à un seul.
    expect(input(one, "new-service-project")).not.toBe("");
    expect(input(one, "new-service-environment")).not.toBe("");
  });

  test("à plusieurs machines, la machine se demande", () => {
    const many = shown(render(2));
    expect(input(many, "new-service-machine")).not.toBe("");
  });

  test("« Environnement » est prérempli « production », jamais vide", () => {
    const field = input(shown(render(1)), "new-service-environment");
    expect(field).toContain('value="production"');
  });

  test("« Projet » est prérempli au nom du service (app)", () => {
    const field = input(shown(render(1)), "new-service-project");
    expect(field).toContain('value="app"');
  });

  test("le champ Port est celui de l'application ; le port publié vient du serveur, jamais 8080", () => {
    const visible = shown(render(1));
    expect(input(visible, "new-service-port")).not.toContain('value="8082"');
    expect(visible).toContain("service.port_only_alone(8082)");
    expect(visible).not.toContain("8080");
  });

  test("TestR_ADR_3_WithoutProxyTheScreenSaysPortOnly : sans proxy, l'écran dit le port", () => {
    const without = shown(render(2, false));
    expect(without).toContain("service.port_only(8082|vps-0)");
    const with_ = shown(render(2, true));
    expect(with_).not.toContain("service.port_only");
  });

  test("latest est refusé sous le champ, avec un exemple ; une image datée ne l'est pas", () => {
    const refused = shown(render(1, false, "ghcr.io/moi/app:latest"));
    expect(refused).toContain("directory.version_latest service.image_example");
    const accepted = shown(render(1, false, "ghcr.io/moi/app:1.4"));
    expect(accepted).not.toContain("directory.version_");
  });

  test("« Plus de réglages » porte le nom, le dossier de données, les variables, la santé, la mémoire et la commande", () => {
    const markup = render(1);
    for (const id of ["new-service-name", "new-service-data", "new-service-variables", "new-service-health", "new-service-memory", "new-service-command"]) {
      expect(input(markup, id) || new RegExp(`<textarea[^>]*id="${id}"`).exec(markup)?.[0] || "", id).not.toBe("");
      expect(shown(markup), id).not.toContain(id);
    }
  });

  test("« Plus de réglages » : l'entrée Variables dit ce qui est réglage et ce qui est secret (variables du service, D3)", () => {
    const markup = render(1);
    const fold = /<details[\s\S]*<\/details>/.exec(markup)?.[0] ?? "";
    expect(fold).toContain("service.variables_help");
  });

  test("une erreur de lecture du port s'affiche comme une erreur, pas comme « aucun port »", () => {
    proposalRead = "failed";
    const failed = shown(render(1));
    proposalRead = "answered";
    expect(failed).toContain("internal");
    expect(failed).not.toContain("service.port_none_free");
    expect(failed).not.toContain("service.port_only");
  });

  test("avant la réponse du port, rien n'est dit du port", () => {
    proposalRead = "pending";
    const pending = shown(render(1));
    proposalRead = "answered";
    expect(pending).not.toContain("service.port_only");
    expect(pending).not.toContain("service.port_none_free");
  });

  // L'entrée « Fichiers » (D4) : un chemin sous « Plus de réglages », jamais en vue ; l'éditeur
  // n'y vient qu'avec un chemin tapé.
  test("« Plus de réglages » porte l'entrée Fichiers, repliée, et son éditeur ne vient qu'avec un chemin", () => {
    const markup = render(1);
    expect(input(markup, "new-service-file-path")).not.toBe("");
    expect(shown(markup)).not.toContain("new-service-file-path");
    expect(markup).not.toContain("file-editor");
  });

  test("« Plus de réglages » ouvert, un chemin tapé : l'éditeur vient dans le pli, avec files.intro et files.mount", () => {
    initialMore = { variables: "", pasted: null, health: "", memory: "", command: "", file: { path: "/etc/nginx/nginx.conf", content: "events {}", secrets: [] } };
    const markup = render(1);
    initialMore = null;
    const fold = /<details[\s\S]*<\/details>/.exec(markup)?.[0] ?? "";
    expect(fold).toContain("file-editor");
    expect(fold).toContain("files.content_label");
    expect(fold).toContain("files.intro");
    expect(fold).toContain("files.mount");
    expect(fold).toContain("events {}");
    expect(shown(markup)).not.toContain("file-editor");
  });
});
