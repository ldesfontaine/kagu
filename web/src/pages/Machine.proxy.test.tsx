import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, expect, test, vi } from "vitest";

import type { Machine } from "../api/machines";
import { MachinePage } from "./Machine";

// T07-10, R-D5-13 : la fiche de la machine dit « Proxy déjà en place » quand les
// ports 80 et 443 sont pris, et n'offre PAS « Installer le proxy sur cette
// machine » tant qu'ils le sont. Le serveur dit tout (proxy_install, T07-01) ;
// l'écran n'en recalcule rien. Les libellés se lisent dans le catalogue du
// serveur. Le patron des mocks est celui de Machine.test.tsx.
vi.mock("../i18n/context", async (importOriginal) => {
  const original = await importOriginal<object>();
  const { label } = await import("../../e2e/support/catalog");
  const { format } = await import("../i18n/format");
  const t = (key: string, ...args: (string | number)[]) => format(label(key), args);
  return {
    ...original,
    useT: () => t,
    useI18n: () => ({ t, language: "fr" }),
    useIsVerbRoute: () => () => false,
    useThresholds: () => ({}),
    useRightNames: () => [],
    useRoles: () => [],
    useCertificateThresholds: () => ({}),
    usePendingLine: () => "",
  };
});

const loaded = <T,>(data: T) => ({ data, error: null, reload: () => {} });

let proxyInstall: { offered: boolean; reason: "" | "ports_taken" | "ports_unknown" | "present" } = { offered: false, reason: "ports_taken" };

vi.mock("../api/machines", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useMachines: () => loaded({ machines: [machine()], pending: [], join: { ready: true } }),
  useMachineSheet: () => loaded({ ...machine(), arrival: [], proxy_install: proxyInstall }),
  deleteMachine: () => Promise.resolve(),
}));
vi.mock("../api/resources", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useMachineResources: () => loaded(null),
  useResourceHistory: () => loaded(null),
}));

function machine(): Machine {
  return {
    id: "m1", name: "vps-1", hostname: "vps-1", address: "203.0.113.4", os: "Debian 12", arch: "amd64",
    online: true, presence: "online", report_rejected: [], update_last: false, last_seen_at: null, agent: null,
    proxmox: { declared: false, guests: 0, last_error: "", backup_blind: false, node: "", cluster: null, guest_list: [], hosted: null },
    roles: [], role: "generic", modules: [], base_domain: "", public_name: "", kind: "vps", kind_override: "",
    security_pending: null, host: null,
  };
}

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/machines/m1"]}>
      <Routes>
        <Route path="/machines/:id/:tab?" element={<MachinePage />} />
      </Routes>
    </MemoryRouter>,
  );
}

beforeEach(() => {
  proxyInstall = { offered: false, reason: "ports_taken" };
});

test("TestR_D5_13_TheInstallIsAbsentWhileThePortsAreTaken : « Proxy déjà en place », aucun bouton d'installation", () => {
  const markup = render();
  expect(markup).toContain("Proxy déjà en place");
  expect(markup).not.toContain("Installer le proxy");
});

test("les ports libres : le bouton « Installer le proxy sur cette machine » revient, le libellé « déjà en place » part", () => {
  proxyInstall = { offered: true, reason: "" };
  const markup = render();
  expect(markup).toContain("Installer le proxy sur cette machine");
  expect(markup).not.toContain("Proxy déjà en place");
});

test("des ports inconnus : ni l'un ni l'autre (le doute ferme)", () => {
  proxyInstall = { offered: false, reason: "ports_unknown" };
  const markup = render();
  expect(markup).not.toContain("Installer le proxy");
  expect(markup).not.toContain("Proxy déjà en place");
});
