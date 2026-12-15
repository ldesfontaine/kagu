import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { markedText as marked, type MachineDiagnosis, type ServiceDiagnosis } from "../api/diagnosis";
import { MachineDiagnostic, ServiceHealth } from "./Diagnosis";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useI18n: () => ({ t: (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`), language: "fr" }),
}));

const at = "2026-12-01T10:00:00Z";
const online = { state: "online", signal: "observed" as const, last_signal_at: at, age_seconds: 5, fresh: true };
const alerts = { state: "observed" as const, open: [] };

const service: ServiceDiagnosis = {
  schema: "diagnosis/1",
  subject: { id: "s", name: "app", machine_id: "m", machine_name: "m", mode: "managed" },
  online,
  state: { state: "observed", value: "failed", busy: false },
  gesture: { state: "idle", run: null, steps: [{ key: "step.health", state: "failed", detail: marked("command_output", "<b>app</b> unhealthy"), at }], failure: null },
  orders: { state: "observed", runs: [] },
  version: { state: "not_observed", settled_at: null },
  health: { state: "not_observed", units: [] },
  logs: { state: "observed", captures: [{ unit: marked("container_name", "app"), reason: "x", captured_at: at, lines: [marked("container_log", "\u001b[31mboom\u001b[0m"), marked("container_log", "<a href=x>y</a>")], truncated: false, masking: "agent", stripped: false }] },
  variables_missing: { state: "observed", names: ["DATABASE_URL"] },
  address: { state: "not_observed" },
  backup: { state: "not_observed" },
  links: { state: "not_observed" },
  disk: { state: "not_observed" },
  alerts,
  gaps: { state: "observed", gap: "conform" },
  truncated: ["logs"],
};

function render(node: React.ReactNode): string {
  return renderToStaticMarkup(<MemoryRouter>{node}</MemoryRouter>);
}

describe("Diagnosis", () => {
  // Une information absente se dit absente ; un texte de tiers reste du texte
  // sous sa source.
  test("le dossier d'un service dit l'absent et garde le texte de tiers en texte", () => {
    const markup = render(<ServiceHealth document={service} now={Date.parse(at)} />);
    expect(markup).toContain("diagnosis.life_failed");
    expect(markup).toContain("diagnosis.absent_not_observed");
    expect(markup).toContain("diagnosis.source_container_log(app)");
    expect(markup).toContain("DATABASE_URL");
    expect(markup).toContain("diagnosis.truncated(diagnosis.section_logs)");
    expect(markup).toContain("&lt;a href=x&gt;y&lt;/a&gt;");
    expect(markup).toContain("&lt;b&gt;app&lt;/b&gt; unhealthy");
    expect(markup).not.toMatch(/<(a|b)[ >]/);
  });

  test("le dossier d'une machine retenu ne montre pas ce qu'il retient", () => {
    const machine: MachineDiagnosis = {
      schema: "diagnosis/1",
      subject: { id: "m", name: "m", labels: { role: "" }, hostname: { state: "withheld" }, os: { state: "observed", text: marked("host_name", "<i>Debian</i>") }, agent_version: { state: "not_observed" } },
      online,
      gesture: { state: "idle" },
      rights: { state: "not_observed", held: [], unexercisable: [] },
      disk: { state: "not_observed", fresh: false, full: false, mounts: [] },
      maintenance: { state: "not_observed", pending: null, security: null, reboot_required: null },
      exposure: { state: "not_observed", listening: null, unexplained: null },
      alerts,
      gaps: { state: "not_observed", services: [], undeclared: 0 },
      orders: { state: "observed", runs: [] },
      truncated: [],
    };
    const markup = render(<MachineDiagnostic document={machine} now={Date.parse(at)} />);
    expect(markup).toContain("diagnosis.absent_withheld");
    expect(markup).toContain("diagnosis.source_host_name");
    expect(markup).toContain("&lt;i&gt;Debian&lt;/i&gt;");
    expect(markup).not.toContain("<i>");
  });
});
