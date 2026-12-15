// Galerie du système visuel : une page d'atelier, pas un écran de
// l'opérateur. Ses exemples (« Debian 12 », « nextcloud ») sont des
// valeurs de démonstration en dur, l'exception assumée à la règle du
// catalogue.
import { useState } from "react";

import type { Address, AddressRoute } from "../api/directory";

import { ActionButton } from "../components/ActionButton";
import { AddressVerdict } from "../components/AddressVerdict";
import { RouteToPaste } from "../components/RouteToPaste";
import { Breadcrumb } from "../components/Breadcrumb";
import { Button } from "../components/Button";
import { CheckResult } from "../components/CertificateCheck";
import { Card, CardBody, CardHeader, Empty, EmptyLine, KeyValue, Meter, Stat } from "../components/Card";
import { ConfirmInline } from "../components/ConfirmInline";
import { ConfirmGesture } from "../components/ConfirmGesture";
import { ConfirmModal } from "../components/ConfirmModal";
import { Choice } from "../components/Choice";
import { AddsList } from "../components/AddsList";
import type { ModelAdds } from "../api/catalog";
import { CommandLine } from "../components/Copy";
import { Checkbox, Checks, Field, Input, Toggle } from "../components/Field";
import { FirstSteps } from "../components/FirstSteps";
import { Glyph } from "../components/Glyph";
import { FactStrip } from "../components/FactStrip";
import { markedText as marked, type DiagnosisCapture, type DiagnosisRun, type MachineDiagnosis, type ServiceDiagnosis } from "../api/diagnosis";
import { CapturedLines } from "../components/CapturedLines";
import { MachineDiagnostic, ServiceHealth } from "../components/Diagnosis";
import { FailureExits } from "../components/FailureExits";
import { PlainText } from "../components/PlainText";
import { ExposureFindings } from "../components/ExposureFindings";
import { readDotenv, type PasteLine } from "../lib/dotenv";
import { PasteEnvModal } from "../components/PasteEnvModal";
import { ServiceFileEditor } from "../components/ServiceFileEditor";
import { VariableTable } from "../components/VariableTable";
import { Icon } from "../components/Icon";
import { LockedAction } from "../components/LockedAction";
import { MachineDomains } from "../components/MachineDomains";
import { ProposedAddress } from "../components/ProposedAddress";
import { ReleaseTimeline, RevertWindow } from "../components/ReleaseTimeline";
import { RequestRight } from "../components/RequestRight";
import { RootCommand } from "../components/RootCommand";
import { Modal, ModalCancel } from "../components/Modal";
import type { MenuAction } from "../components/MoreMenu";
import { ObjectHead } from "../components/ObjectHead";
import { PageHead } from "../components/PageHead";
import { Dot, Pill } from "../components/Pill";
import { RecognitionPill } from "../components/RecognitionPill";
import { RightPill } from "../components/RightPill";
import { RightsList } from "../components/RightsList";
import { SearchBox } from "../components/SearchBox";
import { SectionHead } from "../components/SectionHead";
import { Select } from "../components/Select";
import { DangerZone, SettingFoot, SettingRow } from "../components/SettingRow";
import { ServiceMark } from "../components/ServiceMark";
import { StatusPill } from "../components/StatusPill";
import { ChainTrail } from "../components/ChainTrail";
import { StepTrail } from "../components/StepTrail";
import { List, RowLink, RowText, RowWhen, Table } from "../components/Table";
import { Tile, TileGrid } from "../components/Tile";
import { Wizard, type WizardStep } from "../components/Wizard";
import { useForm } from "../hooks/useForm";
import { useViewMode } from "../hooks/useViewMode";
import { useI18n, usePendingLine, useT, type Translate } from "../i18n/context";
import type { DeclaredService, Project, ServiceRelease } from "../api/directory";
import type { FirstStepLine } from "../api/firstSteps";
import { searchGroups, type SearchSources } from "../lib/search";
import type { Step } from "../lib/steps";
import type { WizardMode } from "../lib/wizard";
import { ViewToggle } from "../components/ViewToggle";
import "./VisualSystem.scss";

const swatches = [
  ["bg", "#f6f6f8 · #0d0e12"],
  ["surface", "#ffffff · #15171c"],
  ["surface-2", "#f1f2f5 · #1c1f26"],
  ["line", "#e5e7ec · #262a33"],
  ["line-control", "#8a90a0 · #5f6678"],
  ["ink", "#101216 · #eef0f4"],
  ["ink-2", "#4b5160 · #b3b8c4"],
  ["muted", "#626a7c · #8b92a3"],
  ["accent", "#5b5be6 · #7c7cf0"],
  ["accent-strong", "#4545c9 · #a5a5f7"],
  ["ok", "#1f9d57 · #3ac776"],
  ["ok-ink", "#157a42 · #3ac776"],
  ["warn", "#c98200 · #f0a92a"],
  ["warn-ink", "#8f5b00 · #f0a92a"],
  ["danger", "#de4350 · #f06470"],
  ["danger-ink", "#c02a38 · #f06470"],
  ["primary", "#101216 · #eef0f4"],
] as const;

// Douze machines : au-delà de huit, le menu ouvert porte sa recherche.
const demoMachines = [
  "vps-paris-1",
  "vps-lyon-2",
  "vps-lille-1",
  "nas-maison",
  "pve-atelier",
  "pve-garage",
  "rpi-salon",
  "rpi-bureau",
  "vps-roubaix-3",
  "vps-gravelines-1",
  "backup-froid",
  "lab-test",
];

