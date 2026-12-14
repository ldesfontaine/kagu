import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { expect, test, vi } from "vitest";

import type { CatalogModelSheet, ModelAdds } from "../api/catalog";
import { ModelSheet } from "./CatalogModel";

vi.mock("../i18n/context", () => {
  const t = (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`);
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }) };
});

let sheet: CatalogModelSheet;

vi.mock("../api/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/catalog")>()),
  useCatalogModel: () => ({ data: sheet, error: null, reload: () => {} }),
}));

vi.mock("../api/machines", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/machines")>()),
  useMachines: () => ({ data: { machines: [] }, error: null, reload: () => {} }),
}));

const gib = 1 << 30;

function adds(over: Partial<ModelAdds>): ModelAdds {
  return {
    units: [{ name: "app", image: "docker.io/example/app", version: "1.2.3" }],
    folders: ["data/app"],
    ports: [{ published: 2222, target: 22 }],
    backup: { state: "none" },
    variables: { drawn: [], asked: [] },
    refusal: "",
    ...over,
  };
}

function render(over: Partial<ModelAdds>): string {
  sheet = { name: "nextcloud", version: 5, title: "Nextcloud", summary: "Vos fichiers.", category: "files", nature: "application", source: "release", icon: "", adds: adds(over) };
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/catalogue/nextcloud"]}>
      <Routes>
        <Route path="/catalogue/:name" element={<ModelSheet />} />
      </Routes>
    </MemoryRouter>,
  );
}

test("la fiche dit les unités, les dossiers, les ports et rien n'est écrit", () => {
  const page = render({});
  expect(page).toContain("app · docker.io/example/app 1.2.3");
  expect(page).toContain("data/app");
  expect(page).toContain("catalog.adds_port_line(2222|22)");
  expect(page).toContain("catalog.sheet_nothing_written");
});

// Sans machine choisie : ni mémoire, ni disque, ni adresse, et une invite.
test("sans machine, ni mémoire ni disque ni adresse, mais une invite", () => {
  const page = render({});
  expect(page).toContain("catalog.machine_hint");
  expect(page).not.toContain("catalog.adds_memory");
  expect(page).not.toContain("catalog.adds_disk");
  expect(page).not.toContain("catalog.adds_address");
});

// R-D6-9 : orange pour « tight », rouge pour « over », « inconnu » sans ton.
test.each([
  ["tight", "pill-warn"],
  ["over", "pill-danger"],
  ["fits", "pill-ok"],
] as const)("mémoire %s : pastille %s", (level, tone) => {
  const page = render({ memory: { needed: gib, lowest_free: (gib * 14) / 10, level } });
  expect(page).toContain(`catalog.level_${level}`);
  expect(page).toContain(tone);
  expect(page).toContain("catalog.memory_text");
});

test("une machine qui ne mesure plus : mémoire « inconnue », sans valeur", () => {
  const page = render({ memory: { needed: gib, lowest_free: null, level: "unknown" }, disk: { needed: gib, free: null, blocked: false, reason: "" } });
  expect(page).toContain("catalog.level_unknown");
  expect(page).toContain("catalog.memory_unknown_text");
  expect(page).toContain("catalog.disk_unknown_text");
  expect(page).not.toContain("catalog.disk_blocked");
});

// Seul le disque bloque, et il dit sa raison, celle que l'API rend.
test("un disque bloqué dit sa raison ; une mémoire rouge ne bloque rien", () => {
  const blocked = render({ memory: { needed: 4 * gib, lowest_free: gib, level: "over" }, disk: { needed: gib, free: gib, blocked: true, reason: "disk_full" } });
  expect(blocked).toContain("catalog.disk_blocked");
  expect(blocked).toContain("action.reason_disk_full");
  const warned = render({ memory: { needed: 4 * gib, lowest_free: gib, level: "over" }, disk: { needed: gib, free: 14 * gib, blocked: false, reason: "" } });
  expect(warned).not.toContain("catalog.disk_blocked");
  expect(warned).not.toContain("action.reason_");
});

// R-SAUV-5 : « sans sauvegarde » tant qu'aucune destination n'existe.
test("la sauvegarde dit l'état rendu par l'API", () => {
  expect(render({ backup: { state: "none" } })).toContain("catalog.backup_none");
  expect(render({ backup: { state: "planned" } })).toContain("catalog.backup_planned");
});

test("l'adresse : le port quand il n'y a pas de proxy, l'adresse sinon", () => {
  expect(render({ address: { kind: "port", url: "", port: 8081 } })).toContain("catalog.address_port(8081)");
  expect(render({ address: { kind: "url", url: "nextcloud.example.org", port: 0 } })).toContain("nextcloud.example.org");
  expect(render({ address: { kind: "none", url: "", port: 0 } })).toContain("catalog.address_none");
});

// Le modèle n'a pas de variables : la ligne le dit, elle n'est pas muette.
test("la ligne des variables dit qu'il n'y en a aucune", () => {
  expect(render({})).toContain("catalog.adds_no_variable");
  expect(render({ variables: { drawn: ["DB_PASSWORD"], asked: ["ADMIN_EMAIL"] } })).toContain("catalog.adds_variables_asked(ADMIN_EMAIL)");
});

// Le plan refuse : la fiche reste là, le refus est dit avec sa clé.
test("le refus du plan est porté par la fiche", () => {
  const page = render({ refusal: "directory.compose_service_taken" });
  expect(page).toContain("directory.compose_service_taken");
  expect(page).toContain("Nextcloud");
});
