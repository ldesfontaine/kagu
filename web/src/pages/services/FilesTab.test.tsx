import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import type { DeclaredService, ServiceFile } from "../../api/directory";
import { FilesTab } from "./FilesTab";

vi.mock("../../i18n/context", () => ({
  useT: () => (key: string, ...args: unknown[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ t: (key: string, ...args: unknown[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`), language: "fr", fileReference: "{{kagu:%s}}" }),
  useFileReference: () => "{{kagu:%s}}",
}));

vi.mock("../../api/directory", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/directory")>()),
  useServiceFiles: () => ({ data: { files: [] }, error: null, reload: () => {} }),
  useDeployPlan: () => ({ data: { deployed: false }, error: null, reload: () => {} }),
}));

vi.mock("../../hooks/useAction", () => ({
  useAction: () => ({ run: () => {}, busy: false, error: null }),
}));

vi.mock("../../lib/units", () => ({ formatBytes: (_t: unknown, _language: string, bytes: number) => `${String(bytes)} o` }));

const service = { id: "svc_1", name: "site", units: [{ name: "web" }, { name: "db" }], variables: [] } as unknown as DeclaredService;

const file = (name: string, extra: Partial<ServiceFile>): ServiceFile => ({
  unit: "web",
  name,
  path: `/etc/${name}`,
  mount: `/etc/${name}`,
  size: 12,
  sha256: "abc",
  refs: [],
  content: "x",
  pending: false,
  ...extra,
});

function render(files: ServiceFile[]): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <FilesTab service={service} files={files} />
    </MemoryRouter>,
  );
}

describe("L'onglet Fichiers", () => {
  test("par fichier : nom, chemin, unité, taille ; files.intro attend l'éditeur", () => {
    const markup = render([file("nginx.conf", {})]);
    expect(markup).not.toContain("files.intro");
    for (const text of ["nginx.conf", "/etc/nginx.conf", ">web<", "12 o"]) {
      expect(markup, text).toContain(text);
    }
  });

  test("« cite SMTP_PASSWORD » seulement s'il y a une référence", () => {
    const markup = render([file("msmtprc", { refs: ["SMTP_PASSWORD"] }), file("plain.conf", {})]);
    expect(markup).toContain("files.cites(SMTP_PASSWORD)");
    expect(markup.match(/files\.cites/g)).toHaveLength(1);
  });

  test("« attend le prochain déploiement » sur un fichier enregistré non déployé, lui seul", () => {
    const markup = render([file("new.conf", { pending: true }), file("old.conf", {})]);
    expect(markup.match(/files\.pending/g)).toHaveLength(1);
  });

  test("aucun éditeur tant qu'aucun fichier n'est ouvert, et « Ajouter un fichier de configuration » reste à portée", () => {
    const markup = render([file("nginx.conf", {})]);
    expect(markup).not.toContain("file-editor");
    expect(markup).toContain("service.add_file");
  });
});