// Les trois états d'un verdict d'adresse : bon, à faire (nom ailleurs, avec sa
// phrase), mauvais (nom qui ne résout pas, le reste pas essayé).
const checkedAt = "2026-11-30T12:00:00Z";
const okLine = { tone: "ok", reason: "", todo: null } as const;
const idleLine = { tone: "idle", reason: "", todo: null } as const;
const addressSamples: Address[] = [
  {
    id: "adr_good", host: "wiki.example.org", path: "/", kind: "checked", sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "ok",
    route: null,
    verdict: { checked_at: checkedAt, name: okLine, certificate: { ...okLine, not_after: "2027-03-01T00:00:00Z" }, answer: { ...okLine, code: 200, received: "" } },
  },
  {
    id: "adr_todo", host: "blog.example.org", path: "/", kind: "checked", sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "warn",
    route: null,
    verdict: {
      checked_at: checkedAt,
      name: { tone: "warn", reason: "elsewhere", todo: { key: "address.todo_elsewhere", args: { host: "blog.example.org", ip: "198.51.100.4" } } },
      certificate: { ...okLine, not_after: "2027-03-01T00:00:00Z" },
      answer: { ...okLine, code: 200, received: "" },
    },
  },
  {
    id: "adr_bad", host: "app.example.org", path: "/", kind: "checked", sso: false, noindex: false, basic_user: "", protection_pending: false, tone: "danger",
    route: null,
    verdict: {
      checked_at: checkedAt,
      name: { tone: "danger", reason: "unresolved", todo: { key: "address.todo_a_record", args: { host: "app.example.org", ip: "203.0.113.7" } } },
      certificate: { ...idleLine, not_after: null },
      answer: { ...idleLine, code: null, received: "" },
    },
  },
];

// La route à coller dans un proxy en place, telle que le serveur la rend.
const routeSample: AddressRoute = {
  proxy: "caddy", host: "wiki.example.org", path: "/", target: "127.0.0.1:8080", reason: "",
  forms: [{ form: "site", text: "wiki.example.org {\n\treverse_proxy 127.0.0.1:8080\n}\n" }],
  notes: [{ key: "address.route_note_loopback", args: { target: "127.0.0.1:8080" } }],
};

// Le .env.example de D3 §3, lu comme le fait la fenêtre « Coller un .env ».
function sampleEnvLines(): PasteLine[] {
  const reading = readDotenv("# Adresse publique du site\nAPP_URL=https://monsite.exemple.fr\nMAIL_FROM=site@exemple.fr\n# Mot de passe de la base\nDB_PASSWORD=\nSTRIPE_SECRET_KEY=sk_test_xxx\n");
  return reading.ok ? reading.entries.map((entry) => ({ ...entry, birth: "typed" as const })) : [];
}

const sampleFilters = ["all", "active", "stopped"] as const;
type SampleFilter = (typeof sampleFilters)[number];

const wizardModes: readonly WizardMode[] = ["create", "edit"];

function machineOptions(names: readonly string[]) {
  return names.map((name) => ({ value: name, label: name }));
}

// La vitrine de la direction artistique : chaque composant, une fois, pour
// vérifier le clair, le sombre et les deux langues d'un coup d'œil.
// Ce que la recherche de la vitrine trouve : deux services, un projet, deux
// machines, pour montrer les groupes et où est chaque résultat.
const demoSearch: SearchSources = {
  services: [
    { id: "svc_ghost", name: "ghost", project_id: "prj_blog", machine_name: "vps-paris-1" },
    { id: "svc_ghost_pp", name: "ghost-pp", project_id: "", machine_name: "vps-lyon-2" },
  ] as DeclaredService[],
  projects: [{ id: "prj_blog", name: "blog" }] as Project[],
  shownProjects: [{ id: "prj_ghost", name: "ghostwriter", service_ids: ["svc_a", "svc_b"], environments: [] }] as unknown as Project[],
  machines: [
    { id: "m1", name: "vps-paris-1" },
    { id: "m2", name: "vps-lyon-2" },
  ],
  showMachine: true,
};

// Ce que la vitrine montre d'un modèle : un conteneur, sans machine.
const sampleAdds: ModelAdds = {
  units: [{ name: "app", image: "example/app", version: "1.0.0" }],
  folders: [],
  ports: [],
  backup: { state: "none" },
  variables: { drawn: [], asked: [] },
  refusal: "",
};

