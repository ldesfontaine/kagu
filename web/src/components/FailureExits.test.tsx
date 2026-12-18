import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { markedText as marked } from "../api/diagnosis";
import type { ServiceAgents } from "../api/directory";
import { FailureExits, type FailedRun } from "./FailureExits";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
}));

function render(run: FailedRun, agents: ServiceAgents | null = null): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <FailureExits run={run} agents={agents} />
    </MemoryRouter>,
  );
}

const at = "2026-12-01T10:00:00Z";

const captured = {
  unit: marked("container_name", "app"),
  reason: "deploy_failed",
  captured_at: at,
  lines: [marked("container_log", "listen tcp 0.0.0.0:8080: bind: address already in use"), marked("container_log", "exit status 1")],
  truncated: false,
  masking: "agent",
  stripped: false,
};

const rolledBack: FailedRun = {
  reason: "rolled_back_version",
  captures: [captured],
  output: [
    { at, stream: "stdout", line: "app: unhealthy after 300 s", stripped: false },
    { at, stream: "stderr", line: "db: password authentication failed", stripped: false },
  ],
};

describe("FailureExits", () => {
  // R-D2-11 (étape 6) : sous la bande, la seule sortie livrée, « Voir
  // pourquoi » : la raison en une phrase et la sortie du run, sur place.
  // « Ouvrir un terminal » et « Ton agent IA » ne s'affichent pas, pas même
  // grisés (D2 §9).
  test("TestR_D2_11_AFailureShowsWhyOnTheSameScreen : un échec montre pourquoi sur le même écran", () => {
    const markup = render(rolledBack);
    expect(markup).toContain("fail.why");
    // La phrase est celle de reasonText (ActionsCard), la seule traduction
    // d'une raison de run.
    expect(markup).toContain("action.reason_rolled_back_version");
    expect(markup).toContain("app: unhealthy after 300 s");
    expect(markup).toContain("db: password authentication failed");
    // Sur place : aucun lien vers un autre onglet ou une autre page.
    expect(markup).not.toContain("href=");
    // Une sortie et une seule : ni « Ouvrir un terminal » ni « Ton agent IA ».
    expect(markup.match(/fail\.[a-z_]+/g)).toEqual(["fail.why"]);
    expect(markup).not.toContain("disabled");
  });

  // R-D2-11 : « Voir pourquoi » montre désormais les dernières lignes que
  // l'agent a capturées, sur place, sous leur source.
  test("TestR_D2_11_WhyShowsTheLastCapturedLines : les dernières lignes capturées sont sur place", () => {
    const markup = render(rolledBack);
    expect(markup).toContain("diagnosis.source_container_log(app)");
    expect(markup).toContain("listen tcp 0.0.0.0:8080: bind: address already in use");
    expect(markup).toContain("exit status 1");
    expect(markup).not.toContain("href=");
    // Sans capture, la source ne s'affiche pas.
    expect(render({ ...rolledBack, captures: [] })).not.toContain("diagnosis.source_container_log");
    // Une capture par unité : la plus récente.
    const older = { ...captured, lines: [marked("container_log", "ancienne ligne")] };
    const twice = render({ ...rolledBack, captures: [captured, older] });
    expect(twice).not.toContain("ancienne ligne");
  });

  // Sécurité : la sortie d'un run est écrite par l'application ; elle
  // s'affiche en texte brut, jamais comme du balisage.
  test("la sortie d'un run s'affiche en texte brut", () => {
    const markup = render({
      reason: "compose_failed",
      captures: [],
      output: [{ at, stream: "stderr", line: '<img src=x onerror="alert(1)"><script>alert(2)</script>', stripped: false }],
    });
    expect(markup).not.toContain("<script>");
    expect(markup).not.toContain("<img");
    expect(markup).toContain("&lt;script&gt;");
  });

  // Une raison sans sortie dit tout de même sa phrase.
  test("sans sortie, la raison reste", () => {
    const markup = render({ reason: "timeout", output: [], captures: [] });
    expect(markup).toContain("fail.why");
    expect(markup).toContain("action.reason_timeout");
  });

  // Critère 7 de G1 : la troisième sortie dit qu'un agent IA couvre le service,
  // et « Copier la référence » copie ce que le serveur rend, sans rien calculer.
  test("R-G2-10 : un agent IA couvre le service, la troisième sortie le dit et offre la référence", () => {
    const markup = render(rolledBack, { tokens: 2, at_the_door: false, reference: "nextcloud (svc_7f3k2q)" });
    expect(markup).toContain("fail.agent_covered");
    expect(markup).toContain("fail.copy_reference");
    expect(markup).not.toContain("fail.agent_none");
    expect(markup).not.toContain("fail.agent_connect");
  });

  test("R-G2-10 : aucun agent IA ne couvre le service, la troisième sortie renvoie à la page Agents IA", () => {
    const markup = render(rolledBack, { tokens: 0, at_the_door: false, reference: "nextcloud (svc_7f3k2q)" });
    expect(markup).toContain("fail.agent_none");
    expect(markup).toContain('href="/agents-ia"');
    expect(markup).not.toContain("fail.agent_covered");
    expect(markup).not.toContain("fail.copy_reference");
  });

  test("R-G2-10 : sur le socle, son message ; ni référence ni lien", () => {
    const markup = render(rolledBack, { tokens: 0, at_the_door: true, reference: "caddy (svc_1)" });
    expect(markup).toContain("fail.agent_door");
    expect(markup).not.toContain("href=");
    expect(markup).not.toContain("fail.copy_reference");
  });
});
