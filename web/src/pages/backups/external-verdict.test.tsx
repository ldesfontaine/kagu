import { renderToStaticMarkup } from "react-dom/server";
import type { ReactElement } from "react";
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, it, vi } from "vitest";

import type { BackupMachine, BackupMachineRight, BackupOverview, ExternalDestination, ExternalSource, ExternalVerdict } from "../../api/backups";
import { externalSourceChoices } from "../../lib/backupOverview";
import { ExternalDestinationsSection } from "./ExternalDestinations";
import { ExternalDestinationModal } from "./ExternalDestinationModal";
import { addSource, ExternalSourceDialog } from "./ExternalSourceModal";

// Sans serveur, la traduction rend la clé suivie de ses arguments.
const t = (key: string, ...args: unknown[]) => [key, ...args].join(" ");
vi.mock("../../lib/product", () => ({ productName: () => "ProductName" }));
vi.mock("../../i18n/context", () => ({ useT: () => t, useI18n: () => ({ t, language: "fr" }), usePendingLine: () => "" }));

const overviewHolder: { current: BackupOverview | null } = { current: null };
const sent = vi.hoisted(() => ({ calls: [] as unknown[][] }));
vi.mock("../../api/backups", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/backups")>()),
  useBackupOverview: () => ({ data: overviewHolder.current, error: null, reload: () => {} }),
  addExternalSource: (...args: unknown[]) => {
    sent.calls.push(args);
    return Promise.resolve();
  },
}));

const repository = (machine: string, overrides: Partial<ExternalSource> = {}): ExternalSource => ({
  machine_id: `${machine}-id`,
  machine_name: machine,
  repo_path: `depots/${machine}`,
  sftp_public_key: "",
  provisioned_at: new Date().toISOString(),
  provision_state: "succeeded",
  provision_reason: "",
  last_forget: null,
  verify: { state: "", reason: "", at: null, success_at: null, snapshots: 0, files: 0, bytes: 0, right: "ok", right_reason: "", stale: false },
  ...overrides,
});

const unchecked: ExternalVerdict = { locked: null, scoped: null, single_machine: null, unlocked_reason: "" };

const destination = (verdict: Partial<ExternalVerdict> = {}, overrides: Partial<ExternalDestination> = {}): ExternalDestination => ({
  id: "dst_1",
  name: "coffre",
  kind: "s3",
  endpoint: "https://s3.example.org",
  bucket: "sauvegardes",
  region: "",
  prefix: "",
  sftp_host_key_fp: "",
  retention: { known: true, applied: true, keep_all: false, keep_last: 0, keep_daily: 7, keep_weekly: 0, keep_monthly: 0, keep_yearly: 0, last_forget: null },
  created_at: new Date().toISOString(),
  test: { state: "succeeded", reason: "", at: new Date().toISOString() },
  verdict: { ...unchecked, ...verdict },
  closed: false,
  database_included: true,
  sources: [repository("vps")],
  services: [],
  ...overrides,
});

const machine = (name: string, rights: BackupMachineRight[] = []): BackupMachine => ({
  machine_id: `${name}-id`,
  machine_name: name,
  os: "Debian 12",
  arch: "amd64",
  online: true,
  restic_available: true,
  is_target: false,
  proxmox_host: false,
  proxmox_jobs_unknown: false,
  rights,
});

const overview = (destinations: ExternalDestination[]): BackupOverview => ({
  sources: [],
  targets: [],
  machines: [machine("vps"), machine("nas")],
  destinations,
  environments: [],
});

function render(element: ReactElement): string {
  return renderToStaticMarkup(<MemoryRouter>{element}</MemoryRouter>);
}

function renderSection(...destinations: ExternalDestination[]): string {
  return render(<ExternalDestinationsSection overview={overview(destinations)} />);
}

// La bande orange : une note d'avertissement.
function bandOf(markup: string): string {
  return markup.match(/<div class="note note-warn">(.*?)<\/div>/)?.[1] ?? "";
}

