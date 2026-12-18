import { expect, test } from "vitest";

import type { ActionsResponse, ActionRun, AgentMigration, AgentUpdateOffer, AgentUpdatePlan, RunLine } from "./actions";
import type { APITokensState } from "./apiTokens";
import type { AlertResponse, AlertsResponse, ChannelsResponse, MutesResponse } from "./alerts";
import type { AuditForwarding, AuditResponse } from "./audit";
import type { AttentionGroup, AttentionLine, AttentionResponse } from "./attention";
import type { ModelAdds } from "./catalog";
import type { FirstStepLine, FirstStepsResponse } from "./firstSteps";
import type {
  BackupDestination,
  BackupEnvironment,
  BackupForget,
  BackupKeyring,
  BackupMachine,
  BackupMachineRight,
  BackupOverview,
  BackupPath,
  BackupPlan,
  BackupPartResult,
  BackupProtection,
  BackupRetention,
  BackupSource,
  BackupSourcePart,
  BackupTarget,
  BackupVerify,
  Backups,
  ExternalDestination,
  ExternalSource,
  ExternalTest,
  ExternalVerdict,
  PlanService,
  ResticRun,
  RetentionFloor,
} from "./backups";
import type { AuthState } from "./auth";
import type { RefusalFix } from "./client";
import type { ContainerResponse, ContainersResponse } from "./containers";
import type { Counts } from "./counts";
import type { Firewall, FirewallCounts, FirewallDetail, FirewallFlowsResponse, FirewallInterfacesResponse, FirewallLeasesResponse, FirewallRulesResponse, FirewallsResponse, FlowEndpoint, FlowRule } from "./firewalls";
import type { DeletionCount, DeletionPlan } from "./deletion";
import type {
  AddressLine,
  DeclaredServiceDetail,
  DeclaredServicesResponse,
  DeployPlan,
  GapsResponse,
  ProjectsResponse,
  ProposalResponse,
  SecretVariable,
  ServiceRelease,
  ServiceReleasesResponse,
  ServiceVariablesResponse,
  VersionChange,
} from "./directory";
import type { JobResponse, JobsResponse } from "./jobs";
import type { Account, Agent, AgentAnchors, AgentRights, AnchorKind, Capability, GroupRight, JoinGroup, JoinOffer, JoinSet, Machine, MachineHost, MachineSheet, MachineRole, MachinesResponse, PolicyRefusal, ProxyInstall, ReportedCapability, RightFit, RightsGroup, SetLine } from "./machines";
import type { MachineStorage, PhysicalDisk, StoragePool } from "./storage";
import type { AppliesResponse, Apply } from "./manifest";
import type { MCPCheck } from "./mcpCheck";
import type { LinkCreated, LinkEnd, ServiceLinksResponse } from "./links";
import type { MapBox, MapEntry, MapFirewall, MapLane, MapLink, MapService, MapTunnel, MapZone, NetworkMap, NetworkResponse } from "./network";
import type { ProbeResponse, ProbesResponse } from "./probes";
import type { BackupGrant, ProxmoxCluster, ProxmoxHost, ProxmoxMember, ProxmoxSummary } from "./proxmox";
import type { SSHMatrixResponse, SSHReport } from "./sshkeys";
import type { SystemdReport } from "./systemd";
import type { Current, HistoryResponse, ResourcesResponse } from "./resources";
import type { Session } from "./session";
import type { Declaration, DeclarationField, DeclarationFile, VerbRequest, VerbRequestsResponse } from "./verbRequests";
import type { Incident, IncidentsResponse, PublicStatus, StatusComponent, StatusComponentsResponse } from "./status";
import type { Step } from "../lib/steps";

// Le contrat de l'API est écrit deux fois : en Go (les balises json) et ici
// (les types de api/*.ts). Les réponses figées par les goldens du serveur
// (internal/edge/server/testdata) font foi : ce test les relit et compare leurs
// clés à la description de chaque type. tsc vérifie que la description a
// exactement les clés du type, optionnelles comprises ; vitest, que le
// golden a exactement les clés de la description.

type Scalar = string | number | boolean | null | undefined;

// Un objet décrit : son nom pour le message, et une description par clé.
interface Shape<T> {
  name: string;
  fields: Record<string, Field>;
  // Fantôme : relie la description à son type, pour que tsc compare.
  readonly described?: T;
}

// Un dictionnaire (Record<string, …>) : ses clés sont des données, seules ses
// valeurs se décrivent.
interface Dictionary {
  dictionaryOf: Spec;
}

// Ce qu'une valeur porte : rien à décrire pour un scalaire ou une liste de
// scalaires ; un objet, une liste d'objets ou un dictionnaire ont la leur.
type Spec = "value" | Shape<unknown> | Dictionary;

// Une clé que le serveur peut omettre (omitempty).
interface Optional {
  optional: Spec;
}

type Field = Spec | Optional;

type SpecOf<V> = [NonNullable<V>] extends [Scalar]
  ? "value"
  : [NonNullable<V>] extends [readonly (infer Item)[]]
    ? [NonNullable<Item>] extends [Scalar]
      ? "value"
      : Shape<NonNullable<Item>>
    : string extends keyof NonNullable<V>
      ? Dictionary
      : Shape<NonNullable<V>>;

// Une clé optionnelle du type s'écrit optional(…), une clé obligatoire non.
type FieldsOf<T> = {
  [K in keyof T]-?: {} extends Pick<T, K> ? { optional: SpecOf<T[K]> } : SpecOf<T[K]>;
};

function shape<T>(name: string, fields: FieldsOf<NoInfer<T>>): Shape<T> {
  return { name, fields: fields as Record<string, Field> };
}

function optional<S extends Spec>(spec: S): { optional: S } {
  return { optional: spec };
}

function dictionaryOf(spec: Spec): Dictionary {
  return { dictionaryOf: spec };
}

const value = "value";

// Les briques partagées, de la plus petite à la plus grande.

const lifecycle = shape<NonNullable<Machine["lifecycle"]>>("Lifecycle", {
  status: value,
  product: value,
  product_url: value,
  cycle: value,
  eol_from: value,
  latest: value,
  newer: shape("NewerCycle", { cycle: value, latest: value, eol_from: value }),
  fetched_at: value,
  is_stale: value,
});

const capability = shape<Capability>("Capability", { name: value, paths: value });
const declarationFile = shape<DeclarationFile>("DeclarationFile", {
  unit: value,
  name: value,
  path: value,
  change: value,
  before: value,
  after: value,
  refs: value,
});
const modelAdds = shape<ModelAdds>("ModelAdds", {
  units: shape("AddedUnit", { name: value, image: value, version: value }),
  memory: optional(shape("AddedMemory", { needed: value, lowest_free: value, level: value })),
  disk: optional(shape("AddedDisk", { needed: value, free: value, blocked: value, reason: value })),
  folders: value,
  ports: shape("AddedPort", { published: value, target: value }),
  address: optional(shape("AddedAddress", { kind: value, url: value, port: value })),
  backup: shape("AddedBackup", { state: value }),
  variables: shape("AddedVariables", { drawn: value, asked: value }),
  refusal: value,
});
const declarationField = shape<DeclarationField>("DeclarationField", { field: value, before: value, after: value, before_cut: optional(value), after_cut: optional(value) });
const reportedCapability = shape<ReportedCapability>("ReportedCapability", { name: value, paths: value, unavailable: value, until: value });
const refusalFix = shape<RefusalFix>("RefusalFix", { right: optional(value), machine: optional(value), command: optional(value), exact: optional(value) });