export function VisualSystem() {
  const { t, version } = useI18n();
  const [machine, setMachine] = useState("vps-paris-1");
  const [manyMachine, setManyMachine] = useState("vps-lyon-2");
  const [filter, setFilter] = useState<SampleFilter>("all");
  const [pasteOpen, setPasteOpen] = useState(false);
  const [renewOn, setRenewOn] = useState(true);
  const [renewOff, setRenewOff] = useState(false);
  const [searchQuery, setSearchQuery] = useState("gh");
  return (
    <>
      <PageHead
        title={t("visual.title")}
        subtitle={t("visual.subtitle")}
        actions={
          <Pill tone="neutral" dot={false}>
            {version}
          </Pill>
        }
      />
      <div className="grid-2 gap-40">
        <div className="stack gap-24">
          <section>
            <h2 className="side-label section-label">{t("visual.colors.title")}</h2>
            <div className="grid-4 gap-14">
              {swatches.map(([name, values]) => (
                <div className="swatch-item" key={name}>
                  <div className={`swatch sw-${name}`} />
                  <b className="swatch-name">{t(`visual.colors.${name.replace("-", "_")}`)}</b>
                  <span className="mono muted">--{name}</span>
                  <span className="mono muted">{values}</span>
                </div>
              ))}
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.type.title")}</h2>
            <Card>
              <CardBody gap={12}>
                <div className="kv">
                  <span className="type-h1">{t("visual.type.h1")}</span>
                  <span className="mono muted">22 / 600 / -0.02em</span>
                </div>
                <div className="kv">
                  <span className="card-t">{t("visual.type.card")}</span>
                  <span className="mono muted">14 / 600</span>
                </div>
                <div className="kv">
                  <span>{t("visual.type.body")}</span>
                  <span className="mono muted">13 / 400 / 1.45</span>
                </div>
                <div className="kv">
                  <span className="secondary">{t("visual.type.secondary")}</span>
                  <span className="mono muted">{t("visual.type.secondary_spec")}</span>
                </div>
                <div className="kv">
                  <span className="side-label inline-label">{t("visual.type.label")}</span>
                  <span className="mono muted">{t("visual.type.label_spec")}</span>
                </div>
                <div className="kv">
                  <span className="mono">203.0.113.114 · nextcloud:29.0.4</span>
                  <span className="mono muted">Geist Mono 12</span>
                </div>
                <div className="kv">
                  <span className="stat-value">
                    3,1<small>Go</small>
                  </span>
                  <span className="mono muted">{t("visual.type.stat")} 26 / 600 / -0.03em</span>
                </div>
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.spacing.title")}</h2>
            <Card>
              <CardBody gap={10}>
                <KeyValue label={t("visual.spacing.card")} value={t("visual.spacing.card_value")} mono />
                <KeyValue label={t("visual.spacing.control")} value={t("visual.spacing.control_value")} mono />
                <KeyValue label={t("visual.spacing.pill")} value={t("visual.spacing.pill_value")} mono />
                <KeyValue label={t("visual.spacing.grid")} value="4 · 8 · 12 · 16 · 20 · 24 · 32" mono />
                <KeyValue label={t("visual.spacing.sidebar")} value={t("visual.spacing.sidebar_value")} mono />
                <KeyValue label={t("visual.spacing.icons")} value={t("visual.spacing.icons_value")} mono />
                <KeyValue label={t("visual.spacing.shadow")} value={t("visual.spacing.shadow_value")} mono />
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.stats.title")}</h2>
            <div className="grid-2 gap-16">
              <Stat icon="cpu" label={t("visual.stats.cpu")} value="23" unit="%" meter={<Meter percent={23} />} foot={t("visual.stats.cpu_foot")} />
              <Stat
                icon="disk"
                label={t("visual.stats.disk")}
                value="69"
                unit={t("visual.stats.disk_unit")}
                meter={<Meter percent={86} tone="warn" />}
                foot={
                  <>
                    <b>86 %</b>
                    {t("visual.stats.disk_foot")}
                  </>
                }
              />
              <Stat compact icon="cpu" label={t("visual.stats.cpu")} value="23" unit="%" foot={t("visual.stats.cpu_foot")} />
              <Stat
                compact
                icon="disk"
                label={t("visual.stats.disk")}
                value="69"
                unit={t("visual.stats.disk_unit")}
                foot={
                  <>
                    <b>86 %</b>
                    {t("visual.stats.disk_foot")}
                  </>
                }
              />
              <Stat
                compact
                wideFoot
                icon="disk"
                label={t("visual.stats.disk")}
                value="69"
                unit={t("visual.stats.disk_unit")}
                foot={
                  <>
                    <b>86 %</b>
                    {t("visual.stats.disk_foot")}
                  </>
                }
              />
            </div>
            <div className="grid-2 gap-16">
              <Stat compact wrap icon="globe" label={t("module.probes")} value="12" foot={<Pill tone="warn" small>{t("overview.certificates_expiring", 2, 9)}</Pill>} />
              <FirstSteps lines={sampleFirstSteps} />
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.table.title")}</h2>
            <Card>
              <Table fit>
                <thead>
                  <tr>
                    <th>{t("visual.table.service")}</th>
                    <th>{t("visual.table.image")}</th>
                    <th>{t("visual.table.state")}</th>
                  </tr>
                </thead>
                <tbody>
                  <SampleRow name="nextcloud" image="nextcloud:29.0.4" tone="ok" state={t("state.active")} />
                  <SampleRow name="vaultwarden" image="vaultwarden/server:1.32" tone="warn" state={t("state.to_renew")} />
                  <SampleRow name="matomo" image="matomo:5.1" tone="neutral" state={t("state.stopped")} />
                </tbody>
              </Table>
            </Card>
          </section>

          <CardsSample />
        </div>

        <div className="stack gap-24">
          <section>
            <h2 className="side-label section-label">{t("visual.buttons.title")}</h2>
            <div className="cluster">
              <Button variant="primary" icon="plus">
                {t("visual.buttons.primary")}
              </Button>
              <Button icon="refresh">{t("visual.buttons.secondary")}</Button>
              <Button variant="ghost">{t("visual.buttons.ghost")}</Button>
              <Button variant="danger" icon="x">
                {t("action.delete")}
              </Button>
              <Button small>{t("visual.buttons.small")}</Button>
              <Button icon="more" aria-label={t("action.more")} />
              <Button variant="primary" disabled>
                {t("visual.buttons.disabled")}
              </Button>
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.states.title")}</h2>
            <div className="cluster">
              <Pill tone="ok">{t("state.online")}</Pill>
              <Pill tone="ok">{t("state.active")}</Pill>
              <Pill tone="warn">{t("state.to_renew")}</Pill>
              <Pill tone="danger">{t("state.failed")}</Pill>
              <Pill tone="neutral">{t("state.stopped")}</Pill>
              <Pill tone="accent">{t("state.proxy")}</Pill>
              <RightPill state="ok" />
              <RightPill state="missing" />
              <RightPill state="unavailable" />
              <RightPill state="unknown" />
              <RecognitionPill recognized />
              <RecognitionPill recognized={false} />
              <StatusPill word={t("state.online")} tone="ok" />
              <StatusPill word={t("visual.states.unknown_tone")} tone="degraded" />
              <ServiceMark mark="unmanaged" />
              <ServiceMark mark="free" />
              <Pill tone="neutral" dot={false}>
                {version}
              </Pill>
              <Pill tone="danger" dot={false}>
                {t("visual.states.open_count")}
              </Pill>
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.fields.title")}</h2>
            <div className="grid-2 gap-14">
              <Field label={t("visual.fields.service_name")} htmlFor="vs-name">
                <Input id="vs-name" type="text" placeholder="nextcloud" />
              </Field>
              <Field label={t("visual.fields.domain")} htmlFor="vs-domain">
                <Input id="vs-domain" mono type="text" defaultValue="cloud.exemple.fr" />
              </Field>
              <Field label={t("machine.select")} htmlFor="vs-machine">
                <Select id="vs-machine" icon="server" value={machine} options={machineOptions(demoMachines.slice(0, 2))} onChange={setMachine} />
              </Field>
              <Field label={t("visual.fields.many_machines")} htmlFor="vs-many-machines" help={t("visual.fields.many_machines_help")}>
                <Select id="vs-many-machines" icon="server" value={manyMachine} options={machineOptions(demoMachines)} onChange={setManyMachine} />
              </Field>
              <Field label={t("visual.fields.filter")}>
                <Choice label={t("visual.fields.filter")} name="vs-filter" choices={sampleFilters} value={filter} text={(choice) => t(`visual.fields.${choice}`)} onChange={setFilter} />
              </Field>
              <Field label={t("visual.fields.auto_renew")}>
                <div className="cluster control-row">
                  <Toggle label={t("visual.fields.enabled")} checked={renewOn} onChange={setRenewOn} />
                  <Toggle label={t("visual.fields.disabled")} checked={renewOff} onChange={setRenewOff} />
                  <Toggle label={t("visual.fields.locked")} checked onChange={() => undefined} disabled />
                </div>
              </Field>
              <Field label={t("visual.fields.tooltip")}>
                <div className="control-row">
                  <Button small data-tip={t("visual.fields.tooltip_text")}>
                    {t("action.hover")}
                  </Button>
                </div>
              </Field>
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.settings.title")}</h2>
            <SectionHead id="vs-settings-title" title={t("settings.section_notifications")} text={t("settings.thresholds_intro")} />
            <Card className="setting-stack">
              <SettingRow label={t("thresholds.attention_label")} description={t("thresholds.percent_help", 50, 99)} htmlFor="vs-attention" width="short">
                <Input id="vs-attention" type="number" defaultValue={85} />
              </SettingRow>
              <SettingRow label={t("settings.mail_host_label")} description={t("settings.mail_host_help")} htmlFor="vs-host" width="medium">
                <Input id="vs-host" mono type="text" defaultValue="smtp.exemple.fr" />
              </SettingRow>
              <SettingFoot note={t("thresholds.applies")}>
                <Button variant="primary" icon="check" disabled>
                  {t("thresholds.save")}
                </Button>
              </SettingFoot>
              <DangerZone>
                <SettingRow label={t("visual.modal.confirm_title")}>
                  <ConfirmInline variant="danger" icon="x" question={t("visual.modal.confirm_question")} onConfirm={() => undefined}>
                    {t("visual.modal.confirm_label")}
                  </ConfirmInline>
                </SettingRow>
              </DangerZone>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.wizard.title")}</h2>
            <WizardSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("tab.rights")}</h2>
            <RightsSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.locked.title")}</h2>
            <Card>
              <CardBody>
                <p className="secondary">{t("visual.locked.text")}</p>
                <div className="stack gap-10">
                  <LockedAction fix={{ right: "docker.deploy", machine: "demo" }} />
                  <LockedAction fix={{ right: "files.write", machine: "demo" }} path="/srv/restore" short />
                  <LockedAction fix={{ command: t("anchor.cmd_list"), machine: "demo" }} />
                  <RootCommand command={t("anchor.cmd_list")} short />
                  <RequestRight machineID="demo" right="probe.lan" />
                </div>
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.command.title")}</h2>
            <Card>
              <CardBody>
                <p className="secondary">{t("visual.command.text")}</p>
                <div className="stack gap-10">
                  <CommandLine command={t("visual.command.upgrade")} />
                  <CommandLine command={t("visual.command.join")} token={t("visual.command.token")} />
                </div>
                <AddsList adds={sampleAdds} />
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.address.title")}</h2>
            <Card>
              <CardBody gap={16}>
                <p className="secondary">{t("visual.address.text")}</p>
                {addressSamples.map((address) => (
                  <AddressVerdict key={address.id} address={address} />
                ))}
                <RouteToPaste route={routeSample} />
                <CheckResult tone="ok">Bon</CheckResult>
                <CheckResult tone="warn">À faire</CheckResult>
                <CheckResult tone="danger">Mauvais</CheckResult>
                <CheckResult tone="idle">Pas essayé</CheckResult>
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.modal.title")}</h2>
            <ModalSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.nav.title")}</h2>
            <div className="grid-nav-nodes">
              <nav className="nav">
                <span className="nav-item">
                  <Icon name="grid" />
                  <span>{t("visual.nav.rest")}</span>
                </span>
                <span className="nav-item active">
                  <Icon name="server" />
                  <span>{t("visual.nav.active")}</span>
                  <span className="count">3</span>
                </span>
                <span className="nav-item">
                  <Icon name="bell" />
                  <span>{t("visual.nav.alerting")}</span>
                  <span className="count hot">2</span>
                </span>
              </nav>
              <div className="stack gap-10">
                <div className="node">
                  <span className="ico">
                    <Icon name="box" />
                  </span>
                  <span className="t">
                    <b className="node-name">nextcloud</b>
                    <span className="node-sub">cloud.exemple.fr</span>
                  </span>
                  <Dot tone="ok" />
                </div>
                <div className="node sel">
                  <span className="ico">
                    <Icon name="box" />
                  </span>
                  <span className="t">
                    <b className="node-name">nextcloud</b>
                    <span className="node-sub">{t("visual.nav.selected")}</span>
                  </span>
                  <Dot tone="ok" />
                </div>
                <div className="node edge-node">
                  <span className="ico">
                    <Icon name="globe" />
                  </span>
                  <span className="t">
                    <b className="node-name">{t("visual.nav.internet")}</b>
                    <span className="node-sub">{t("visual.nav.proxy_entry")}</span>
                  </span>
                </div>
              </div>
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.machine.title")}</h2>
            <Card>
              <CardBody gap={16}>
                <Breadcrumb crumbs={[{ label: t("nav.machines"), to: samplePath }, { label: "pve", to: samplePath }, { label: "vps-paris-1" }]} />
                <ObjectHead
                  drawing={<Glyph shape="vm" tone="ok" />}
                  title="vps-paris-1"
                  state={<StatusPill word={t("state.online")} tone="ok" />}
                  line={`${t("machine.kind_vm")} · Debian 12 · ${t("machine.carries_server")}`}
                  actions={
                    <>
                      <Select icon="server" aria-label={t("machine.select")} value={machine} options={machineOptions(demoMachines.slice(0, 2))} onChange={setMachine} />
                      <Button icon="refresh">{t("machine.reenroll")}</Button>
                    </>
                  }
                  documentTitle={false}
                />
                <FactStrip
                  facts={[
                    { icon: "cpu", label: t("resource.cpu"), value: "23", unit: "%", foot: t("visual.stats.cpu_foot") },
                    { icon: "memory", label: t("resource.memory"), value: "3,1", unit: t("visual.stats.memory_unit"), foot: t("visual.stats.memory_foot") },
                    { icon: "disk", label: t("resource.disk"), value: "69", unit: t("visual.stats.disk_unit"), foot: <b className="warn">{t("visual.stats.disk_strip_foot")}</b> },
                    { icon: "lock", label: t("tab.rights"), value: t("rights.manage"), foot: t("rights.fact_groups", 3, 5), to: samplePath },
                  ]}
                  line={{ icon: "network", label: t("resource.network"), value: "1,4 Mo/s", foot: t("resource.net_foot", "1,1 Mo/s", "0,3 Mo/s") }}
                />
                <nav className="tabs">
                  <span className="tab active">{t("tab.summary")}</span>
                  <span className="tab">
                    {t("module.containers")}
                    <span className="n">6</span>
                  </span>
                  <span className="tab">
                    {t("module.probes")}
                    <span className="n">5</span>
                  </span>
                  <span className="tab">{t("tab.network")}</span>
                  <span className="tab">{t("tab.backups")}</span>
                  <span className="tab">{t("tab.logs")}</span>
                  <span className="tab">{t("tab.settings")}</span>
                </nav>
              </CardBody>
            </Card>
            <div className="grid-2">
              <MachineDomains machine={{ id: "vps-paris-1", base_domain: "", public_name: "" }} />
              <MachineDomains machine={{ id: "vps-paris-1", base_domain: "apps.example.org", public_name: "vps-paris-1.example.org" }} />
            </div>
            <div className="grid-2">
              <ProposedAddress host="" machineID="vps-paris-1" />
              <ProposedAddress host="wiki.apps.example.org" machineID="vps-paris-1" />
            </div>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.search.title")}</h2>
            <Card>
              <CardBody gap={16}>
                <SearchBox query={searchQuery} onQuery={setSearchQuery} groups={searchGroups(searchQuery, demoSearch, t("project.unfiled_word"))} onSubmit={() => setSearchQuery("")} />
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.events.title")}</h2>
            <Card>
              <CardHeader title={t("visual.events.card_title")} aside={t("visual.events.card_sub")} />
              <List>
                <div className="row">
                  <Dot tone="ok" />
                  <RowText title={t("visual.events.e1")}>{t("visual.events.e1_sub")}</RowText>
                  <RowWhen>{t("visual.events.e1_when")}</RowWhen>
                </div>
                <div className="row">
                  <Dot tone="warn" />
                  <RowText title={t("visual.events.e2")}>{t("visual.events.e2_sub")}</RowText>
                  <RowWhen>{t("visual.events.e2_when")}</RowWhen>
                </div>
                <div className="row">
                  <Dot tone="neutral" />
                  <RowText title={t("visual.events.e3")}>{t("visual.events.e3_sub")}</RowText>
                  <RowWhen>{t("visual.events.e3_when")}</RowWhen>
                </div>
              </List>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("directory.tab_versions")}</h2>
            <ReleasesSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("diagnosis.service_title")}</h2>
            <DiagnosisSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("variables.tab")}</h2>
            <Card>
              <CardBody>
                <VariableTable
                  units={[{ name: "n8n", env: { WEBHOOK_URL: "https://n8n.example.org/", GENERIC_TIMEZONE: "Europe/Paris" } }]}
                  variables={[
                    { name: "DB_POSTGRESDB_PASSWORD", state: "set", required: true, birth: "generated" },
                    { name: "N8N_SMTP_PASS", state: "missing", required: true, birth: "typed" },
                    { name: "LEGACY_TOKEN", state: "undeclared", required: false, birth: "typed" },
                  ]}
                />
                <VariableTable
                  units={[]}
                  variables={[]}
                  preview={{ lines: sampleEnvLines(), onMove: () => undefined, onBirth: () => undefined }}
                />
                <Button onClick={() => setPasteOpen(true)}>{t("variables.paste")}</Button>
                {pasteOpen && <PasteEnvModal units={[{ name: "app", env: {} }]} variables={[]} busy={false} onApply={() => setPasteOpen(false)} onClose={() => setPasteOpen(false)} />}
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("files.tab")}</h2>
            <FilesSample />
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.empty.title")}</h2>
            <Card>
              <Empty icon="archive" title={t("visual.empty.heading")} text={t("visual.empty.text")} />
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.tone.title")}</h2>
            <Card>
              <CardBody gap={8}>
                <div>
                  {t("visual.tone.intro")} <b className="medium">{t("visual.tone.verb_1")}</b>, <b className="medium">{t("visual.tone.verb_2")}</b>,{" "}
                  <b className="medium">{t("visual.tone.verb_3")}</b>.
                </div>
                <div className="muted">{t("visual.tone.rules")}</div>
              </CardBody>
            </Card>
          </section>

          <section>
            <h2 className="side-label section-label">{t("visual.steps.title")}</h2>
            <Card>
              <CardBody>
                <p className="secondary">{t("visual.steps.text")}</p>
                <div className="stack gap-10">
                  <StepTrail steps={sampleSteps} />
                  <StepTrail steps={sampleFailure} />
                  <ChainTrail chain={{ steps: sampleFailure.map((one) => ({ ...one, run_id: null })), finished: true, note: "backup.restore_in_place_safety_kept" }} />
                </div>
              </CardBody>
            </Card>
          </section>
        </div>
      </div>
    </>
  );
}

