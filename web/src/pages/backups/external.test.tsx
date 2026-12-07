import { renderToStaticMarkup } from "react-dom/server";
import type { ReactElement } from "react";
import { MemoryRouter, Route, Routes } from "react-router";
import { describe, expect, it, vi } from "vitest";

import type { BackupEnvironment, BackupMachine, BackupOverview, BackupProtection, BackupRetention, BackupSource, BackupVerify, ExternalDestination, ExternalSource, PlanService } from "../../api/backups";
import type { MenuAction } from "../../components/MoreMenu";
import type { RefusalFix } from "../../api/client";
import { ago } from "../../lib/time";
import { DeleteDestinationDialog, EnvironmentOffDialog, EnvironmentsSection, ExternalDestinationsSection, PlanToggleDialog } from "./ExternalDestinations";
import { ExternalDestinationModal, RecoveryKeyDialog } from "./ExternalDestinationModal";
import { SourceCard } from "./SourceCard";

// Sans serveur, la traduction rend la clé suivie de ses arguments.
const t = (key: string, ...args: unknown[]) => [key, ...args].join(" ");
vi.mock("../../lib/product", () => ({ productName: () => "ProductName" }));
vi.mock("../../i18n/context", () => ({ useT: () => t, useI18n: () => ({ t, language: "fr" }), usePendingLine: () => "" }));

// Le menu « … » ne rend que son bouton : la doublure rend ses choix.
vi.mock("../../components/MoreMenu", () => ({
  MoreMenu: ({ actions }: { actions: MenuAction[] }) => <span data-menu={actions.map((action) => action.label).join("|")} />,
}));
// La ligne d'un droit manquant : la doublure dit quel droit, sur quelle machine.
vi.mock("../../components/LockedAction", () => ({
  LockedAction: ({ fix }: { fix: RefusalFix }) => <span data-fix-right={fix.right} data-fix-machine={fix.machine} />,
}));
vi.mock("../../components/AgentGate", () => ({ useOfflineMachines: () => [] }));
// Le plan de suppression se lit à l'ouverture (un effet) : la doublure le rend tout de suite.
vi.mock("../../components/DeletePlanDialog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../components/DeletePlanDialog")>()),
  useDeletionPlan: () => ({
    plan: {
      blocked: false,
      blockers: [],
      removes: [{ kind: "external_backups", count: 2 }],
      detaches: [{ kind: "external_repositories", count: 1 }],
    },
    loadError: null,
  }),
}));

const overviewHolder: { current: BackupOverview | null } = { current: null };
vi.mock("../../api/backups", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/backups")>()),
  useBackupOverview: () => ({ data: overviewHolder.current, error: null, reload: () => {} }),
}));

const day = 86_400_000;
const daysAgo = (days: number) => new Date(Date.now() - days * day).toISOString();

const retention: BackupRetention = { known: true, applied: true, keep_all: false, keep_last: 0, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, keep_yearly: 0, last_forget: null };

const verify = (overrides: Partial<BackupVerify> = {}): BackupVerify => ({
  state: "",
  reason: "",
  at: null,
  success_at: null,
  snapshots: 0,
  files: 0,
  bytes: 0,
  right: "ok",
  right_reason: "",
  stale: false,
  ...overrides,
});

const repository = (machine: string, overrides: Partial<ExternalSource> = {}): ExternalSource => ({
  machine_id: `${machine}-id`,
  machine_name: machine,
  repo_path: `depots/${machine}`,
  sftp_public_key: "",
  provisioned_at: daysAgo(10),
  provision_state: "succeeded",
  provision_reason: "",
  last_forget: null,
  verify: verify(),
  ...overrides,
});

const planned = (name: string, overrides: Partial<PlanService> = {}): PlanService => ({
  service_id: `svc_${name}`,
  service_name: name,
  machine_id: "vps-id",
  machine_name: "vps",
  state: "planned",
  excluded_by: "",
  excluded_at: null,
  ...overrides,
});