const machineFields: FieldsOf<Machine> = {
  id: value,
  name: value,
  hostname: value,
  address: value,
  os: value,
  arch: value,
  online: value,
  presence: value,
  report_rejected: value,
  update_last: value,
  last_seen_at: value,
  agent: shape<Agent>("Agent", {
    id: value,
    version: value,
    enrolled_at: value,
    revoked_at: value,
    capabilities: reportedCapability,
    reported_at: value,
    requested: capability,
    server_key_fingerprint: value,
    key_fingerprint: value,
    capabilities_differ: value,
    run_as: shape<Account>("Account", { uid: value, name: value }),
    rollback_capable: value,
    anchors: shape<AgentAnchors>("AgentAnchors", {
      reported: value,
      kinds: shape<AnchorKind>("AnchorKind", { name: value, right: value, max: value, state: value, values: value }),
    }),
    policy_source: value,
    policy_digest: value,
    policy_refusal: shape<PolicyRefusal>("PolicyRefusal", { reason: value, detail: value, fix_line: value }),
    migrate_line: value,
    behind: value,
    missing_kinds: value,
    rights: shape<AgentRights>("AgentRights", {
      set: value,
      set_lines: shape<SetLine>("SetLine", { set: value, line: value }),
      root_here: value,
      root_equivalent: value,
      groups: shape<RightsGroup>("RightsGroup", {
        name: value,
        state: value,
        until: value,
        worth_root: value,
        host_terminal: value,
        rights: shape<GroupRight>("GroupRight", { name: value, paths: value, state: value, until: value }),
        grant_line: value,
        request_right: value,
        revoke_line: value,
      }),
      prepare_line: value,
    }),
    fit: dictionaryOf(shape<RightFit>("RightFit", { state: value, reason: value })),
  }),
  lifecycle: optional(lifecycle),
  security_pending: value,
  roles: shape<MachineRole>("MachineRole", { name: value, version: value }),
  role: value,
  modules: value,
  base_domain: value,
  public_name: value,
  kind: value,
  kind_override: value,
  host: shape<MachineHost>("MachineHost", { machine_id: value, machine_name: value, node: value, source: value }),
  proxmox: shape<ProxmoxSummary>("ProxmoxSummary", {
    declared: value,
    guests: value,
    last_error: value,
    backup_blind: value,
    node: value,
    cluster: shape<ProxmoxCluster>("ProxmoxCluster", { id: value, name: value }),
    guest_list: shape<ProxmoxMember>("ProxmoxMember", {
      vmid: value,
      kind: value,
      name: value,
      status: value,
      template: value,
      node: value,
      cpus: value,
      max_memory: value,
      max_disk: value,
      linked_machine_id: value,
    }),
    hosted: shape<NonNullable<ProxmoxSummary["hosted"]>>("ProxmoxHosted", {
      host_machine_id: value,
      host_machine_name: value,
      node: value,
      vmid: value,
      kind: value,
      name: value,
      status: value,
      cpus: value,
      max_memory: value,
      max_disk: value,
      last_backup_at: value,
      last_backup_bytes: value,
      backup_unknown: value,
    }),
  }),
};

const machine = shape<Machine>("Machine", machineFields);

// La fiche : la machine, et la frise de son arrivée (R-B1-11).
const machineSheet = shape<MachineSheet>("MachineSheet", {
  ...machineFields,
  arrival: shape<Step>("Step", { key: value, state: value, detail: optional(value), at: value }),
  proxy_install: shape<ProxyInstall>("ProxyInstall", { offered: value, reason: value, environment_id: value }),
});

const machineStorage = shape<MachineStorage>("MachineStorage", {
  disks: shape<PhysicalDisk>("PhysicalDisk", { name: value, model: value, size: value, media: value, removable: value }),
  pools: shape<StoragePool>("StoragePool", { name: value, kind: value, level: value, state: value, size: value, members: value }),
});

const machines = shape<MachinesResponse>("MachinesResponse", {
  machines: machine,
  pending: shape("PendingToken", { id: value, name: value, masked: value, expires_at: value, reenroll: value }),
  join: shape<JoinOffer>("JoinOffer", {
    ready: value,
    domain_line: value,
    sets: shape<JoinSet>("JoinSet", { set: value, groups: shape<JoinGroup>("JoinGroup", { name: value, rights: value }) }),
  }),
});

type ContainerJSON = ContainersResponse["containers"][number];
type EngineJSON = ContainersResponse["engines"][number];

const engine = shape<EngineJSON>("Engine", {
  machine_id: value,
  present: value,
  reason: value,
  version: value,
  api_version: value,
  checked_at: value,
});

const container = shape<ContainerJSON>("Container", {
  id: value,
  machine_id: value,
  machine_name: value,
  kind: value,
  name: value,
  group: value,
  container_id: value,
  image: value,
  image_id: value,
  image_short_name: value,
  image_is_database: value,
  compose_service: value,
  compose_dir: value,
  compose_file: value,
  update_policy: value,
  declared_service_id: value,
  image_check: shape("ImageCheck", {
    checked_at: value,
    outcome: value,
    local_digest: value,
    remote_digest: value,
    newer_tag: value,
    newer_digest: value,
    kind: value,
    target: value,
    command: value,
  }),
  lifecycle: optional(lifecycle),
  state: value,
  observed: value,
  machine_last_seen_at: value,
  exit_code: value,
  oom_killed: value,
  killed: value,
  stop_requested: value,
  health: value,
  restart_count: value,
  ports: shape("Port", { ip: value, host_port: value, container_port: value, protocol: value }),
  network_mode: value,
  privileged: value,
  networks: shape("Attachment", { network_id: value, name: value, ip: value, aliases: value }),
  depends_on: shape("Dependency", { name: value, source: value }),
  exposure: shape("Finding", { kind: value, level: value, port: optional(value), protocol: optional(value) }),
  created_at: value,
  started_at: value,
  finished_at: value,
  first_seen_at: value,
  last_seen_at: value,
  archived_at: value,
  current: shape("ContainerSample", { sampled_at: value, cpu_percent: value, mem_used: value, mem_limit: value }),
});

const containers = shape<ContainersResponse>("ContainersResponse", { containers: container, engines: engine });

const containerResponse = shape<ContainerResponse>("ContainerResponse", {
  container,
  engine,
  transitions: shape("Transition", {
    id: value,
    at: value,
    action: value,
    previous_state: value,
    new_state: value,
    previous_health: value,
    new_health: value,
    exit_code: value,
    oom_killed: value,
    killed: value,
    stop_requested: value,
    replayed: value,
    snippet: value,
  }),
  directory: shape("ContainerDirectory", {
    declared: value,
    service_id: value,
    service_name: value,
    unit_id: value,
    unit_name: value,
    match_level: value,
    weak: value,
    key_kind: value,
    key_value: value,
    ignored: value,
    label_service: value,
    label_unit: value,
    label_problem: value,
    label_machine_name: value,
  }),
});