// Une machine qui arrive, à mi-chemin, et une autre arrêtée par une étape en
// échec : ce que join a coché jusque-là.
const sampleSteps: Step[] = [
  { key: "step.enroll.system", state: "done", detail: "Debian 12, amd64", at: "2026-11-25T10:00:00Z" },
  { key: "step.enroll.docker", state: "done", detail: "27.3.1", at: "2026-11-25T10:00:41Z" },
  { key: "step.enroll.restic", state: "skipped", at: "2026-11-25T10:00:41Z" },
  { key: "step.enroll.account", state: "running", at: "2026-11-25T10:00:42Z" },
];

const sampleFailure: Step[] = [
  { key: "step.enroll.system", state: "failed", detail: "Debian 11, amd64", at: "2026-11-25T10:00:00Z" },
];

// La fenêtre modale : le voile flou, la saisie qui ne se perd pas (Échap
// demande avant d'abandonner, un clic sur le voile ne ferme rien), la
// confirmation d'un geste qui ne se défait pas, la redemande d'un geste de
// niveau 4 (ConfirmGesture), et le bouton d'action avec ou sans la puce « MCP ».
// Les versions d'un service : une montée revenue en échec, l'active, deux
// anciennes ; la plus récente d'abord, comme l'API les rend. Sous elles, les
// sorties de l'échec (FailureExits).
// L'éditeur d'un fichier de configuration : la ligne « password » est marquée.
function FilesSample() {
  const { t } = useI18n();
  const [content, setContent] = useState("listen = 80\npassword = abc123\n");
  return (
    <Card>
      <CardBody>
        <ServiceFileEditor label={t("files.editor_label", "nginx.conf")} value={content} onChange={setContent} onReplace={() => undefined} />
      </CardBody>
    </Card>
  );
}