// La clé de secours que le serveur aurait laissé passer par erreur : rien ne doit la rendre.
const leakedKey = "RECOVERY-KEY-7F3A-91C2";

const destination = (overrides: Partial<ExternalDestination> = {}): ExternalDestination =>
  ({
    id: "dst_1",
    name: "coffre",
    kind: "s3",
    endpoint: "https://s3.example.org",
    bucket: "sauvegardes",
    region: "eu-west-1",
    prefix: "",
    sftp_host_key_fp: "",
    retention,
    created_at: daysAgo(20),
    test: { state: "succeeded", reason: "", at: daysAgo(1) },
    verdict: { locked: true, scoped: null, single_machine: false, unlocked_reason: "" },
    closed: false,
    database_included: true,
    sources: [repository("vps")],
    services: [planned("nextcloud")],
    ...overrides,
    recovery_key: leakedKey,
    access_key: "AKIA-LEAKED",
  }) as ExternalDestination;

const machine = (name: string): BackupMachine => ({
  machine_id: `${name}-id`,
  machine_name: name,
  os: "Debian 12",
  arch: "amd64",
  online: true,
  restic_available: true,
  is_target: false,
  proxmox_host: false,
  proxmox_jobs_unknown: false,
  rights: [],
});

const overview = (overrides: Partial<BackupOverview> = {}): BackupOverview => ({
  sources: [],
  targets: [],
  machines: [machine("vps"), machine("nas")],
  destinations: [destination()],
  environments: [],
  ...overrides,
});

const externalProtection = (overrides: Partial<BackupProtection> = {}): BackupProtection => ({
  origin: "restic",
  id: "b1",
  name: "nextcloud",
  scope: "service",
  target_machine_id: "",
  target_machine_name: "",
  destination_id: "dst_1",
  destination_name: "coffre",
  storage: "",
  archive_storage: "",
  state: "ok",
  reason: "",
  last_at: daysAgo(1),
  last_success_at: daysAgo(1),
  next_at: null,
  schedule: "daily",
  size_bytes: null,
  added_bytes: null,
  copies: null,
  retention,
  path: null,
  parts: [],
  runs: [],
  verify: verify(),
  trial_blocked: "",
  in_place_blocked: "",
  ...overrides,
});

const service = (overrides: Partial<BackupSource> = {}): BackupSource => ({
  key: "service:svc_nextcloud",
  kind: "service",
  name: "nextcloud",
  machine_id: "vps-id",
  machine_name: "vps",
  vmid: null,
  service_id: "svc_nextcloud",
  driver: "",
  used_by: [],
  observed_unknown: false,
  parts: [],
  protections: [],
  coverage: "",
  ...overrides,
});

const environment = (overrides: Partial<BackupEnvironment> = {}): BackupEnvironment => ({
  id: "env_1",
  name: "production",
  project_name: "cloud",
  main: true,
  backup: true,
  ...overrides,
});

function render(element: ReactElement): string {
  return renderToStaticMarkup(<MemoryRouter>{element}</MemoryRouter>);
}

function renderModal(data: BackupOverview): string {
  overviewHolder.current = data;
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={["/sauvegardes/externes/nouvelle"]}>
      <Routes>
        <Route path="/sauvegardes/externes/nouvelle" element={<ExternalDestinationModal />} />
      </Routes>
    </MemoryRouter>,
  );
}

// Les champs <input> d'une fenêtre, un par balise.
function inputsOf(markup: string): string[] {
  return markup.match(/<input[^>]*>/g) ?? [];
}

