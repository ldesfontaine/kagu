import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import type { BackupProtection, BackupSource } from "../../api/backups";
import { useServiceRestore } from "./ServiceRestore";

// Sans serveur, la traduction rend la clé suivie de ses arguments.
const t = (key: string, ...args: unknown[]) => [key, ...args].join(" ");
vi.mock("../../i18n/context", () => ({ useT: () => t, useI18n: () => ({ t, language: "fr" }) }));
vi.mock("../../hooks/useAction", () => ({ useAction: () => ({ run: () => {}, busy: false, error: null }) }));
vi.mock("../../api/actions", () => ({ useMachineActions: () => ({ data: null, error: null, reload: () => {} }) }));

const source = { name: "nextcloud", machine_id: "m1" } as BackupSource;
const protection = (overrides: Partial<BackupProtection> = {}): BackupProtection =>
  ({ origin: "restic", id: "b1", scope: "service", trial_blocked: "", in_place_blocked: "", ...overrides }) as BackupProtection;

function Probe({ of }: { of: BackupProtection }) {
  const gestures = useServiceRestore(source, of);
  return (
    <ul>
      {gestures.menu.map((action) => (
        <li key={action.label} data-label={action.label} data-danger={action.danger === true} data-disabled={action.disabled === true} data-hint={action.hint ?? ""} />
      ))}
    </ul>
  );
}

const menuOf = (of: BackupProtection) => renderToStaticMarkup(<Probe of={of} />);

describe("useServiceRestore", () => {
  it("offers the trial and the restoration in place on the backup of a service", () => {
    const markup = menuOf(protection());
    expect(markup).toContain('data-label="backup.trial"');
    expect(markup).toContain('data-label="backup.restore_in_place"');
    // La restauration en place est le geste qui efface : danger, jamais le défaut.
    expect(markup).toMatch(/data-label="backup.restore_in_place" data-danger="true"/);
    expect(markup).not.toContain('data-disabled="true"');
  });

  it("keeps a closed gesture in the menu, greyed, with the reason the server gave", () => {
    const markup = menuOf(protection({ trial_blocked: "restic.restore_no_snapshot", in_place_blocked: "restic.restore_no_snapshot" }));
    expect(markup.match(/data-disabled="true"/g)).toHaveLength(2);
    expect(markup.match(/data-hint="restic.restore_no_snapshot"/g)).toHaveLength(2);
  });

  it("closes only the gesture the server closed", () => {
    const markup = menuOf(protection({ in_place_blocked: "restic.restore_not_deployed" }));
    expect(markup.match(/data-disabled="true"/g)).toHaveLength(1);
    expect(markup).toMatch(/data-label="backup.restore_in_place"[^>]*data-disabled="true" data-hint="restic.restore_not_deployed"/);
  });

  it("offers nothing for a guest or a plan by archives", () => {
    expect(menuOf(protection({ scope: "vm" }))).not.toContain("data-label");
    expect(menuOf(protection({ origin: "archive" }))).not.toContain("data-label");
  });
});