const sampleCapture: DiagnosisCapture = {
  unit: marked("container_name", "app"),
  reason: "deploy_failed",
  captured_at: "2026-12-01T10:00:00Z",
  lines: [marked("container_log", "listen tcp 0.0.0.0:8080: bind: address already in use"), marked("container_log", "\u001b[31mexit 1\u001b[0m <a href=\"x\">**not bold**</a>")],
  truncated: false,
  masking: "agent",
  stripped: false,
};

// Le dossier de diagnostic d'un service et d'une machine, avec du texte de
// tiers qui ne s'interprète pas : il passe par PlainText.
function DiagnosisSample() {
  const t = useT();
  const now = Date.now();
  const at = new Date(now - 90_000).toISOString();
  const run: DiagnosisRun = {
    id: "run_1", kind: "docker.deploy", state: "failed", reason: marked("command_output", "compose_failed"), requested_by_label: "lucas", requested_at: at, finished_at: at,
    output: { state: "observed", lines: [{ at, stream: "stderr", text: marked("command_output", "app: port 8080 is already allocated"), stripped: false }] },
  };
  const online = { state: "online", signal: "observed" as const, last_signal_at: at, age_seconds: 90, fresh: true };
  const alerts = { state: "observed" as const, open: [] };
  const service: ServiceDiagnosis = {
    schema: "diagnosis/1",
    subject: { id: "svc_vitrine", name: "vitrine", machine_id: "m1", machine_name: "m1", mode: "managed" },
    online,
    state: { state: "observed", value: "failed", busy: false },
    gesture: { state: "idle", run, steps: [{ key: "step.health", state: "failed", detail: marked("command_output", "app: unhealthy"), at }], failure: run },
    orders: { state: "observed", runs: [] },
    version: { state: "observed", number: 4, label: marked("release_label", "5.97"), release_state: "failed", reason: marked("command_output", "compose_failed"), settled_at: at },
    health: { state: "observed", units: [{ unit: "app", state: "restarting", health: "unhealthy", restart_count: 3 }] },
    logs: { state: "observed", captures: [sampleCapture] },
    variables_missing: { state: "observed", names: ["DATABASE_URL"] },
    address: { state: "not_observed" },
    backup: { state: "not_observed" },
    links: { state: "not_observed" },
    disk: { state: "not_observed" },
    alerts,
    gaps: { state: "observed", gap: "conform" },
    truncated: [],
  };
  const machine: MachineDiagnosis = {
    schema: "diagnosis/1",
    subject: {
      id: "m1", name: "m1", labels: { role: "" },
      hostname: { state: "observed", text: marked("host_name", "m1\u202e<b>x</b>") }, os: { state: "not_observed" }, agent_version: { state: "withheld" },
    },
    online,
    gesture: { state: "idle" },
    rights: { state: "not_observed", held: [], unexercisable: [] },
    disk: { state: "observed", fresh: true, full: true, mounts: [{ mount_point: marked("host_name", "/"), used: 96, free: 4, total: 100, used_percent: 96, full: true }] },
    maintenance: { state: "observed", pending: 3, security: 1, reboot_required: true },
    exposure: { state: "observed", listening: 4, unexplained: 1 },
    alerts,
    gaps: { state: "observed", services: [], undeclared: 0 },
    orders: { state: "observed", runs: [run] },
    truncated: [],
  };
  return (
    <>
      <ServiceHealth document={service} now={now} />
      <MachineDiagnostic document={machine} now={now} />
      <Card>
        <CardBody>
          <CapturedLines capture={sampleCapture} />
          <PlainText source={t("diagnosis.source_container_log", "app")} text={"\u001b[31mrouge\u001b[0m <a href=\"x\">lien</a> **gras**"} />
        </CardBody>
      </Card>
    </>
  );
}