describe("Sauvegardes : destination S3 (T09-06)", () => {
  // R-E3-4, R-E3-5 : la clé de secours. Les tests de sécurité d'abord.
  it("R-E3-5 : rouverte, la destination ne rend aucun champ de clé ni d'identifiant (zéro valeur, zéro bouton)", () => {
    const markup = render(<ExternalDestinationsSection overview={overview()} />);
    expect(markup).toContain("coffre");
    // Ni dans le texte, ni dans un attribut.
    expect(markup).not.toContain(leakedKey);
    expect(markup).not.toContain("AKIA-LEAKED");
    expect(markup).not.toMatch(/backup\.external_recovery/);
    expect(markup).not.toContain("backup.external_access_key");
    expect(markup).not.toContain("backup.external_secret_key");
    expect(inputsOf(markup).filter((input) => !input.includes('type="checkbox"'))).toEqual([]);
  });

  it("R-E3-5 : les identifiants se saisissent dans un champ masqué, jamais pré-remplis à la modification", () => {
    const markup = renderModal(overview());
    const credentials = inputsOf(markup).filter((input) => /id="external-(access|secret)-/.test(input));
    // Une clé d'accès et une clé secrète par machine source possible.
    expect(credentials).toHaveLength(4);
    for (const input of credentials) {
      expect(input).toContain('type="password"');
      expect(input).toContain('value=""');
      expect(input).toContain('autoComplete="new-password"');
    }
    expect(markup).toContain("backup.external_provider_setup");
  });

  it("R-E3-4 : la fenêtre ne se ferme qu'après « Je l'ai gardée »", () => {
    const markup = render(<RecoveryKeyDialog destinationName="coffre" recoveryKey={leakedKey} onKept={() => {}} />);
    // Ni croix ni « Annuler » : Échap et la croix passent par la même demande, coupée.
    expect(markup).not.toContain("modal.close");
    expect(markup).not.toContain("modal.cancel");
    expect(markup).toContain("backup.external_recovery_kept");
  });

  it("R-E3-4 : la clé de secours s'affiche une seule fois, avec « Copier » et « Télécharger »", () => {
    const markup = render(<RecoveryKeyDialog destinationName="coffre" recoveryKey={leakedKey} onKept={() => {}} />);
    expect(markup).toContain(leakedKey);
    expect(markup).toContain("machine.copy");
    expect(markup).toContain("backup.external_recovery_download");
    // Montrée dans la fenêtre, jamais portée par une adresse.
    expect(markup).not.toMatch(new RegExp(`(href|src|download)="[^"]*${leakedKey}`));
  });

  // R-SAUV-1, R-E3-18 : le plan et la case par environnement.
  it("R-SAUV-1 : chaque service du plan est coché d'avance, « sorti du plan » dit qui et quand", () => {
    const excludedAt = daysAgo(2);
    const markup = render(
      <ExternalDestinationsSection
        overview={overview({ destinations: [destination({ services: [planned("nextcloud"), planned("gitea", { state: "excluded", excluded_by: "lucas", excluded_at: excludedAt })] })] })}
      />,
    );
    const boxes = inputsOf(markup).filter((input) => input.includes('type="checkbox"'));
    // La base de Kagu d'abord, puis un service par ligne.
    expect(boxes).toHaveLength(3);
    expect(boxes[0]).toContain('checked=""');
    expect(boxes[1]).toContain('checked=""');
    expect(boxes[2]).not.toContain("checked");
    expect(markup).toContain(`backup.external_excluded lucas ${ago(t, excludedAt, Date.now())}`);
  });

  it("R-E3-2 : la base de Kagu est la première ligne du plan, cochée d'avance ; décochée, elle dit « sortie du plan »", () => {
    const first = render(<ExternalDestinationsSection overview={overview()} />);
    const plan = first.slice(first.indexOf("backup.external_plan_text"));
    expect(plan.slice(0, plan.indexOf("</div>", plan.indexOf("backup-path-line")))).toContain("backup.external_database ProductName");
    expect(inputsOf(first).filter((input) => input.includes('type="checkbox"'))[0]).toContain('checked=""');
    expect(first).not.toContain("backup.external_database_off<");

    const off = render(<ExternalDestinationsSection overview={overview({ destinations: [destination({ database_included: false })] })} />);
    expect(inputsOf(off).filter((input) => input.includes('type="checkbox"'))[0]).not.toContain("checked");
    expect(off).toContain("backup.external_database_off");
  });

  it("R-E3-2 : cocher ou décocher la base se confirme d'un clic (niveau 3), sans mot de passe", () => {
    const off = render(<PlanToggleDialog destination={{ id: "dst_1", name: "coffre" }} database={true} onClose={() => {}} />);
    expect(off).toContain("backup.external_database_off_confirm");
    expect(off).toContain("backup.external_exclude");
    const on = render(<PlanToggleDialog destination={{ id: "dst_1", name: "coffre" }} database={false} onClose={() => {}} />);
    expect(on).toContain("backup.external_database_on_confirm");
    expect(on).toContain("backup.external_include");
    expect(off).not.toContain('id="reauth-password"');
  });

  it("R-E3-18 : chaque environnement a sa case « Sauvegarder cet environnement », cochée par défaut", () => {
    const markup = render(<EnvironmentsSection environments={[environment(), environment({ id: "env_2", project_name: "wiki", name: "production" })]} />);
    const boxes = inputsOf(markup).filter((input) => input.includes('type="checkbox"'));
    expect(boxes).toHaveLength(2);
    for (const box of boxes) {
      expect(box).toContain('checked=""');
    }
    expect(markup.match(/backup\.external_environment_backup/g)).toHaveLength(2);
    // Un seul environnement par projet : son nom ne se dit pas (R-OBJ-10).
    expect(markup).not.toContain("production");
  });

  it("R-E3-18 : décocher demande la confirmation de niveau 3 (ConfirmGesture) et dit que les sauvegardes déjà faites restent", () => {
    const markup = render(<EnvironmentOffDialog environment={environment()} onClose={() => {}} />);
    expect(markup).toContain("backup.external_environment_off_confirm cloud");
    expect(markup).toContain("backup.external_environment_off");
    // Niveau 3 : un clic confirme, sans redemande du mot de passe (niveau 4).
    expect(markup).not.toContain('id="reauth-password"');
  });

  it("R-E3-18 : une seule machine, pas de colonne « machine » (R-OBJ-10)", () => {
    const one = render(<ExternalDestinationsSection overview={overview()} />);
    expect(one).toContain("depots/vps");
    expect(one).not.toContain("<b>vps</b>");
    expect(one).not.toContain('<span class="secondary">vps</span>');

    const two = render(<ExternalDestinationsSection overview={overview({ destinations: [destination({ sources: [repository("vps"), repository("nas")] })] })} />);
    expect(two).toContain("<b>vps</b>");
    expect(two).toContain("<b>nas</b>");
    expect(two).toContain('<span class="secondary">vps</span>');
  });

  // R-E3-10 : les pastilles.
  it("R-E3-10 : un service sans sauvegarde porte service.no_backup, avec « Ajouter une destination » ou « Remettre dans le plan »", () => {
    const lonely = render(<SourceCard source={service({ coverage: "no_backup" })} overview={overview({ destinations: [] })} />);
    expect(lonely).toContain("service.no_backup");
    expect(lonely).toContain("backup.external_add");
    expect(lonely).toContain('href="/sauvegardes/externes/nouvelle"');

    const excluded = destination({ services: [planned("nextcloud", { state: "excluded", excluded_by: "lucas", excluded_at: daysAgo(1) })] });
    const out = render(<SourceCard source={service({ coverage: "no_backup" })} overview={overview({ destinations: [excluded] })} />);
    expect(out).toContain("service.no_backup");
    expect(out).toContain("backup.external_include");
    expect(out).not.toContain("backup.external_add");
  });

  it("R-E3-10 : un environnement décoché porte backup.env_off, sans couleur d'alerte", () => {
    const markup = render(<SourceCard source={service({ coverage: "env_off" })} overview={overview()} />);
    const pill = markup.match(/<span class="pill ([^"]*)"[^>]*><span class="pill-label">backup\.env_off<\/span>/);
    expect(pill?.[1]).toContain("pill-neutral");
    expect(markup).not.toContain("service.no_backup");
    expect(markup).not.toContain("backup.external_include");
  });

  // R-E3-19, R-SAUV-10 : la vérification.
  it("R-E3-19 : la ligne du dépôt dit « vérifiée il y a 3 jours » depuis la dernière réussite de la source", () => {
    const success = daysAgo(3);
    const markup = render(<ExternalDestinationsSection overview={overview({ destinations: [destination({ sources: [repository("vps", { verify: verify({ state: "succeeded", success_at: success, at: success }) })] })] })} />);
    expect(markup).toContain(`backup.external_verified ${ago(t, success, Date.now())}`);

    const never = render(<ExternalDestinationsSection overview={overview()} />);
    expect(never).toContain("backup.external_never_verified");
  });

  it("R-SAUV-10 : sans vérification réussie, la ligne passe en attention à 14 jours et en danger à 30 (une seule définition : l'API la rend)", () => {
    const toneOf = (repo: ExternalSource) => {
      const markup = render(<ExternalDestinationsSection overview={overview({ destinations: [destination({ sources: [repo] })] })} />);
      return markup.match(/<span class="pill ([^"]*)"[^>]*><span class="pill-label">backup\.external_(?:verified|never_verified)/)?.[1] ?? "";
    };
    // L'écran suit stale tel quel, quelle que soit la date : il ne recompte pas les jours.
    expect(toneOf(repository("vps", { verify: verify({ success_at: daysAgo(40), stale: false }) }))).toContain("pill-ok");
    expect(toneOf(repository("vps", { verify: verify({ success_at: daysAgo(2), stale: true }) }))).toContain("pill-warn");
    expect(toneOf(repository("vps", { verify: verify({ stale: true }) }))).toContain("pill-warn");
    expect(toneOf(repository("vps"))).toContain("pill-neutral");
  });

  it("R-E3-19 : « Vérifier maintenant » existe pour un dépôt externe sans proposer de ré-enrôler une cible", () => {
    const source = service({ protections: [externalProtection({ verify: verify({ right: "missing" }) })] });
    const markup = render(<SourceCard source={source} overview={overview()} />);
    const menu = markup.match(/data-menu="([^"]*)"/)?.[1] ?? "";
    expect(menu.split("|")).toEqual(["backup.run_now", "backup.verify_now", "backup.trial", "backup.restore_in_place"]);
    // Le droit qui manque est celui de la source, sur la source : aucune cible.
    expect(markup).toContain('data-fix-right="restic.produce"');
    expect(markup).toContain('data-fix-machine="vps-id"');
    expect(markup).not.toContain("restic.verify");
    expect(markup).not.toContain("backup.make_target");
    // La destination prend la place de la cible sur le trajet.
    expect(markup).toContain("coffre");
    expect(markup).toContain("backup.external_flow_sub");
  });

  // R-E3-7 : l'échec.
  it("R-E3-7 : un échec de sauvegarde externe se lit sur la carte du service, la raison fermée traduite par le catalogue", () => {
    const source = service({ protections: [externalProtection({ state: "failed", reason: "restic.destination_not_tested" })] });
    const markup = render(<SourceCard source={source} overview={overview()} />);
    expect(markup).toContain("backup.status_protection_failed");
    expect(markup).toContain("restic.destination_not_tested");
    expect(markup).not.toContain("backup.reason_unreported");
  });

  // Suppression d'une destination.
  it("Supprimer une destination : le plan de suppression liste les services sans sauvegarde et le dépôt qui reste chez le fournisseur ; il faut taper le nom", () => {
    const markup = render(<DeleteDestinationDialog destination={destination()} onClose={() => {}} />);
    expect(markup).toContain("deletion.kind_external_backups");
    expect(markup).toContain("deletion.kind_external_repositories_one");
    expect(markup).toContain("backup.external_delete_name coffre");
    expect(markup).toContain('id="confirm-name"');
    // Le nom pas encore tapé, le bouton attend.
    expect(markup).toMatch(/<button[^>]*disabled=""[^>]*>backup\.external_delete<\/button>/);
  });
});