describe("Sauvegardes : verdict de « Tester » (T09-07)", () => {
  // R-SAUV-8 : la bande orange tant que le verrou n'est pas prouvé.
  it("R-SAUV-8 : locked = false porte la bande orange, avec ce qui a manqué traduit par le catalogue", () => {
    const band = bandOf(renderSection(destination({ locked: false, unlocked_reason: "versions_off" })));
    expect(band).toContain("backup.external_unlocked");
    expect(band).toContain("backup.external_unlocked_versions_off");
    expect(band).not.toContain("backup.external_unchecked");
  });

  // R-E3-12 : une destination non verrouillée porte la bande orange sur sa
  // tuile, dans la page Sauvegardes ; une verrouillée n'en porte aucune.
  it("TestR_E3_12_AnUnlockedDestinationCarriesTheOrangeBand : locked = 0 porte la bande, locked = 1 non", () => {
    const unlocked = renderSection(destination({ locked: false, unlocked_reason: "version_deletable" }));
    expect(bandOf(unlocked)).toContain("backup.external_unlocked");
    expect(bandOf(unlocked)).toContain("backup.external_unlocked_version_deletable");
    expect(bandOf(renderSection(destination({ locked: true })))).toBe("");
  });

  it("R-SAUV-8 : locked = false sans raison : la bande seule, sans phrase vide", () => {
    const band = bandOf(renderSection(destination({ locked: false })));
    expect(band).toContain("backup.external_unlocked");
    expect(band).not.toContain("backup.external_unlocked_");
  });

  it("R-SAUV-8 : locked = null porte la bande « non vérifié », jamais « verrouillé »", () => {
    const markup = renderSection(destination());
    expect(bandOf(markup)).toContain("backup.external_unchecked");
    expect(markup).not.toContain("backup.external_locked");
  });

  it("R-E3-15 : locked = true : aucune bande, « verrouillé » avec la durée non vérifiée à côté", () => {
    const markup = renderSection(destination({ locked: true }));
    expect(markup).not.toContain("note-warn");
    expect(markup).toContain("backup.external_locked");
    expect(markup).toContain("backup.external_locked_retention");
  });

  it("R-E3-14 : scoped = true dit les identifiants bornés ; scoped = null dit le bornage non vérifié", () => {
    const scoped = renderSection(destination({ locked: true, scoped: true }, { sources: [repository("vps"), repository("nas")] }));
    expect(scoped).toContain("backup.external_scoped");
    expect(scoped).not.toContain("backup.external_scope_unchecked");

    const alone = renderSection(destination({ locked: true }));
    expect(alone).toContain("backup.external_scope_unchecked");
    expect(alone).not.toContain("backup.external_scoped");
  });

  it("R-SAUV-9 : une destination fermée n'offre pas « Ajouter une machine », sans bande, et dit la raison du test refusé", () => {
    const closed = destination(
      { locked: false, scoped: false, single_machine: false },
      { closed: true, test: { state: "refused", reason: "restic.destination_single_machine", at: new Date().toISOString() }, sources: [repository("vps"), repository("nas")] },
    );
    const markup = renderSection(closed);
    expect(markup).not.toContain("backup.external_source_add");
    expect(markup).not.toContain("note-warn");
    expect(markup).toContain("restic.destination_single_machine");

    expect(renderSection(destination({ locked: true }))).toContain("backup.external_source_add");
  });

  // R-E3-12, R-E3-15 : le réglage chez le fournisseur, avant le test.
  it("R-E3-15 : la fenêtre de création dit le réglage à faire chez le fournisseur, avant les champs", () => {
    overviewHolder.current = overview([]);
    const markup = renderToStaticMarkup(
      <MemoryRouter initialEntries={["/nouvelle"]}>
        <Routes>
          <Route path="/nouvelle" element={<ExternalDestinationModal />} />
        </Routes>
      </MemoryRouter>,
    );
    const setup = markup.indexOf("backup.external_provider_setup");
    expect(setup).toBeGreaterThan(-1);
    expect(setup).toBeLessThan(markup.indexOf('id="external-name"'));
    // R-E3-14 : une paire de clés par machine, nommée d'après elle.
    expect(markup).toContain("backup.external_access_key_of vps");
    expect(markup).toContain("backup.external_secret_key_of nas");
    expect(markup.match(/id="external-(access|secret)-/g)).toHaveLength(4);
  });

  // R-E3-14 : « Ajouter une machine ».
  it("R-E3-14 : la fenêtre d'ajout demande une machine et ses propres clés, masquées et vides", () => {
    const markup = render(<ExternalSourceDialog destination={destination()} machines={[machine("vps"), machine("nas")]} onClose={() => {}} />);
    expect(markup).toContain("backup.external_source_add_text");
    const inputs = markup.match(/<input[^>]*id="external-(access|secret)-new-source"[^>]*>/g) ?? [];
    expect(inputs).toHaveLength(2);
    for (const input of inputs) {
      expect(input).toContain('type="password"');
      expect(input).toContain('value=""');
    }
  });

  // R-E3-1, R-E3-14, « Stockage verrouillé » : un serveur SFTP n'est jamais
  // verrouillé ; la bande le dit par la raison que le serveur donne.
  it("R-E3-14 : un serveur SFTP porte la bande orange et sa raison, jamais « non vérifié » ni « verrouillé »", () => {
    const sftp = destination(
      { locked: false, unlocked_reason: "sftp" },
      { kind: "sftp", endpoint: "sftp.example.org:2222", bucket: "", sftp_host_key_fp: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" },
    );
    const markup = renderSection(sftp);
    const band = bandOf(markup);
    expect(band).toContain("backup.external_unlocked");
    expect(band).toContain("backup.external_unlocked_sftp");
    expect(band).not.toContain("backup.external_unchecked");
    expect(markup).not.toContain("backup.external_locked");
    expect(markup).toContain("backup.external_sftp_host_key");
    expect(markup).toContain("SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA");
    expect(markup).not.toContain("backup.external_bucket");
  });

  it("R-E3-14 : l'empreinte du serveur dit « épinglée au premier test » tant que rien n'est épinglé", () => {
    const markup = renderSection(destination({ locked: false, unlocked_reason: "sftp" }, { kind: "sftp", endpoint: "sftp.example.org" }));
    expect(markup).toContain("backup.external_sftp_host_key_unpinned");
  });

  // La clé publique de la machine, à poser chez le fournisseur : montrée avec
  // son bouton de copie ; jamais la privée.
  it("R-E3-14 : la clé publique tirée par la machine se montre à copier, et seulement quand elle existe", () => {
    const publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHmq0q1YgUQjGaEcpD3oKJb5h1fzXxQf4e0a8nP7wZkV";
    const withKey = renderSection(destination({ locked: false, unlocked_reason: "sftp" }, { kind: "sftp", sources: [repository("vps", { sftp_public_key: publicKey })] }));
    expect(withKey).toContain(publicKey);
    expect(withKey).toContain("backup.external_sftp_public_key");
    expect(withKey).not.toContain("PRIVATE");
    const without = renderSection(destination({ locked: false, unlocked_reason: "sftp" }, { kind: "sftp" }));
    expect(without).not.toContain("backup.external_sftp_public_key");
  });

  it("R-E3-14 : la fenêtre d'ajout d'une machine à un serveur SFTP ne demande que son compte, en clair, sans clé secrète", () => {
    const markup = render(<ExternalSourceDialog destination={destination({}, { kind: "sftp" })} machines={[machine("vps"), machine("nas")]} onClose={() => {}} />);
    expect(markup).toContain('id="external-account-new-source"');
    expect(markup).not.toContain("external-secret-new-source");
    expect(markup).not.toContain("external-access-new-source");
    expect(markup).not.toContain('type="password"');
  });

  it("R-E3-14 : l'ajout d'une machine SFTP envoie son compte nettoyé et aucune clé secrète", async () => {
    sent.calls = [];
    await addSource("dst_1", "nas-id", { access: " compte-nas ", secret: "ignoré" }, "sftp");
    expect(sent.calls).toEqual([["dst_1", { machine_id: "nas-id", access_key: "compte-nas", secret_key: "" }]]);
  });

  it("R-E3-14 : la machine proposée n'est pas déjà source ; sans restic.produce, elle reste grisée avec sa raison", () => {
    const choices = externalSourceChoices(t, [machine("vps"), machine("nas"), machine("pi", [{ right: "restic.produce", state: "missing", reason: "", path: "" }])], destination());
    expect(choices.map((choice) => choice.value)).toEqual(["nas-id", "pi-id"]);
    expect(choices[0]?.disabled).toBeUndefined();
    expect(choices[1]?.disabled).toBe(true);
    expect(choices[1]?.reason).toBe("backup.unfit_right_missing pi restic.produce");
  });

  it("R-E3-14 : l'ajout envoie la machine et les clés telles que saisies", async () => {
    sent.calls = [];
    await addSource("dst_1", "nas-id", { access: " AKIA-NAS ", secret: "secret-nas" });
    expect(sent.calls).toEqual([["dst_1", { machine_id: "nas-id", access_key: " AKIA-NAS ", secret_key: "secret-nas" }]]);
  });
});