function ReleasesSample() {
  const { t } = useI18n();
  const [reverting, setReverting] = useState(false);
  const now = Date.now();
  const release = (
    number: number, label: string, state: ServiceRelease["state"], hoursAgo: number, reason = "", revertible = false,
  ): ServiceRelease => {
    const at = new Date(now - hoursAgo * 3600_000).toISOString();
    return {
      number, label, shown_label: label, state, image_digests: null, judged_by: "none", reason, run_id: null, actor_kind: "operator", actor_name: "lucas",
      compose_sha256: "", snapshot: {}, requested_at: at, settled_at: at, reverts_number: null, pre_deploy_ran: false, revertible, revert_refusal: "", revert_data_refusal: "",
    };
  };
  const releases = [
    release(4, "5.97", "failed", 2, "compose_failed"),
    release(3, "5.96", "active", 26),
    release(2, "5.95", "superseded", 24 * 8, "", true),
    release(1, "5.94", "superseded", 24 * 30, "", true),
  ];
  const firstRelease = releases[releases.length - 1];
  const firstName = firstRelease?.shown_label ?? "";
  return (
    <Card>
      <CardHeader title={t("directory.tab_versions")} aside={t("directory.releases_text")} />
      <ReleaseTimeline serviceID="svc_vitrine" serviceName="vitrine" releases={releases} now={now} />
      <CardBody>
        <Button icon="refresh" onClick={() => setReverting(true)}>
          {t("service.revert_to", firstName)}
        </Button>
        {reverting && firstRelease !== undefined && (
          <RevertWindow serviceID="svc_vitrine" serviceName="vitrine" release={firstRelease} onStarted={() => undefined} onClose={() => setReverting(false)} />
        )}
        <ExposureFindings findings={[{ kind: "privileged", level: "warn" }, { kind: "port_public", level: "info", port: 8080, protocol: "tcp" }]} showNone />
        <FailureExits run={{ reason: "compose_failed", output: [{ at: new Date(now).toISOString(), stream: "stderr", line: "app: port 8080 is already allocated", stripped: false }], captures: [sampleCapture] }} />
      </CardBody>
    </Card>
  );
}

