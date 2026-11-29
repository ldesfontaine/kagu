import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { expect, test, vi } from "vitest";

import type { Apply } from "../api/manifest";
import { ApplyDetail } from "./ApplyDetail";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../i18n/context", () => {
  const t = (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }) };
});

let apply: Apply;

vi.mock("../api/manifest", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/manifest")>()),
  useApply: () => ({ data: apply, error: null, reload: () => {} }),
}));

// Le passage de W-M8 : les signaux dont le champ existe à l'étape 5 (QA-27),
// gardés avec son plan (R-C1-11).
const signals: NonNullable<Apply["warnings"]> = [
  { key: "manifest.warn_new_registry", kind: "service", name: "app-1/shop", value: "registry.example.net/shop/app" },
  { key: "manifest.warn_address", kind: "service", name: "app-1/shop", value: "kagu.exemple.fr" },
  { key: "manifest.warn_probe_private", kind: "probe", name: "docker-api", value: "127.0.0.1:2375" },
  { key: "manifest.warn_socle", kind: "service", name: "socle/production/sso", value: "socle" },
];

function applyWith(warnings?: NonNullable<Apply["warnings"]>): Apply {
  const passed: Apply = {
    id: "apl_0123456789abcdef",
    at: "2026-11-28T09:00:00Z",
    finished_at: "2026-11-28T09:00:02Z",
    actor_kind: "cli",
    actor_name: "lucas",
    file_hash: "sha256:aa",
    file_name: "kagu.yaml",
    prune: false,
    plan_hash: "sha256:bb",
    state: "applied",
    summary: { create: 1, update: 0, delete: 0, unchanged: 3 },
    done: 1,
    error: "",
    error_object: "",
    changes: [{ action: "create", kind: "service", id: "", name: "app-1/shop", fields: [], notes: [], carries: [] }],
  };
  return warnings === undefined ? passed : { ...passed, warnings };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/services/annuaire/journal/apl_0123456789abcdef"]}>
      <Routes>
        <Route path="/services/annuaire/journal/:id" element={<ApplyDetail />} />
      </Routes>
    </MemoryRouter>,
  );
}

test("R-C1-11 : les signaux du passage sont en rouge, en tête, avant le diff", () => {
  apply = applyWith(signals);
  const markup = render();
  const red = markup.indexOf('class="note note-danger"');
  const diff = markup.indexOf("manifest.plan_title");
  expect(red).toBeGreaterThan(-1);
  expect(red).toBeLessThan(diff);
  expect(red).toBeLessThan(markup.indexOf("manifest.facts"));
  const lines = [
    "manifest.warn_new_registry(manifest.kind_service app-1/shop|registry.example.net/shop/app)",
    "manifest.warn_address(manifest.kind_service app-1/shop|kagu.exemple.fr)",
    "manifest.warn_probe_private(manifest.kind_probe docker-api|127.0.0.1:2375)",
    "manifest.warn_socle(manifest.kind_service socle/production/sso|socle)",
  ];
  for (const line of lines) {
    const at = markup.indexOf(line);
    expect(at).toBeGreaterThan(red);
    expect(at).toBeLessThan(diff);
  }
});

test("un passage sans signal, ou d'avant les signaux, n'a pas de bloc rouge", () => {
  apply = applyWith();
  expect(render()).not.toContain("note-danger");
  apply = applyWith([]);
  expect(render()).not.toContain("manifest.warnings_title");
});

test("un signal se montre en texte brut : une balise venue du fichier n'est pas interprétée", () => {
  apply = applyWith([{ key: "manifest.warn_socle", kind: "service", name: "<img src=x onerror=alert(1)>", value: "**socle**" }]);
  const markup = render();
  expect(markup).not.toContain("<img");
  expect(markup).toContain("&lt;img src=x onerror=alert(1)&gt;");
  expect(markup).toContain("**socle**");
});