const linkEnd = shape<LinkEnd>("LinkEnd", {
  machine_id: value,
  machine_name: value,
  key: value,
  kind: value,
  label: value,
  service_id: value,
  service_name: value,
  unit_name: value,
  container_id: value,
});

const mapService = shape<MapService>("MapService", { id: value, label: value, kind: value, state: value, replicas: value, container_id: value, service_id: value });
const mapBox = shape<MapBox>("MapBox", {
  id: value,
  machine_id: value,
  name: value,
  kind: value,
  vmid: value,
  node: value,
  managed: value,
  online: value,
  presence: value,
  guest_status: value,
  address: value,
  zone_id: value,
  services: mapService,
  host_id: value,
  guest_count: value,
  folded: value,
  worst: value,
});

const networkMap = shape<NetworkMap>("NetworkMap", {
  zones: shape<MapZone>("MapZone", { id: value, name: value, source: value, cidr: value, vlan: value, tone: value }),
  outside: mapBox,
  home: shape<MapLane>("MapLane", { zone_id: value, boxes: mapBox }),
  empty_zones: value,
  folding: value,
  firewalls: shape<MapFirewall>("MapFirewall", {
    id: value,
    name: value,
    interfaces: shape("MapInterface", { name: value, device: value, role: value, cidr: value, up: value, zone_id: value, wan: value, tunnel: value }),
  }),
  tunnels: shape<MapTunnel>("MapTunnel", { id: value, label: value, proof: value, outside: value, service: value, firewall: value, interface: value }),
  entries: shape<MapEntry>("MapEntry", { to: value, ports: value, observed: value }),
  links: shape<MapLink>("MapLink", {
    id: value,
    from: value,
    to: value,
    nature: value,
    proof: value,
    signal: value,
    port: value,
    stale: value,
    proposed: value,
    first_seen_at: value,
    last_seen_at: value,
  }),
});

const serviceLinks = shape<ServiceLinksResponse>("ServiceLinksResponse", {
  links: shape("ServiceLink", {
    id: value,
    direction: value,
    nature: value,
    proof: value,
    signal: value,
    port: value,
    first_seen_at: value,
    last_seen_at: value,
    stale: value,
    removable: value,
    proposed: value,
    dismissed: value,
    self: linkEnd,
    peer: linkEnd,
  }),
  environment: shape("EnvironmentRight", { machine_id: value, right: value }),
});

const network = shape<NetworkResponse>("NetworkResponse", {
  machine_id: value,
  machine_name: value,
  online: value,
  engine,
  containers: container,
  groups: shape("Group", { network_id: value, name: value, internal: value, members: value }),
  edges: shape("Edge", { from: value, to: value, kind: value, port: optional(value), protocol: optional(value), link_id: optional(value), nature: optional(value), proof: optional(value), signal: optional(value), stale: optional(value) }),
});

const sshReport = shape<SSHReport>("SSHReport", {
  machine_id: value,
  machine_name: value,
  reported_at: value,
  truncated: value,
  accounts: shape("SSHAccount", {
    name: value,
    uid: value,
    state: value,
    truncated: value,
    ignored: value,
    keys: shape("SSHKey", { file: value, fingerprint: value, type: value, bits: value, comment: value, options: value, recognized: value }),
  }),
});

const systemdReport = shape<SystemdReport>("SystemdReport", {
  machine_id: value,
  machine_name: value,
  reported_at: value,
  available: value,
  reason: value,
  truncated: value,
  units: shape("SystemdUnit", {
    name: value,
    load: value,
    active: value,
    sub: value,
    declared: shape("DeclaredUnitRef", { service_id: value, service_name: value, unit_id: value }),
  }),
});

const proxmoxHost = shape<ProxmoxHost>("ProxmoxHost", {
  api_url: value,
  token_id_hint: value,
  pin: value,
  node: value,
  version: value,
  verified_at: value,
  last_read_at: value,
  last_error: value,
  backup_blind_storages: value,
  backup_grant: shape<BackupGrant>("BackupGrant", { privileges: value, role: value, commands: value }),
  guests: shape("ProxmoxGuest", {
    vmid: value,
    kind: value,
    name: value,
    status: value,
    template: value,
    node: value,
    cpus: value,
    max_memory: value,
    max_disk: value,
    linked_machine_id: value,
    last_backup_at: value,
    last_backup_bytes: value,
    last_backup_storage: value,
    backup_unknown: value,
    own_snapshots: value,
  }),
  storages: shape("ProxmoxStorage", { node: value, name: value, type: value, total: value, used: value, avail: value, content: value, active: value }),
});

type ProbeJSON = ProbesResponse["probes"][number];
type ProbeDayJSON = ProbeResponse["days"][number];

const probe = shape<ProbeJSON>("Probe", {
  id: value,
  name: value,
  kind: value,
  target: value,
  machine_id: value,
  machine_name: value,
  machine_online: value,
  service_id: value,
  service_name: value,
  service_machine_name: value,
  status: value,
  interval_seconds: value,
  timeout_seconds: value,
  failure_threshold: value,
  recovery_threshold: value,
  method: value,
  expected_status: value,
  expected_body: value,
  follow_redirects: value,
  tls: value,
  last_checked_at: value,
  last_duration_ms: value,
  last_code: value,
  last_reason: value,
  certificate: shape("Certificate", {
    subject: value,
    issuer: value,
    not_before: value,
    not_after: value,
    fingerprint: value,
    chain_valid: value,
    hostname_match: value,
    ocsp: value,
  }),
  created_at: value,
  fix: refusalFix,
});

const probeDay = shape<ProbeDayJSON>("ProbeDay", { day: value, total: value, success: value, degraded: value, duration_ms: value });

const probes = shape<ProbesResponse>("ProbesResponse", { probes: probe, days: dictionaryOf(probeDay) });

const probeResponse = shape<ProbeResponse>("ProbeResponse", {
  probe,
  uptime: shape("ProbeUptime", { window: value, total: value, success: value }),
  days: probeDay,
  results: shape("ProbeResult", { checked_at: value, outcome: value, duration_ms: value, code: value, reason: value }),
});

type JobJSON = JobsResponse["jobs"][number];

const job = shape<JobJSON>("Job", {
  id: value,
  name: value,
  machine_id: value,
  machine_name: value,
  status: value,
  interval_seconds: value,
  grace_seconds: value,
  last_ping_at: value,
  next_deadline_at: value,
  run_started_at: value,
  last_exit_code: value,
  last_duration_ms: value,
  created_at: value,
});

const jobs = shape<JobsResponse>("JobsResponse", { jobs: job });

const jobResponse = shape<JobResponse>("JobResponse", {
  job,
  ping_url: value,
  url_local: value,
  url_suggestion: value,
  snippets: shape("Snippet", { key: value, code: value }),
  runs: shape("Run", { id: value, started_at: value, completed_at: value, duration_ms: value, exit_code: value, outcome: value, payload: value }),
  pings: shape("Ping", { id: value, kind: value, exit_code: value, source: value, method: value, received_at: value }),
});

type ReadingJSON = HistoryResponse["points"][number];

const reading = shape<ReadingJSON>("Reading", {
  sampled_at: value,
  cpu_percent: value,
  cpu_cores: value,
  load_1: value,
  mem_used: value,
  mem_total: value,
  zfs_cache: optional("value"),
  swap_used: value,
  swap_total: value,
  disk_used: value,
  disk_total: value,
  net_rx_per_second: value,
  net_tx_per_second: value,
  disks: optional(shape("Disk", { mount_point: value, device: value, used: value, total: value })),
});