// L'onglet Droits d'une machine en « Gérer » qui a aussi un terminal sur la
// machine pour deux heures ; la ligne est celle que la session tient du
// serveur.
function RightsSample() {
  const pendingLine = usePendingLine();
  const until = new Date(Date.now() + 2 * 3600_000).toISOString();
  const right = (name: string, state: "ok" | "missing", rightUntil: string | null = null) => ({ name, paths: [], state, until: rightUntil });
  const group = { worth_root: false, host_terminal: false, grant_line: "", request_right: "", revoke_line: "", until: null };
  return (
    <RightsList
      machineID="vitrine"
      machineName="vps-paris-1"
      now={Date.now()}
      rights={{
        set: "manage",
        set_lines: [],
        root_here: false,
        root_equivalent: true,
        prepare_line: "",
        groups: [
          { ...group, name: "see", state: "ok", rights: [right("observe", "ok"), right("probe.lan", "ok")] },
          { ...group, name: "deploy", state: "ok", worth_root: true, rights: [right("docker.deploy", "ok"), right("docker.update", "missing")] },
          { ...group, name: "backup", state: "ok", rights: [right("restic.produce", "ok")] },
          { ...group, name: "enter", state: "ok", until, host_terminal: true, rights: [right("terminal.host", "ok", until)] },
          { ...group, name: "network", state: "missing", grant_line: pendingLine, request_right: "network.private", rights: [right("network.private", "missing")] },
        ],
      }}
    />
  );
}

function ModalSample() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [gesture, setGesture] = useState(false);
  const [text, setText] = useState("");
  const finish = () => {
    setOpen(false);
    setText("");
  };
  return (
    <div className="stack gap-14">
      <div className="cluster">
        <Button onClick={() => setOpen(true)}>{t("visual.modal.open")}</Button>
        <ConfirmModal
          title={t("visual.modal.confirm_title")}
          question={t("visual.modal.confirm_question")}
          confirmLabel={t("visual.modal.confirm_label")}
          onConfirm={() => undefined}
          variant="danger"
          icon="x"
        >
          {t("visual.modal.confirm_open")}
        </ConfirmModal>
        <Button variant="danger" icon="shield" onClick={() => setGesture(true)}>
          {t("visual.modal.gesture_open")}
        </Button>
      </div>
      {gesture && (
        <ConfirmGesture
          confirm={{ mode: "reauth", sso: false, code: true }}
          title={t("auth.reauth_title")}
          question={t("auth.reauth_why")}
          confirmLabel={t("auth.reauth_confirm")}
          perform={() => Promise.resolve()}
          onDone={() => setGesture(false)}
          onClose={() => setGesture(false)}
        />
      )}
      <div className="cluster">
        <ActionButton route="POST /api/probes/{id}/actions/pause" onClick={() => undefined}>
          {t("visual.modal.action_verb")}
        </ActionButton>
        <ActionButton route="POST /api/probes" icon="plus" onClick={() => undefined}>
          {t("visual.modal.action_plain")}
        </ActionButton>
      </div>
      {open && (
        <Modal
          title={t("visual.modal.title")}
          dirty={text !== ""}
          onClose={finish}
          actions={
            <>
              <ModalCancel />
              <Button variant="primary" onClick={finish}>
                {t("visual.modal.submit")}
              </Button>
            </>
          }
        >
          <p className="secondary">{t("visual.modal.text")}</p>
          <Field label={t("visual.modal.field_label")} htmlFor="vs-modal-field">
            <Input id="vs-modal-field" value={text} onChange={(event) => setText(event.target.value)} autoFocus />
          </Field>
        </Modal>
      )}
    </div>
  );
}

// Un assistant de démonstration, dans sa fenêtre : trois étapes, une
// validation qui bloque (le nom vide, l'intervalle hors bornes), le
// récapitulatif. Le mode se choisit avant d'ouvrir, pour voir la
// modification, qui part du récapitulatif.
function WizardSample() {
  const { t } = useI18n();
  const [mode, setMode] = useState<WizardMode>("create");
  const [open, setOpen] = useState(false);
  const filled = { name: "sauvegarde-nocturne", interval: "1440", notify: true };
  const empty = { name: "", interval: "60", notify: false };
  return (
    <div className="stack gap-14">
      <div>
        <Choice label={t("visual.wizard.mode_label")} name="vs-wizard-mode" choices={wizardModes} value={mode} text={(choice) => t(`visual.wizard.mode_${choice}`)} onChange={setMode} />
      </div>
      <div>
        <Button onClick={() => setOpen(true)}>{t("visual.wizard.open")}</Button>
      </div>
      {open && (
        <Modal title={t("visual.wizard.title")} onClose={() => setOpen(false)} wide>
          <SampleWizard mode={mode} initial={mode === "edit" ? filled : empty} onDone={() => setOpen(false)} />
        </Modal>
      )}
    </div>
  );
}

function SampleWizard({ mode, initial, onDone }: { mode: WizardMode; initial: { name: string; interval: string; notify: boolean }; onDone: () => void }) {
  const { t } = useI18n();
  const { values, change } = useForm(initial);
  const steps: WizardStep[] = [
    {
      id: "name",
      title: t("visual.wizard.step_name"),
      render: () => (
        <Field label={t("visual.wizard.name_label")} htmlFor="vs-wizard-name" help={t("visual.wizard.name_help")} tip={t("visual.wizard.name_tip")}>
          <Input id="vs-wizard-name" type="text" value={values.name} onChange={(event) => change("name", event.target.value)} maxLength={80} autoComplete="off" />
        </Field>
      ),
      validate: () => (values.name.trim() === "" ? "visual.wizard.name_missing" : null),
      summary: () => [{ label: t("visual.wizard.name_label"), value: values.name, mono: true }],
    },
    {
      id: "rhythm",
      title: t("visual.wizard.step_rhythm"),
      render: () => (
        <Field label={t("visual.wizard.interval_label")} htmlFor="vs-wizard-interval" help={t("visual.wizard.interval_help")}>
          <Input id="vs-wizard-interval" mono type="number" value={values.interval} onChange={(event) => change("interval", event.target.value)} />
        </Field>
      ),
      validate: () => (isSampleInterval(values.interval) ? null : "visual.wizard.interval_invalid"),
      summary: () => [{ label: t("visual.wizard.interval_label"), value: values.interval, mono: true }],
    },
    {
      id: "alert",
      title: t("visual.wizard.step_alert"),
      render: () => (
        <Field label={t("visual.wizard.notify_label")}>
          <Checks>
            <Checkbox label={t("visual.wizard.notify_check")} checked={values.notify} onChange={(checked) => change("notify", checked)} />
          </Checks>
        </Field>
      ),
      summary: () => [{ label: t("visual.wizard.notify_label"), value: values.notify ? t("visual.wizard.notify_yes") : t("visual.wizard.notify_no") }],
    },
  ];
  return (
    <Wizard
      steps={steps}
      mode={mode}
      onSubmit={onDone}
      submitLabel={t("visual.wizard.submit")}
      submitIcon={mode === "edit" ? "check" : "plus"}
      busy={false}
      error={null}
    />
  );
}

