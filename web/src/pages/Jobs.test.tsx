import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";

import type { Job } from "../api/jobs";
import { Jobs } from "./Jobs";

// Sans serveur, la traduction rend la clé : le test lit ce que la page demande.
vi.mock("../i18n/context", () => ({
  useT: () => (key: string) => key,
  useI18n: () => ({ t: (key: string) => key, language: "fr" }),
  useIsVerbRoute: () => () => false,
}));

let jobs: Job[] = [];

vi.mock("../api/jobs", () => ({ useJobs: () => ({ data: { jobs }, error: null, reload: () => {} }) }));
vi.mock("../hooks/useNow", () => ({ useNow: () => 0 }));
vi.mock("../hooks/useAgentHint", () => ({ useAgentHint: () => () => undefined }));

function render(): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <Jobs />
    </MemoryRouter>,
  );
}

describe("Jobs", () => {
  it("TestR_G1_11_EmptyJobsPageOpensOnCronIntroWithACleanupExample : la page vide s'ouvre sur cron.intro et donne l'exemple de nettoyage", () => {
    jobs = [];
    const markup = render();
    expect(markup).toContain("cron.intro");
    expect(markup).toContain("jobs.empty_text");
    expect(markup).toContain("cron.example");
    expect(markup).toContain("cron.example_line");
  });

  it("avec des tâches, l'exemple n'est plus montré", () => {
    jobs = [{ id: "j1", name: "nettoyage", machine_id: "", machine_name: "", status: "on_time", interval_seconds: 86400, last_ping_at: null, last_exit_code: null } as unknown as Job];
    const markup = render();
    expect(markup).toContain("cron.intro");
    expect(markup).not.toContain("cron.example");
  });
});