const current = shape<Current>("Current", { machine_id: value, available: value, sample: reading });

const history = shape<HistoryResponse>("HistoryResponse", {
  machine_id: value,
  window: value,
  span_seconds: value,
  step_seconds: value,
  points: reading,
});

type AlertJSON = AlertsResponse["alerts"][number];

const alertCounts = shape<AlertsResponse["counts"]>("AlertCounts", { open: value, unacknowledged: value });

const alert = shape<AlertJSON>("Alert", {
  id: value,
  kind: value,
  severity: value,
  status: value,
  muted: value,
  object: shape("AlertObject", { kind: value, id: value, name: value }),
  machine_id: value,
  machine_name: value,
  service_id: value,
  details: shape("AlertDetails", {
    count: optional(value),
    percent: optional(value),
    window_minutes: optional(value),
    mount_point: optional(value),
    threshold: optional(value),
    exit_code: optional(value),
    reason: optional(value),
    target: optional(value),
    not_after: optional(value),
    since: optional(value),
    until: optional(value),
    bytes: optional(value),
    version: optional(value),
    log: optional(value),
    late: optional(value),
  }),
  opened_at: value,
  updated_at: value,
  resolved_at: value,
  acknowledged_at: value,
});

const alerts = shape<AlertsResponse>("AlertsResponse", { alerts: alert, counts: alertCounts });

const alertResponse = shape<AlertResponse>("AlertResponse", {
  alert,
  deliveries: shape("Delivery", {
    id: value,
    channel_id: value,
    event: value,
    status: value,
    attempts: value,
    reason: value,
    code: value,
    updated_at: value,
    next_attempt_at: value,
  }),
});

const channels = shape<ChannelsResponse>("ChannelsResponse", {
  channels: shape("Channel", {
    id: value,
    name: value,
    url: value,
    format: value,
    destination: optional(value),
    has_secret: value,
    min_severity: value,
    notify_resolve: value,
    receives_audit: value,
    categories: value,
    attach_logs: value,
    enabled: value,
    plain: value,
    created_at: value,
  }),
});

const mutes = shape<MutesResponse>("MutesResponse", {
  mutes: shape("Mute", {
    id: value,
    kind: value,
    target: shape("Mute.target", { kind: value, id: value, name: value }),
    reason: value,
    starts_at: value,
    ends_at: value,
    active: value,
    created_by_kind: value,
    created_by_name: value,
    created_by_label: value,
    created_at: value,
    announce: value,
    public_title: value,
  }),
});

const counts = shape<Counts>("Counts", {
  machines: shape("Counts.machines", { total: value, online: value }),
  projects: value,
  jobs: shape("Counts.jobs", { total: value, attention: value }),
  containers: shape("Counts.containers", { total: value, attention: value, unknown: value, updates: value }),
  probes: shape("Counts.probes", { total: value, attention: value }),
  certificates: shape("CertificateCounts", { total: value, expiring: value, expired: value, soonest_expires_at: value }),
  status: shape("Counts.status", { open_incidents: value }),
  alerts: alertCounts,
  modules: shape("ModuleState", { id: value, configured: value }),
  verb_requests: shape("Counts.verb_requests", { pending: value }),
});

type DeclaredServiceJSON = DeclaredServicesResponse["services"][number];

const unitHealth = shape<NonNullable<DeclaredServiceJSON["units"][number]["health"]>>("UnitHealth", {
  test: value,
  interval: value,
  timeout: value,
  retries: value,
  start_period: value,
});

const dataMount = shape<DeclaredServiceJSON["units"][number]["data_mounts"][number]>("DataMount", { name: value, path: value, dir: value });

const serviceUnit = shape<DeclaredServiceJSON["units"][number]>("ServiceUnit", {
  id: value,
  name: value,
  kind: value,
  image: value,
  version: value,
  digest: value,
  container_name: value,
  systemd_unit: value,
  ports: value,
  data_mounts: dataMount,
  update_policy: value,
  command: value,
  entrypoint: value,
  memory_limit_mb: value,
  env: dictionaryOf(value),
  env_help: dictionaryOf(value),
  expose: value,
  depends_on: value,
  health: unitHealth,
  observed: shape("ObservedUnit", { presence: value, load: value, active: value, sub: value, reported_at: value }),
});

const secretVariable = shape<SecretVariable>("SecretVariable", {
  name: value,
  required: value,
  birth: value,
  generator: optional(value),
  length: optional(value),
  aliases: optional(value),
  source: optional(value),
  help: optional(value),
});

const serviceVariables = shape<ServiceVariablesResponse>("ServiceVariablesResponse", {
  variables: shape("ServiceVariable", { name: value, state: value, required: value, birth: value }),
});

const declaredServiceFields = {
  id: value,
  machine_id: value,
  machine_name: value,
  name: value,
  title: value,
  nature: value,
  category: value,
  category_deduced: value,
  category_shown: value,
  origin: value,
  compose_project: value,
  public_url: value,
  declared_by: value,
  provides: value,
  units: serviceUnit,
  environment_id: value,
  project_id: value,
  variables: secretVariable,
  state: value,
  mark: value,
  adopting: value,
  model: shape<{ name: string; version: number; digest: string }>("ServiceModel", { name: value, version: value, digest: value }),
  first_account: shape<{ warning: boolean }>("FirstAccount", { warning: value }),
  created_at: value,
  updated_at: value,
} as const;

const declaredServices = shape<DeclaredServicesResponse>("DeclaredServicesResponse", {
  services: shape<DeclaredServiceJSON>("DeclaredService", declaredServiceFields),
});

const linked = shape<DeclaredServiceDetail["links"]["probes"][number]>("BoundObject", { id: value, name: value });

const addressLine = { tone: value, reason: value, todo: shape<NonNullable<AddressLine["todo"]>>("AddressTodo", { key: value, args: dictionaryOf(value) }) } as const;

const declaredService = shape<DeclaredServiceDetail>("DeclaredServiceDetail", {
  ...declaredServiceFields,
  links: shape("ServiceBindings", { probes: linked, components: linked }),
  addresses: shape<DeclaredServiceDetail["addresses"][number]>("Address", {
    id: value,
    host: value,
    path: value,
    kind: value,
    sso: value,
    noindex: value,
    basic_user: value,
    protection_pending: value,
    tone: value,
    route: shape<NonNullable<DeclaredServiceDetail["addresses"][number]["route"]>>("AddressRoute", {
      proxy: value,
      host: value,
      path: value,
      target: value,
      reason: value,
      forms: shape("AddressRouteForm", { form: value, text: value }),
      notes: shape("AddressRouteNote", { key: value, args: dictionaryOf(value) }),
    }),
    verdict: shape<NonNullable<DeclaredServiceDetail["addresses"][number]["verdict"]>>("AddressVerdict", {
      checked_at: value,
      name: shape("AddressNameLine", addressLine),
      certificate: shape("AddressCertificateLine", { ...addressLine, not_after: value }),
      answer: shape("AddressAnswerLine", { ...addressLine, code: value, received: value }),
    }),
  }),
  address_protection: shape("ProtectionOffer", { sso: value, password: value }),
  proposed_address: value,
  public_url_settlement: value,
});