function isSampleInterval(interval: string): boolean {
  const minutes = Number(interval);
  return Number.isInteger(minutes) && minutes >= 1 && minutes <= 10080;
}

// Les liens de la vitrine restent sur la vitrine, ses actions ne font rien.
const samplePath = "/systeme-visuel";

function sampleActions(t: Translate): MenuAction[] {
  const nothing = () => undefined;
  return [
    { label: t("visual.table.logs"), to: samplePath },
    { label: t("visual.table.restart"), onSelect: nothing },
    { label: t("action.delete"), danger: true, onSelect: nothing },
  ];
}

function SampleRow({ name, image, tone, state }: { name: string; image: string; tone: "ok" | "warn" | "neutral"; state: string }) {
  const { t } = useI18n();
  return (
    <tr>
      <td>
        <RowLink to={samplePath} icon="box" actions={sampleActions(t)}>
          {name}
        </RowLink>
      </td>
      <td className="num">{image}</td>
      <td>
        <Pill tone={tone}>{state}</Pill>
      </td>
    </tr>
  );
}

// « Premiers pas » d'exemple : une ligne faite, trois à faire.
const sampleFirstSteps: FirstStepLine[] = [
  { step: "followed", done: true, screen: samplePath },
  { step: "backup", done: false, screen: samplePath },
  { step: "deploy", done: false, screen: samplePath },
  { step: "totp", done: false, screen: samplePath },
];

// Les tuiles d'objet (avec ou sans tête, en attention, la tuile « Ajouter »),
// les dessins et leurs quatre points, la bascule vers le tableau, et l'état vide compact.
function CardsSample() {
  const { t } = useI18n();
  const [mode, setMode] = useViewMode("visual", "cards");
  const actions = sampleActions(t);
  return (
    <section>
      <div className="vs-cards-head">
        <h2 className="side-label section-label">{t("visual.cards.title")}</h2>
        <ViewToggle mode={mode} onChange={setMode} />
      </div>
      <div className="stack gap-16">
        {mode === "cards" ? (
          <TileGrid add={{ action: <Button icon="plus">{t("visual.cards.empty_action")}</Button>, text: t("visual.cards.add_text") }}>
            <Tile
              to={samplePath}
              icon="server"
              name="vps-paris-1"
              line={t("visual.cards.kind_machine")}
              state={<Pill tone="ok">{t("state.online")}</Pill>}
              facts={[
                { label: t("visual.cards.address"), value: "203.0.113.4" },
                { label: t("visual.cards.os"), value: "Debian 12" },
                { label: t("visual.cards.agent"), value: "v0.0.1" },
                { label: t("visual.cards.seen"), value: t("visual.cards.seen_value"), mono: false },
              ]}
              meters={[
                { label: t("visual.cards.cpu"), value: "23 %", percent: 23 },
                { label: t("visual.cards.disk"), value: "71 %", percent: 71, tone: "warn" },
              ]}
              actions={actions}
            />
            <Tile
              to={samplePath}
              head={{ drawing: <Glyph shape="vm" tone="danger" />, type: <Pill tone="neutral" dot={false} small>{t("machine.kind_vm")}</Pill> }}
              name="vps-lyon-2"
              line="Ubuntu 24.04"
              state={<Pill tone="danger" small>{t("state.offline")}</Pill>}
              attention
              foot={
                <>
                  <span>{t("machines.tile_services", 3)}</span>
                  <span>{t("visual.cards.seen_old")}</span>
                </>
              }
              facts={[
                { label: t("visual.cards.address"), value: "203.0.113.17" },
                { label: t("visual.cards.os"), value: "Ubuntu 24.04" },
                { label: t("visual.cards.agent"), value: "v0.0.1" },
                { label: t("visual.cards.seen"), value: t("visual.cards.seen_old"), mono: false },
              ]}
              actions={actions}
            />
            <Tile
              to={samplePath}
              icon="globe"
              name="statut.exemple.fr"
              line={t("visual.cards.kind_page")}
              state={<Pill tone="ok">{t("state.online")}</Pill>}
              facts={[
                { label: t("visual.cards.probes"), value: "4" },
                { label: t("visual.cards.uptime"), value: "99,98 %" },
              ]}
            />
          </TileGrid>
        ) : (
          <Card>
            <Table fit>
              <thead>
                <tr>
                  <th>{t("visual.cards.kind_machine")}</th>
                  <th>{t("visual.cards.address")}</th>
                  <th>{t("visual.table.state")}</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <td>
                    <RowLink to={samplePath} icon="server" actions={actions}>
                      vps-paris-1
                    </RowLink>
                  </td>
                  <td className="num">203.0.113.4</td>
                  <td>
                    <Pill tone="ok">{t("state.online")}</Pill>
                  </td>
                </tr>
                <tr>
                  <td>
                    <RowLink to={samplePath} icon="server" actions={actions}>
                      vps-lyon-2
                    </RowLink>
                  </td>
                  <td className="num">203.0.113.17</td>
                  <td>
                    <Pill tone="danger">{t("state.offline")}</Pill>
                  </td>
                </tr>
              </tbody>
            </Table>
          </Card>
        )}
        <div className="vs-glyphs">
          <Glyph shape="machine" tone="ok" />
          <Glyph shape="vm" tone="warn" />
          <Glyph shape="host" tone="danger" />
          <Glyph shape="machine" tone="neutral" />
        </div>
        <Card>
          <EmptyLine
            text={t("visual.cards.empty")}
            action={
              <Button variant="primary" small icon="plus">
                {t("visual.cards.empty_action")}
              </Button>
            }
          />
        </Card>
      </div>
    </section>
  );
}