const projects = shape<ProjectsResponse>("ProjectsResponse", {
  projects: shape("Project", {
    id: value,
    name: value,
    title: value,
    service_ids: value,
    environments: shape("Environment", { id: value, name: value, main: value, service_ids: value }),
    // Nul pour un projet non publié : le contrat garde la forme de la page.
    publication: shape<NonNullable<ProjectsResponse["projects"][number]["publication"]>>("ProjectPublication", {
      slug: value,
      announcement: value,
      language: value,
      public_url: value,
      published_at: value,
    }),
    created_at: value,
    updated_at: value,
  }),
  main_environment_name: value,
});

type ServiceGapJSON = GapsResponse["services"][number];
type UnitGapJSON = ServiceGapJSON["units"][number];
type UndeclaredGroupJSON = GapsResponse["undeclared"][number];

const gaps = shape<GapsResponse>("GapsResponse", {
  services: shape<ServiceGapJSON>("ServiceGap", {
    service_id: value,
    state: value,
    observed: value,
    weak: value,
    units: shape<UnitGapJSON>("UnitGap", {
      unit_id: value,
      name: value,
      kind: value,
      state: value,
      weak: value,
      containers: shape("ContainerVerdict", {
        id: value,
        name: value,
        state: value,
        image: value,
        match_level: value,
        verdict: value,
        reason: value,
      }),
    }),
  }),
  undeclared: shape<UndeclaredGroupJSON>("UndeclaredGroup", {
    machine_id: value,
    machine_name: value,
    key_kind: value,
    key_value: value,
    ignored: value,
    project: value,
    compose_service: value,
    adoptable: value,
    containers: shape("UndeclaredContainer", {
      id: value,
      name: value,
      state: value,
      image: value,
      compose_service: value,
      label_service: value,
      label_unit: value,
      label_problem: value,
    }),
  }),
});

const proposal = shape<ProposalResponse>("ProposalResponse", {
  definition: shape("ProposalResponse.definition", {
    machine_id: value,
    name: value,
    title: value,
    nature: value,
    category: value,
    origin: value,
    compose_project: value,
    public_url: value,
    provides: value,
    environment_id: value,
    units: shape("ProposedUnit", {
      id: value,
      name: value,
      image: value,
      version: value,
      digest: value,
      container_name: value,
      systemd_unit: value,
      ports: value,
      data_mounts: shape("DataMountRequest", { name: value, path: value }),
      update_policy: optional(value),
      command: optional(value),
      entrypoint: optional(value),
      memory_limit_mb: optional(value),
      env: optional(dictionaryOf(value)),
      env_help: optional(dictionaryOf(value)),
      expose: optional(value),
      depends_on: optional(value),
      health: optional(unitHealth),
    }),
  }),
});

type ManifestChangeJSON = NonNullable<Apply["changes"]>[number];

const manifestChange = shape<ManifestChangeJSON>("ManifestChange", {
  action: value,
  kind: value,
  id: value,
  name: value,
  fields: shape("ManifestFieldChange", { field: value, before: value, after: value }),
  notes: value,
  carries: shape("ManifestCarry", { what: value, count: value }),
});

const apply = shape<Apply>("Apply", {
  id: value,
  at: value,
  finished_at: value,
  actor_kind: value,
  actor_name: value,
  file_hash: value,
  file_name: value,
  prune: value,
  plan_hash: value,
  state: value,
  summary: shape("Apply.summary", { create: value, update: value, delete: value, unchanged: value }),
  done: value,
  error: value,
  error_object: value,
  warnings: optional(shape("ManifestWarning", { key: value, kind: value, name: value, value: value })),
  changes: optional(manifestChange),
});

const apiTokens = shape<APITokensState>("APITokensState", {
  tokens: shape("APIToken", {
    id: value,
    name: value,
    client: value,
    masked: value,
    scope: value,
    usage: value,
    verbs: value,
    machines: value,
    guests: value,
    environments: value,
    services: value,
    created_at: value,
    expires_at: value,
    last_used_at: value,
    narrowed_at: value,
    requests_suspended_at: value,
  }),
  machines: shape("ReachMachine", { id: value, name: value }),
  environments: shape("ReachEnvironment", { id: value, project: value, name: value }),
  services: shape("ReachService", { id: value, name: value, environment_id: value }),
  limit: value,
  lifetimes: shape("APITokensState.lifetimes", { days: value, default_days: value }),
  verbs: shape("VerbOffer", { id: value, label: value, summary: value, reverse: value, level: value, confirm: value }),
  reads: shape("ReadOffer", { id: value, label: value, summary: value }),
  env: shape("APITokensState.env", { mcp_host: value, kagu_url: value }),
  connect: shape("APITokenConnect", { usage: value, scope: value, verbs: value, days: value }),
});

const mcpCheck = shape<MCPCheck>("MCPCheck", {
  url: value,
  state: value,
  version: value,
  kagu_tools: value,
  checked_at: value,
  suggested_url: value,
});

const auth = shape<AuthState>("AuthState", {
  mode: value,
  username: value,
  header: optional(value),
  enabled_at: value,
  password_min_length: value,
  signed_in: value,
  session: optional(value),
  forward_insecure: optional(value),
  allowed_users: value,
  totp: optional(value),
  server_time: optional(value),
});

const session = shape<Session>("Session", {
  version: value,
  commit: value,
  language: value,
  languages: value,
  certificate_thresholds: shape("CertificateThresholds", { warning: value, danger: value }),
  resource_thresholds: shape("ResourceThresholds", { cpu: shape("ResourceThreshold", { attention: value, danger: value }), memory: shape("ResourceThreshold", { attention: value, danger: value }), disk: shape("ResourceThreshold", { attention: value, danger: value }) }),
  verbs: shape("SessionVerb", { id: value, route: value }),
  roles: shape("SessionRole", { id: value, capabilities: value }),
  rights: value,
  pending_line: value,
  file_reference: value,
});

type IncidentUpdateJSON = Incident["updates"][number];

const incidentUpdate = shape<IncidentUpdateJSON>("IncidentUpdate", { status: value, message: value, created_at: value });

const statusComponent = shape<StatusComponent>("StatusComponent", {
  id: value,
  project_id: value,
  name: value,
  position: value,
  implicit: value,
  frozen: value,
  members: shape("StatusMember", { kind: value, id: value, name: value, state: value, counts: value, present: value }),
  derived: value,
  effective: value,
  created_at: value,
});

const incident = shape<Incident>("Incident", {
  id: value,
  title: value,
  impact: value,
  status: value,
  starts_at: value,
  ends_at: value,
  targets: shape("Incident.targets", { kind: value, id: value, name: value }),
  components: shape("Incident.components", { id: value, name: value }),
  updates: incidentUpdate,
  created_at: value,
  updated_at: value,
  resolved_at: value,
});

type PublicIncidentJSON = PublicStatus["open"][number];

const publicIncident = shape<PublicIncidentJSON>("PublicIncident", {
  id: value,
  title: value,
  impact: value,
  status: value,
  starts_at: value,
  ends_at: value,
  components: value,
  updates: incidentUpdate,
  created_at: value,
  updated_at: value,
  resolved_at: value,
});

const publicStatus = shape<PublicStatus>("PublicStatus", {
  title: value,
  announcement: value,
  language: value,
  generated_at: value,
  global: value,
  components: shape("PublicComponent", {
    id: value,
    name: value,
    state: value,
    days: shape("StatusDay", { day: value, total: value, success: value, degraded: value }),
  }),
  open: publicIncident,
  history: publicIncident,
});

const audit = shape<AuditResponse>("AuditResponse", {
  events: shape("AuditEvent", {
    id: value,
    at: value,
    actor_kind: value,
    actor_name: value,
    actor_label: value,
    action: value,
    object_kind: value,
    object_id: value,
    object_name: value,
    details: dictionaryOf(value),
    apply_id: value,
  }),
  next_before: value,
});

const auditForwarding = shape<AuditForwarding>("AuditForwarding", { channels: value, failing: value });

const actionRun = shape<ActionRun>("ActionRun", {
  id: value,
  kind: value,
  params: dictionaryOf(value),
  machine_id: value,
  machine_name: value,
  agent_id: value,
  service_id: value,
  state: value,
  reason: value,
  seq: value,
  requested_by: value,
  requested_by_label: value,
  requested_at: value,
  not_after: value,
  finished_at: value,
  output: shape<RunLine>("RunLine", { at: value, stream: value, line: value, stripped: value }),
  fix: optional(refusalFix),
});

const actions = shape<ActionsResponse>("ActionsResponse", { runs: actionRun });

const agentUpdateOffer = shape<AgentUpdateOffer>("AgentUpdateOffer", {
  current: value,
  target: value,
  arch: value,
  available: value,
  reason: value,
});

const serviceRelease = shape<ServiceRelease>("ServiceRelease", {
  number: value,
  label: value,
  shown_label: value,
  state: value,
  image_digests: dictionaryOf(value),
  judged_by: value,
  reason: value,
  run_id: value,
  actor_kind: value,
  actor_name: value,
  compose_sha256: value,
  snapshot: dictionaryOf(value),
  requested_at: value,
  settled_at: value,
  reverts_number: value,
  pre_deploy_ran: value,
  revertible: value,
  revert_refusal: value,
  revert_data_refusal: value,
});

const deployPlan = shape<DeployPlan>("DeployPlan", {
  service_id: value,
  machine_id: value,
  machine_name: value,
  root_dir: value,
  path: value,
  deployed: value,
  right: value,
  right_reason: optional(value),
  compose: value,
  data_dirs: value,
  shared_with: value,
  missing_variables: value,
  state: value,
  service_busy: value,
  last_run: actionRun,
  rollback_capable: value,
  active_release: serviceRelease,
  latest_release: serviceRelease,
  latest_change: shape<VersionChange>("VersionChange", { unit_name: value, from_version: value, to_version: value }),
  default_label: value,
  gestures: value,
  backup_before: value,
  backup_before_failed: actionRun,
});

const serviceReleases = shape<ServiceReleasesResponse>("ServiceReleasesResponse", {
  releases: serviceRelease,
  pending_changes: value,
  failure_band: value,
  agents: shape("ServiceAgents", { tokens: value, at_the_door: value, reference: value }),
});

const backups = shape<Backups>("Backups", {
  keyring: shape<BackupKeyring>("BackupKeyring", { recipient: value, fingerprint: value, created_at: value }),
  destinations: shape<BackupDestination>("BackupDestination", {
    id: value,
    name: value,
    machine_id: value,
    machine_name: value,
    path: value,
    right: value,
    right_reason: optional(value),
    created_at: value,
  }),
  plans: shape<BackupPlan>("BackupPlan", {
    subject: value,
    name: value,
    source_kind: value,
    source_machine_id: value,
    source_machine_name: value,
    producer: value,
    selector: value,
    destination_id: value,
    keep: value,
    schedule: value,
    last_attempt_at: value,
    last_error: value,
    last_run: actionRun,
    last_targets_ok: value,
    last_targets_failed: value,
  }),
  night_hour: value,
});

const backupForget = shape<BackupForget>("BackupForget", { at: value, state: value, reason: value });

const backupRetention = shape<BackupRetention>("BackupRetention", {
  known: value,
  applied: value,
  keep_all: value,
  keep_last: value,
  keep_daily: value,
  keep_weekly: value,
  keep_monthly: value,
  keep_yearly: value,
  last_forget: backupForget,
});

const backupVerify = shape<BackupVerify>("BackupVerify", {
  state: value,
  reason: value,
  at: value,
  success_at: value,
  snapshots: value,
  files: value,
  bytes: value,
  right: value,
  right_reason: value,
  stale: value,
});

const backupProtection = shape<BackupProtection>("BackupProtection", {
  origin: value,
  id: value,
  name: value,
  scope: value,
  target_machine_id: value,
  target_machine_name: value,
  destination_id: value,
  destination_name: value,
  storage: value,
  archive_storage: value,
  state: value,
  reason: value,
  fix: optional(refusalFix),
  last_at: value,
  last_success_at: value,
  next_at: value,
  schedule: value,
  size_bytes: value,
  added_bytes: value,
  copies: value,
  retention: backupRetention,
  path: shape<BackupPath>("BackupPath", { path: value, reason: value, source_name: value, target_name: value, target_host: value, target_port: value }),
  parts: shape<BackupPartResult>("BackupPartResult", { kind: value, name: value, state: value, reason: value, bytes_added: value }),
  runs: shape<ResticRun>("ResticRun", {
    run_id: value,
    finished_at: value,
    state: value,
    reason: value,
    path: value,
    path_reason: value,
    bytes_added: value,
    duration_seconds: value,
    parts: shape<BackupPartResult>("BackupPartResult", { kind: value, name: value, state: value, reason: value, bytes_added: value }),
  }),
  trial_blocked: value,
  in_place_blocked: value,
  verify: backupVerify,
});

const backupOverview = shape<BackupOverview>("BackupOverview", {
  sources: shape<BackupSource>("BackupSource", {
    key: value,
    kind: value,
    name: value,
    machine_id: value,
    machine_name: value,
    vmid: value,
    service_id: value,
    driver: value,
    used_by: value,
    observed_unknown: value,
    parts: shape<BackupSourcePart>("BackupSourcePart", { kind: value, name: value, engine: value }),
    protections: backupProtection,
    coverage: value,
  }),
  targets: shape<BackupTarget>("BackupTarget", {
    key: value,
    kind: value,
    name: value,
    machine_id: value,
    machine_name: value,
    online: value,
    state: value,
    reason: value,
    host: value,
    port: value,
    dir: value,
    version: value,
    fingerprint: value,
    disk_total_bytes: value,
    disk_free_bytes: value,
    disk_used_bytes: value,
    backup_bytes: value,
    reported_at: value,
    retention_floor: shape<RetentionFloor>("RetentionFloor", { keep_daily: value, keep_weekly: value, keep_monthly: value }),
    node: value,
    type: value,
    holds: value,
  }),
  machines: shape<BackupMachine>("BackupMachine", {
    machine_id: value,
    machine_name: value,
    os: value,
    arch: value,
    online: value,
    restic_available: value,
    is_target: value,
    proxmox_host: value,
    proxmox_jobs_unknown: value,
    rights: shape<BackupMachineRight>("BackupMachineRight", { right: value, state: value, reason: value, path: value }),
  }),
  destinations: shape<ExternalDestination>("ExternalDestination", {
    id: value,
    name: value,
    kind: value,
    endpoint: value,
    bucket: value,
    region: value,
    prefix: value,
    sftp_host_key_fp: value,
    retention: backupRetention,
    created_at: value,
    test: shape<ExternalTest>("ExternalTest", { state: value, reason: value, at: value }),
    verdict: shape<ExternalVerdict>("ExternalVerdict", { locked: value, scoped: value, single_machine: value, unlocked_reason: value }),
    closed: value,
    database_included: value,
    sources: shape<ExternalSource>("ExternalSource", {
      machine_id: value,
      machine_name: value,
      repo_path: value,
      sftp_public_key: value,
      provisioned_at: value,
      provision_state: value,
      provision_reason: value,
      last_forget: backupForget,
      verify: backupVerify,
    }),
    services: shape<PlanService>("PlanService", {
      service_id: value,
      service_name: value,
      machine_id: value,
      machine_name: value,
      state: value,
      excluded_by: value,
      excluded_at: value,
    }),
  }),
  environments: shape<BackupEnvironment>("BackupEnvironment", { id: value, name: value, project_name: value, main: value, backup: value }),
});

const firewallFields = {
  id: value,
  name: value,
  kind: value,
  api_url: value,
  api_key_hint: value,
  pin: value,
  is_pinned: value,
  version: value,
  verified_at: value,
  last_read_at: value,
  last_error: value,
  counts: shape<FirewallCounts>("FirewallCounts", { interfaces: value, rules: value, leases: value, gateways: value }),
} as const;

const firewall = shape<Firewall>("Firewall", firewallFields);

const firewallDetail = shape<FirewallDetail>("FirewallDetail", {
  ...firewallFields,
  gateways: shape("FirewallGateway", { name: value, address: value, status: value, delay_ms: value, loss_percent: value }),
});

const firewallReading = { id: value, name: value, last_read_at: value, last_error: value } as const;

const firewallInterfaces = shape<FirewallInterfacesResponse>("FirewallInterfacesResponse", {
  ...firewallReading,
  interfaces: shape("FirewallInterface", { name: value, device: value, role: value, address: value, status: value }),
});

const firewallRules = shape<FirewallRulesResponse>("FirewallRulesResponse", {
  ...firewallReading,
  rules: shape("FirewallRule", {
    interface: value,
    action: value,
    direction: value,
    protocol: value,
    source: value,
    source_port: value,
    destination: value,
    destination_port: value,
    description: value,
    is_enabled: value,
  }),
});

const firewallLeases = shape<FirewallLeasesResponse>("FirewallLeasesResponse", {
  ...firewallReading,
  leases: shape("FirewallLease", {
    machine: shape("FirewallLeaseMachine", { id: value, name: value }),
    address: value,
    mac: value,
    hostname: value,
    interface: value,
    server: value,
    is_static: value,
    expires_at: value,
  }),
});

const flowEndpoint = shape<FlowEndpoint>("FlowEndpoint", { zone: value, object: value, except: value });

const flowRule = shape<FlowRule>("FlowRule", {
  ref: value,
  from: flowEndpoint,
  to: flowEndpoint,
  protocol: value,
  port: value,
  source_port: value,
  why: value,
  effect: value,
  is_enabled: value,
});

const firewallFlows = shape<FirewallFlowsResponse>("FirewallFlowsResponse", {
  ...firewallReading,
  zones: shape("FlowZone", { id: value, label: value, kind: value, network: value, is_up: value }),
  objects: shape("FlowObject", { id: value, kind: value, label: value, zone: value, is_negated: value }),
  rows: value,
  columns: value,
  cells: shape("FlowCell", { from: value, to: value, allowed: flowRule, denied: flowRule }),
  unplaced: flowRule,
  disabled: value,
});

const firewalls = shape<FirewallsResponse>("FirewallsResponse", { firewalls: firewall, limit: value });

const deletionCount = shape<DeletionCount>("DeletionCount", { kind: value, count: value });

const deletionPlan = shape<DeletionPlan>("DeletionPlan", {
  blocked: value,
  blockers: shape("DeletionBlocker", { kind: value, objects: shape("DeletionObject", { id: value, name: value }) }),
  removes: deletionCount,
  detaches: deletionCount,
});

// Chaque golden JSON de l'API, et le type du front qui le lit.
const contract: Record<string, Shape<unknown>> = {
  "actions.golden.json": actions,
  "agent_update_offer.golden.json": agentUpdateOffer,
  "agent_updates.golden.json": shape<AgentUpdatePlan>("AgentUpdatePlan", {
    target: value,
    imported_ahead: value,
    upgrade_line: value,
    in_progress: shape<NonNullable<AgentUpdatePlan["in_progress"]>>("AgentUpdateInProgress", {
      run_id: value,
      kind: value,
      machine_id: value,
      machine_name: value,
      requested_at: value,
    }),
    machines: shape<AgentUpdatePlan["machines"][number]>("AgentUpdatePlanEntry", {
      machine_id: value,
      name: value,
      version: value,
      target: value,
      up_to_date: value,
      behind: value,
      missing_kinds: value,
      rollback_capable: value,
      online: value,
      update_last: value,
      blocked_reason: value,
      order: value,
    }),
  }),
  "agent_migration.golden.json": shape<AgentMigration>("AgentMigration", { version: value, commands: value, root_commands: value }),
  "alert.golden.json": alertResponse,
  "alert_channels.golden.json": channels,
  "alert_mutes.golden.json": mutes,
  "alerts.golden.json": alerts,
  "api_tokens.golden.json": apiTokens,
  "attention.golden.json": shape<AttentionResponse>("AttentionResponse", {
    groups: shape<AttentionGroup>("AttentionGroup", {
      kind: value,
      lines: shape<AttentionLine>("AttentionLine", {
        kind: value,
        object: shape("AttentionObject", { type: value, id: value, name: value }),
        since: value,
        screen: value,
        alert_kind: optional(value),
        diagnosis: optional(value),
      }),
    }),
  }),
  "audit.golden.json": audit,
  "audit_forwarding.golden.json": auditForwarding,
  "backups.golden.json": backups,
  "backups_empty.golden.json": backups,
  "backups_overview.golden.json": backupOverview,
  "backups_plans.golden.json": backups,
  "backups_unavailable.golden.json": backups,
  "auth.golden.json": auth,
  "container.golden.json": containerResponse,
  "containers.golden.json": containers,
  "counts.golden.json": counts,
  "declared_service.golden.json": declaredService,
  "declared_services.golden.json": declaredServices,
  "deploy_plan.golden.json": deployPlan,
  "service_releases.golden.json": serviceReleases,
  "deploy_plan_sent.golden.json": deployPlan,
  "deploy_plan_unavailable.golden.json": deployPlan,
  "deploy_upgrade.golden.json": actionRun,
  "directory_gaps.golden.json": gaps,
  "directory_proposal.golden.json": proposal,
  "service_variables.golden.json": serviceVariables,
  "firewall.golden.json": firewallDetail,
  "firewall_interfaces.golden.json": firewallInterfaces,
  "firewall_flows.golden.json": firewallFlows,
  "firewall_leases.golden.json": firewallLeases,
  "firewall_rules.golden.json": firewallRules,
  "firewalls.golden.json": firewalls,
  "firewalls_empty.golden.json": firewalls,
  "first_steps.golden.json": shape<FirstStepsResponse>("FirstStepsResponse", {
    steps: shape<FirstStepLine>("FirstStepLine", { step: value, done: value, screen: value }),
  }),
  "history.golden.json": history,
  "history_hourly.golden.json": history,
  "job.golden.json": jobResponse,
  "jobs.golden.json": jobs,
  "local.golden.json": machineSheet,
  "local_containers.golden.json": containers,
  "local_network.golden.json": network,
  "local_resources.golden.json": current,
  "machine.golden.json": machineSheet,
  "machine_account.golden.json": machineSheet,
  "machine_delete_plan.golden.json": deletionPlan,
  "machine_containers.golden.json": containers,
  "machine_network.golden.json": network,
  "machine_probes.golden.json": probes,
  "machine_storage.golden.json": machineStorage,
  "machine_hosted.golden.json": machineSheet,
  "machine_hosting_proxmox.golden.json": machineSheet,
  "machine_role.golden.json": machineSheet,
  "machine_proxmox.golden.json": proxmoxHost,
  "machines.golden.json": machines,
  "manifest_applies.golden.json": shape<AppliesResponse>("AppliesResponse", { applies: apply }),
  "manifest_apply.golden.json": apply,
  "network.golden.json": networkMap,
  "network_big.golden.json": networkMap,
  "network_demo.golden.json": networkMap,
  "network_flat.golden.json": networkMap,
  "probe.golden.json": probeResponse,
  "probes.golden.json": probes,
  "projects.golden.json": projects,
  "remote_resources.golden.json": current,
  "resources.golden.json": shape<ResourcesResponse>("ResourcesResponse", { machines: current }),
  "session.golden.json": session,
  "ssh_keys.golden.json": shape<SSHMatrixResponse>("SSHMatrixResponse", { machines: sshReport }),
  "ssh_keys_machine.golden.json": sshReport,
  "service_links.golden.json": serviceLinks,
  "link_created.golden.json": shape<LinkCreated>("LinkCreated", { id: value }),
  "systemd_units_machine.golden.json": systemdReport,
  "proposal_systemd_unit.golden.json": proposal,
  "settings_ai_agent.golden.json": mcpCheck,
  "verb_requests.golden.json": shape<VerbRequestsResponse>("VerbRequestsResponse", {
    requests: shape<VerbRequest>("VerbRequest", {
      id: value,
      verb: value,
      object: shape("VerbRequestObject", { id: value, name: value }),
      token_name: value,
      on_behalf_of: value,
      erases: value,
      body: dictionaryOf(value),
      fields: shape("VerbRequestField", { name: value, label: value, value: value }),
      adds: modelAdds,
      declaration: shape<Declaration>("Declaration", {
        redefines: declarationField,
        safe: declarationField,
        files: declarationFile,
      }),
      created_at: value,
      expires_at: value,
    }),
  }),
  "status_component.golden.json": statusComponent,
  "status_components.golden.json": shape<StatusComponentsResponse>("StatusComponentsResponse", {
    public_url: value,
    global: value,
    pages: dictionaryOf(value),
    components: statusComponent,
  }),
  "status_incident.golden.json": incident,
  "status_incidents.golden.json": shape<IncidentsResponse>("IncidentsResponse", { incidents: incident }),
  "status_public.golden.json": publicStatus,
};

// Les autres goldens JSON que le front ne lit pas, chacun avec sa raison.
const notReadByFront: Record<string, string> = {
  "backups_runs.golden.json": "l'historique des passages des plans d'archives se lit par un jeton d'API ; la page Sauvegardes lit l'aperçu",
  "manifest_plan.golden.json": "le plan se lit par la commande apply ; l'écran ne montre que les passages",
  "verbs.golden.json": "le registre des verbes, pas une réponse de l'API ; parity.test.ts le compare aux écritures de routes.ts",
  "transitions.golden.json": "la fiche d'un conteneur reçoit ses transitions avec lui ; aucun module ne lit la route seule",
};

function isNotReadByFront(name: string): boolean {
  return name in notReadByFront;
}

function isOptional(field: Field): field is Optional {
  return typeof field === "object" && "optional" in field;
}

// compareKeys rend les écarts entre une valeur du golden et sa description,
// en descendant dans les objets, les listes et les dictionnaires.
function compareKeys(found: unknown, spec: Spec, path: string, gaps: string[]): void {
  if (spec === "value" || found === null || found === undefined) {
    return;
  }
  if (Array.isArray(found)) {
    found.forEach((item, index) => compareKeys(item, spec, `${path}[${index}]`, gaps));
    return;
  }
  if (typeof found !== "object") {
    gaps.push(`${path} : un objet attendu, le golden porte ${JSON.stringify(found)}`);
    return;
  }
  const record = found as Record<string, unknown>;
  if ("dictionaryOf" in spec) {
    for (const [key, item] of Object.entries(record)) {
      compareKeys(item, spec.dictionaryOf, `${path}.${key}`, gaps);
    }
    return;
  }
  for (const key of Object.keys(record)) {
    if (!(key in spec.fields)) {
      gaps.push(`${path} : clé \`${key}\` absente du type \`${spec.name}\``);
    }
  }
  for (const [key, field] of Object.entries(spec.fields)) {
    if (!(key in record)) {
      if (!isOptional(field)) {
        gaps.push(`${path} : clé \`${key}\` du type \`${spec.name}\` absente du golden`);
      }
      continue;
    }
    compareKeys(record[key], isOptional(field) ? field.optional : field, `${path}.${key}`, gaps);
  }
}

// Les goldens sont lus au chargement du test, hors de web/ : Vite les
// résout depuis ce fichier.
const goldens = import.meta.glob<unknown>("../../../internal/edge/server/testdata/*.golden.json", { eager: true, import: "default" });

function goldenName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

test("les goldens du serveur sont lus", () => {
  expect(Object.keys(goldens).length).toBeGreaterThan(0);
});

test("chaque golden JSON a son type, ou la raison pour laquelle le front ne le lit pas", () => {
  const names = Object.keys(goldens).map(goldenName);
  const unknown = names.filter((name) => !(name in contract) && !isNotReadByFront(name));
  expect(unknown).toEqual([]);
  const missing = Object.keys(contract).filter((name) => !names.includes(name));
  expect(missing).toEqual([]);
});

const described = Object.entries(goldens)
  .map(([path, golden]) => [goldenName(path), golden] as const)
  .filter(([name]) => name in contract);

test.each(described)("%s a les clés de son type", (name, golden) => {
  const description = contract[name];
  if (description === undefined) {
    throw new Error(`${name} sans type`);
  }
  const gaps: string[] = [];
  compareKeys(golden, description, name, gaps);
  expect(gaps).toEqual([]);
});

test("compareKeys nomme la clé en trop et la clé absente", () => {
  const described = shape<{ id: string; note?: string; tags: { name: string }[] }>("Exemple", {
    id: value,
    note: optional(value),
    tags: shape("Tag", { name: value }),
  });
  const gaps: string[] = [];
  compareKeys({ id: "a", extra: 1, tags: [{ name: "x" }, {}] }, described, "g", gaps);
  expect(gaps).toEqual(["g : clé `extra` absente du type `Exemple`", "g.tags[1] : clé `name` du type `Tag` absente du golden"]);
});
