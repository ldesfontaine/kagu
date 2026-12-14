import { useState } from "react";
import { Link, Outlet, useLocation, useMatch, useNavigate, useParams } from "react-router";

import { useAlerts } from "../api/alerts";
import { useBackupOverview } from "../api/backups";
import { useContainers, type Container } from "../api/containers";
import { useServiceDiagnosis } from "../api/diagnosis";
import {
  deleteDeclaredService,
  fetchDeclaredServiceDeletePlan,
  moveService,
  useDeclaredService,
  useGaps,
  useProjects,
  useDeployPlan,
  useServiceFiles,
  useServiceReleases,
  useServiceVariables,
  type DeclaredService,
  type DeclaredServiceDetail,
  type BoundObject,
  type ObservedUnit,
  type Project,
  type ServiceGap,
  type ServiceBindings,
  type ServiceReleasesResponse,
} from "../api/directory";
import { Breadcrumb } from "../components/Breadcrumb";
import { AgentGate } from "../components/AgentGate";
import { Button } from "../components/Button";
import { Failure } from "../components/Failure";
import { ServiceHealth } from "../components/Diagnosis";
import { FailureExits } from "../components/FailureExits";
import { reasonText } from "../components/ActionsCard";
import { ModalForm } from "../components/ModalForm";
import { Card, CardBody, CardHeader, Empty, KeyValue, Note, type StatFact } from "../components/Card";
import { Choice } from "../components/Choice";
import { FactStrip } from "../components/FactStrip";
import { DeployCard } from "../components/DeployCard";
import { ModelUpdateCard } from "../components/ModelUpdateCard";
import { ImageName } from "../components/ImageName";
import { CategoryPill } from "../components/CategoryPill";
import { DeletePlanDialog } from "../components/DeletePlanDialog";
import { Loaded } from "../components/Loaded";
import { MoreMenu } from "../components/MoreMenu";
import { GapPill } from "../components/GapPill";
import { LogsCard } from "./containers/LogsCard";
import { ObjectHead } from "../components/ObjectHead";
import { ReleaseTimeline } from "../components/ReleaseTimeline";
import { ServiceLinks } from "../components/ServiceLinks";
import { ServiceMark } from "../components/ServiceMark";
import { Pill } from "../components/Pill";
import { List, Table } from "../components/Table";
import { TabNav } from "../components/TabNav";
import { useAction } from "../hooks/useAction";
import { useShowsMachine } from "../hooks/useShowsMachine";
import { useI18n, useT, type Translate } from "../i18n/context";
import { projectHasPage, projectPagePath, serviceCrumbs } from "../lib/hierarchy";
import { deployFailureOf } from "../lib/newServiceImage";
import { formatUnitPorts, hasBindings, projectNames, unitKeyOf } from "../lib/directory";
import { needsPort, observedPill } from "../lib/systemd";
import { newMutePath } from "../lib/alerts";
import { componentLookupPath } from "../lib/status";
import { probePath } from "../lib/probes";
import { ago, formatClock } from "../lib/time";
import { useNow } from "../hooks/useNow";
import { containersByService } from "../lib/containers";
import { lastSuccessAt } from "../lib/backupOverview";
import { addressesSlug, addressFactOf, adoptPath, backupSourceOf, backupWord, distinctVersions, failureBandOf, filesSlug, logsSlug, memoryOf, serviceTabsOf, variablesSlug, versionsSlug } from "../lib/serviceSheet";
import { AddressesTab } from "./services/AddressesTab";
import { PublicURLSettle } from "./services/PublicURLSettle";
import { AddFile } from "./services/AddFile";
import { FilesTab } from "./services/FilesTab";
import { VariablesTab } from "./services/VariablesTab";
import { formatBytes } from "../lib/units";
import "./DeclaredService.scss";
import { AlertRow } from "./alerts/AlertRow";
import { useProjectGestures } from "./projects/projectGestures";
import { PlaceFields, usePlaceChoice } from "./services/PlaceFields";

// La fiche d'un service déclaré : ses faits, ses unités, ce qu'il fournit,
// ses projets, ce qui le lie (sondes et composants de statut), ses alertes
// ouvertes (celles de ses conteneurs et de ses sondes), et l'écart
// avec ce que sa machine montre : un état par unité et les conteneurs
// rattachés.
export function DeclaredServicePage() {
  const { id = "" } = useParams();
  const service = useDeclaredService(id);
  const projects = useProjects();
  // L'écart se lit pour la machine du service ; le service s'y retrouve par son id.
  const gaps = useGaps(service.data ? { machineID: service.data.machine_id, projectID: "" } : null);
  return (
    <Loaded resource={service}>
      {(data) => (
        <DeclaredServiceView service={data} projects={projects.data?.projects ?? []} gap={gaps.data?.services.find((candidate) => candidate.service_id === data.id)} />
      )}
    </Loaded>
  );
}

// Le fil est celui du projet, le même d'où qu'on vienne (06 §1.2) ; la
// machine n'en est pas un segment, et ne se nomme qu'à partir de la
// deuxième (R-OBJ-10). Sous l'en-tête : la bande de faits, puis les onglets.
function DeclaredServiceView({ service, projects, gap }: { service: DeclaredServiceDetail; projects: Project[]; gap: ServiceGap | undefined }) {
  const t = useT();
  const showMachine = useShowsMachine();
  const project = projects.find((candidate) => candidate.id === service.project_id);
  const containers = containersByService(useContainers().data?.containers ?? []).get(service.id) ?? [];
  const releases = useServiceReleases(service.id).data;
  const releaseCount = releases?.releases.length ?? 0;
  const variables = useServiceVariables(service.id).data?.variables ?? [];
  // Un service sans secret a des réglages à montrer, et un « Ajouter… » à offrir.
  const settingsCount = service.units.reduce((count, unit) => count + Object.keys(unit.env).length, 0);
  // Les fichiers ne sont lus que pour un service que Kagu déploie (D4).
  const files = useServiceFiles(showsDeploy(service) ? service.id : null).data;
  const fileCount = files?.files.length ?? 0;
  const tabs = serviceTabsOf(service.id, containers.length, releaseCount, service.addresses.length, variables.length + settingsCount, fileCount);
  const onLogs = useMatch(`/services/annuaire/:id/${logsSlug}`) !== null && containers.length > 0;
  const onVersions = useMatch(`/services/annuaire/:id/${versionsSlug}`) !== null && releaseCount > 0;
  const onAddresses = useMatch(`/services/annuaire/:id/${addressesSlug}`) !== null && service.addresses.length > 0;
  const onVariables = useMatch(`/services/annuaire/:id/${variablesSlug}`) !== null && variables.length + settingsCount > 0;
  const onFiles = useMatch(`/services/annuaire/:id/${filesSlug}`) !== null && files !== null && fileCount > 0;
  const machineLine = showMachine ? <Link to={`/machines/${service.machine_id}`}>{t("directory.on_machine", service.machine_name)}</Link> : null;
  return (
    <div className="service-page">
      <Breadcrumb crumbs={serviceCrumbs(t, service, project)} />
      <ObjectHead
        title={service.name}
        state={
          <span className="machine-state">
            <CategoryPill service={service} />
            <ServiceMark mark={service.mark} />
            {gap && <GapPill state={gap.state} weak={gap.weak} observed={gap.observed} />}
            <span className="meta">
              <span>{t(`directory.origin_${service.origin}`)}</span>
            </span>
          </span>
        }
        line={
          service.title !== "" || machineLine !== null ? (
            <>
              {service.title}
              {service.title !== "" && machineLine !== null && " · "}
              {machineLine}
            </>
          ) : undefined
        }
        actions={
          <>
            <Actions service={service} projects={projects} canAddFile={showsDeploy(service) && files !== null && fileCount === 0} />
            {project !== undefined && !projectHasPage(project) && <ProjectMenu project={project} />}
          </>
        }
      />
      <ServiceFacts service={service} containers={containers} />
      <TabNav tabs={tabs} />
      {service.first_account?.warning === true && <Note tone="warn">{t("catalog.first_account_warning")}</Note>}
      <ServiceFailure service={service} releases={releases ?? null} />
      <PendingChanges count={releases?.pending_changes.length ?? 0} />
      {onLogs ? (
        <ServiceLogs containers={containers} />
      ) : onVersions && releases !== undefined && releases !== null ? (
        <ServiceReleases serviceID={service.id} serviceName={service.name} releases={releases} />
      ) : onAddresses ? (
        <AddressesTab serviceID={service.id} machineID={service.machine_id} proposedAddress={service.proposed_address} addresses={service.addresses} protection={service.address_protection} />
      ) : onVariables ? (
        <VariablesTab service={service} variables={variables} />
      ) : onFiles && files !== null && files !== undefined ? (
        <FilesTab service={service} files={files.files} />
      ) : (
        <ServiceOverview service={service} projects={projects} gap={gap} />
      )}
      {/* La fenêtre de l'adresse : modifier le service. */}
      <Outlet />
    </div>
  );
}

// La bande de faits (06 §4.6) : Adresse, Version, Mémoire, Sauvegarde. Chaque
// case dit « – » plutôt que de se taire quand elle n'a rien à montrer.
function ServiceFacts({ service, containers }: { service: DeclaredServiceDetail; containers: readonly Container[] }) {
  const { t, language } = useI18n();
  const now = useNow(60_000);
  const overview = useBackupOverview();
  const backup = backupSourceOf(overview.data?.sources ?? [], service.id);
  const versions = distinctVersions(service.units);
  const memory = memoryOf(containers);
  const lastSuccess = backup === undefined ? null : lastSuccessAt([backup]);
  const address = addressFactOf(service);
  const facts: [StatFact, StatFact, StatFact, StatFact] = [
    {
      icon: "globe",
      label: t("directory.fact_address"),
      value: address.value,
      foot: t(address.footKey),
    },
    {
      icon: "box",
      label: t("directory.fact_version"),
      value: versions.length === 1 ? (versions[0] ?? "–") : versions.length === 0 ? "–" : t("directory.fact_versions", versions.length),
      foot: versionFoot(t, versions),
    },
    {
      icon: "memory",
      label: t("directory.fact_memory"),
      value: memory.measured > 0 ? formatBytes(t, language, memory.used) : "–",
      foot: t(memory.measured > 0 ? "directory.fact_memory_foot" : "directory.fact_memory_none"),
    },
    {
      icon: "archive",
      label: t("directory.fact_backup"),
      value: overview.data ? backupWord(t, backup) : "–",
      foot: lastSuccess !== null ? ago(t, lastSuccess, now) : "",
    },
  ];
  return <FactStrip facts={facts} />;
}

function versionFoot(t: Translate, versions: readonly string[]): string {
  if (versions.length === 0) {
    return t("directory.fact_version_none");
  }
  return versions.length === 1 ? t("directory.fact_version_foot") : versions.join(" · ");
}

// Un déploiement raté (R-D2-11) : sa bande, puis ses sorties sous elle, sur
// l'écran même. La sortie est celle du dernier ordre du service quand c'est
// le run de la version ratée ; sinon la raison seule.
function ServiceFailure({ service, releases }: { service: DeclaredServiceDetail; releases: ServiceReleasesResponse | null }) {
  const t = useT();
  const lastRun = useDeployPlan(service.origin === "compose" ? service.id : null).data?.last_run ?? null;
  const captures = useServiceDiagnosis(service.id).data?.logs.captures ?? [];
  const band = releases === null ? null : failureBandOf(releases);
  if (band === null) {
    return null;
  }
  const output = lastRun !== null && lastRun.id === band.release.run_id ? lastRun.output : [];
  return (
    <>
      <Note tone={band.tone}>{band.key !== null ? t(band.key) : reasonText(t, band.release.reason)}</Note>
      <FailureExits run={{ reason: band.release.reason, output, captures }} />
    </>
  );
}

// Le bandeau « N modifications attendent le prochain déploiement » : le
// serveur compare la déclaration à la version active, l'écran compte.
function PendingChanges({ count }: { count: number }) {
  const t = useT();
  if (count === 0) {
    return null;
  }
  return (
    <Note tone="warn">
      <b>{count === 1 ? t("directory.releases_pending_one") : t("directory.releases_pending", count)}</b> {t("directory.releases_pending_text")}
    </Note>
  );
}

// L'onglet Versions : chaque déploiement envoyé, la plus récente en tête,
// chacune renommable, et « Revenir » sur une ancienne.
function ServiceReleases({ serviceID, serviceName, releases }: { serviceID: string; serviceName: string; releases: ServiceReleasesResponse }) {
  const t = useT();
  const now = useNow(60_000);
  return (
    <Card>
      <CardHeader title={t("directory.tab_versions")} aside={t("directory.releases_text")} />
      <ReleaseTimeline serviceID={serviceID} serviceName={serviceName} releases={releases.releases} now={now} />
    </Card>
  );
}

// Les journaux : un choix de conteneur quand il y en a plusieurs, puis la
// visionneuse de celui-là.
function ServiceLogs({ containers }: { containers: readonly Container[] }) {
  const t = useT();
  const [chosen, setChosen] = useState(containers[0]?.id ?? "");
  const current = containers.find((container) => container.id === chosen) ?? containers[0];
  if (current === undefined) {
    return null;
  }
  return (
    <>
      {containers.length > 1 && (
        <Choice
          label={t("directory.logs_container")}
          name="service-logs-container"
          choices={containers.map((container) => container.id)}
          value={current.id}
          text={(id) => containers.find((container) => container.id === id)?.name ?? id}
          onChange={setChosen}
        />
      )}
      <LogsCard containerID={current.id} machineID={current.machine_id} />
    </>
  );
}

// L'onglet Vue : à gauche ce qui répond à « est-ce que ça marche ? », à
// droite les faits du service ; sur un téléphone les faits passent après.
function ServiceOverview({ service, projects, gap }: { service: DeclaredServiceDetail; projects: Project[]; gap: ServiceGap | undefined }) {
  const t = useT();
  const showMachine = useShowsMachine();
  const names = projectNames(projects);
  // « Déployer » de « Nouveau service » a déclaré puis échoué à déployer : son
  // refus s'affiche ici, au-dessus de la carte qui sait redéployer.
  const deployFailure = deployFailureOf(useLocation().state);
  return (
    <div className="service-columns">
      <div className="service-main">
        <Failure error={deployFailure} />
        <PublicURLSettle serviceID={service.id} publicURL={service.public_url} settlement={service.public_url_settlement} />
        <AlertsCard serviceID={service.id} />
        <ServiceHealthCard serviceID={service.id} />
        <Card className="scroll-x">
          <CardHeader title={t("directory.units_title")} aside={t("directory.units_text")} />
          {service.units.length > 0 ? (
            <Table>
              <thead>
                <tr>
                  <th>{t(service.origin === "compose" ? "directory.col_compose_service" : "directory.col_unit")}</th>
                  <th className="wide-only">{t("directory.col_image")}</th>
                  <th>{t("directory.col_version")}</th>
                  {service.origin !== "compose" && <th className="wide-only">{t(service.origin === "binary" ? "directory.col_systemd" : "directory.col_container")}</th>}
                  <th className="th-end wide-only">{t("directory.col_ports")}</th>
                  {service.origin === "binary" && <th>{t("directory.col_unit_state")}</th>}
                  <th>{t("directory.update_policy_label")}</th>
                  <th>{t("gap.column")}</th>
                </tr>
              </thead>
              <tbody>
                {service.units.map((unit) => (
                  <tr key={unit.id}>
                    <td className="mono">{unit.name}</td>
                    <td className="mono wide-only">{unit.image !== "" ? <ImageName image={unit.image} /> : "—"}</td>
                    <td className="mono">{unit.version !== "" ? unit.version : "—"}</td>
                    {service.origin !== "compose" && <td className="mono wide-only">{unitKeyOf(unit, service.origin)}</td>}
                    <td className="mono td-end wide-only">{unit.ports.length > 0 ? formatUnitPorts(unit.ports) : needsPort(unit.kind, unit.ports) ? <PortToDeclare serviceID={service.id} /> : "—"}</td>
                    {service.origin === "binary" && <td>{unit.observed !== null ? <ObservedState observed={unit.observed} /> : <span className="muted">—</span>}</td>}
                    <td>{unit.kind === "container" ? t(`update.policy_${unit.update_policy}`) : <span className="muted">—</span>}</td>
                    <td>{unitGap(gap, unit.id)}</td>
                  </tr>
                ))}
              </tbody>
            </Table>
          ) : (
            <Empty text={t("directory.units_empty")} />
          )}
        </Card>
        <AttachedContainers gap={gap} />
        <ServiceLinks serviceID={service.id} />
        <BindingsCard links={service.links} />
        {showsDeploy(service) && <ModelUpdateCard serviceID={service.id} machineID={service.machine_id} />}
        {showsDeploy(service) && <DeployCard serviceID={service.id} serviceName={service.name} />}
      </div>
      <aside className="service-aside">
        <Card>
          <CardHeader title={t("tab.summary")} />
          <CardBody gap={10}>
            {showMachine && <KeyValue label={t("directory.field_machine")} value={<Link to={`/machines/${service.machine_id}`}>{service.machine_name}</Link>} />}
            <KeyValue
              label={t("directory.field_category")}
              value={
                <>
                  {t(`directory.category_${service.category_shown}`)}
                  {service.category === "" && <span className="muted"> · {t("directory.category_deduced_note")}</span>}
                </>
              }
            />
            <KeyValue label={t("directory.field_nature")} value={t(`directory.nature_${service.nature}`)} />
            <KeyValue label={t("directory.field_origin")} value={t(`directory.origin_${service.origin}`)} />
            {service.compose_project !== "" && <KeyValue label={t("directory.field_compose_project")} value={service.compose_project} mono />}
            {service.public_url !== "" && (
              <KeyValue
                label={t("directory.field_public_url")}
                value={
                  <a href={service.public_url} target="_blank" rel="noopener noreferrer">
                    {service.public_url}
                  </a>
                }
                mono
              />
            )}
            <KeyValue label={t("directory.field_declared_by")} value={t(`directory.declared_by_${service.declared_by}`)} />
            <KeyValue label={t("directory.field_created")} value={formatClock(service.created_at)} mono />
            <KeyValue label={t("directory.field_updated")} value={formatClock(service.updated_at)} mono />
          </CardBody>
        </Card>
        <Card>
          <CardHeader title={t("directory.links_title")} aside={t("directory.links_text")} />
          <CardBody gap={10}>
            <KeyValue
              label={t("directory.field_provides")}
              value={
                service.provides.length === 0 ? (
                  <span className="muted">—</span>
                ) : (
                  <span className="cluster">
                    {service.provides.map((capability) => (
                      <Pill key={capability} tone="accent" dot={false}>
                        {t(`directory.provides_${capability}`)}
                      </Pill>
                    ))}
                  </span>
                )
              }
            />
            <KeyValue
              label={t("directory.field_projects")}
              value={
                service.project_id === "" ? (
                  <span className="muted">—</span>
                ) : (
                  <Link to={projectPagePath(service.project_id)}>{names.get(service.project_id) ?? service.project_id}</Link>
                )
              }
            />
          </CardBody>
        </Card>
      </aside>
    </div>
  );
}

// Le bloc « Santé » : le dossier de diagnostic du service, tel que le serveur
// le rend.
function ServiceHealthCard({ serviceID }: { serviceID: string }) {
  const diagnosis = useServiceDiagnosis(serviceID).data;
  const now = useNow(60_000);
  return diagnosis === null ? null : <ServiceHealth document={diagnosis} now={now} />;
}

// « Déployer » : un service Compose que Kagu déploie. Lancé à la main, son
// bouton est « Prendre en main » ; « Compose à vous » n'a pas cette carte.
function showsDeploy(service: DeclaredService): boolean {
  return service.mark === "" && service.origin === "compose";
}

// Un binaire sans port : le relevé systemd ne dit pas où il écoute. Le lien
// ouvre la modification directement sur l'étape des unités.
function PortToDeclare({ serviceID }: { serviceID: string }) {
  const t = useT();
  return (
    <Link to={`/services/annuaire/${serviceID}/modifier?etape=units`} title={t("directory.port_to_declare_help")}>
      {t("directory.port_to_declare")}
    </Link>
  );
}

// L'état d'une unité binaire d'après le relevé de sa machine : en marche, en
// échec, absente de la machine, ou pas encore relevée. Une absence dit quoi
// vérifier.
function ObservedState({ observed }: { observed: ObservedUnit }) {
  const t = useT();
  const pill = observedPill(observed);
  const help = observed.presence === "missing" ? t("systemd.presence_missing_help") : observed.presence === "unknown" ? t("systemd.presence_unknown_help") : undefined;
  return (
    <span className="cluster" title={help}>
      <Pill tone={pill.tone}>{t(pill.key)}</Pill>
      {observed.presence === "found" && <span className="secondary">{t(`systemd.sub_${observed.sub}`)}</span>}
    </span>
  );
}

// L'état d'une unité, ou un tiret tant que l'écart n'est pas lu.
function unitGap(gap: ServiceGap | undefined, unitID: string) {
  const unit = gap?.units.find((candidate) => candidate.unit_id === unitID);
  return unit ? <GapPill state={unit.state} weak={unit.weak} observed={gap?.observed ?? true} /> : <span className="muted">—</span>;
}

// Les conteneurs que les machines montrent pour ce service, avec le verdict
// de chacun face à son unité et, quand il n'est pas conforme, pourquoi.
function AttachedContainers({ gap }: { gap: ServiceGap | undefined }) {
  const t = useT();
  const rows = (gap?.units ?? []).flatMap((unit) => unit.containers.map((container) => ({ unit, container })));
  return (
    <Card className="scroll-x">
      <CardHeader title={t("gap.column")} />
      {rows.length > 0 ? (
        <Table>
          <thead>
            <tr>
              <th>{t("directory.col_unit")}</th>
              <th>{t("directory.col_container")}</th>
              <th className="wide-only">{t("directory.col_image")}</th>
              <th>{t("gap.column")}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ unit, container }) => (
              <tr key={container.id}>
                <td className="mono">{unit.name}</td>
                <td>
                  <Link className="mono" to={`/services/conteneurs/${container.id}`}>
                    {container.name}
                  </Link>
                </td>
                <td className="mono wide-only">
                  <ImageName image={container.image} />
                </td>
                <td>
                  <span className="stack">
                    <GapPill state={container.verdict} weak={container.match_level === "name"} observed={gap?.observed ?? true} />
                    <span className="secondary">
                      {container.reason !== "" && `${t(`gap.reason_${container.reason}`)} · `}
                      {container.match_level !== "" && t(`gap.level_${container.match_level}`)}
                    </span>
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      ) : (
        <Empty text={t("gap.containers_none")} />
      )}
    </Card>
  );
}

// Ce qui vise ce service : tant qu'une sonde ou un composant de statut le
// vise, il ne se supprime pas.
// Les alertes ouvertes qui portent ce service ; le silence se pose d'ici
// sur le service entier.
function AlertsCard({ serviceID }: { serviceID: string }) {
  const t = useT();
  const alerts = useAlerts();
  const mine = (alerts.data?.alerts ?? []).filter((alert) => alert.service_id === serviceID);
  const mute = (
    <Button small variant="ghost" icon="pause" to={`${newMutePath}?target_kind=service&target_id=${encodeURIComponent(serviceID)}`}>
      {t("alerts.silence")}
    </Button>
  );
  return (
    <Card>
      <CardHeader title={t("directory.alerts_title")} aside={mute} />
      {mine.length === 0 ? (
        <CardBody>
          <span className="secondary">{t("directory.alerts_none")}</span>
        </CardBody>
      ) : (
        <List>
          {mine.map((alert) => (
            <AlertRow key={alert.id} alert={alert} compact />
          ))}
        </List>
      )}
    </Card>
  );
}

function BindingsCard({ links }: { links: ServiceBindings }) {
  const t = useT();
  return (
    <Card>
      <CardHeader title={t("directory.bound_title")} />
      <CardBody gap={10}>
        {!hasBindings(links) ? (
          <span className="secondary">{t("directory.links_none")}</span>
        ) : (
          <>
            <BindingList label={t("directory.links_probes")} objects={links.probes} to={(object) => probePath(object.id)} />
            <BindingList label={t("directory.links_components")} objects={links.components} to={(object) => componentLookupPath(object.id)} />
          </>
        )}
      </CardBody>
    </Card>
  );
}

function BindingList({ label, objects, to }: { label: string; objects: BoundObject[]; to: (object: BoundObject) => string }) {
  if (objects.length === 0) {
    return null;
  }
  return (
    <KeyValue
      label={label}
      value={
        <span className="cluster">
          {objects.map((object) => (
            <Link key={object.id} to={to(object)}>
              {object.name}
            </Link>
          ))}
        </span>
      }
    />
  );
}

// Les gestes du projet quand sa page n'existe pas (un seul service, un seul
// environnement) : ils passent au menu de son service, sous son nom.
function ProjectMenu({ project }: { project: Project }) {
  const t = useT();
  const gestures = useProjectGestures(project);
  return (
    <>
      <MoreMenu actions={gestures.actions} label={t("project.menu", project.name)} />
      {gestures.dialog}
    </>
  );
}

// Modifier, ou supprimer après confirmation sur le plan : les projets
// restent, seul le lien s'efface. Un service que des sondes ou des
// composants visent ne se supprime pas : le plan les nomme, et un 409 reçu
// quand même (le lien est apparu entre-temps) montre le plan du serveur.
// Ses conteneurs qui tournent reviennent en proposition ; « Supprimer et
// ignorer » les dit voulus du même geste (pas pour un binaire, qui n'a pas de
// conteneur).
function Actions({ service, projects, canAddFile }: { service: DeclaredServiceDetail; projects: Project[]; canAddFile: boolean }) {
  const t = useT();
  const navigate = useNavigate();
  const [removing, setRemoving] = useState<"delete" | "ignore" | null>(null);
  const [moving, setMoving] = useState(false);
  const [addingFile, setAddingFile] = useState(false);
  const ignoring = removing === "ignore";
  return (
    <>
      {service.mark === "unmanaged" && <AdoptButton service={service} title={t("service.unmanaged_hint")} />}
      {service.adopting && <AdoptButton service={service} />}
      <Button icon="archive" onClick={() => setMoving(true)}>
        {t("directory.move")}
      </Button>
      {moving && <MoveDialog service={service} projects={projects} onClose={() => setMoving(false)} />}
      <Button icon="settings" to={`/services/annuaire/${service.id}/modifier`}>
        {t("directory.edit")}
      </Button>
      {service.origin !== "binary" && (
        <Button variant="danger" icon="x" onClick={() => setRemoving("ignore")}>
          {t("directory.delete_ignore")}
        </Button>
      )}
      <Button variant="danger" icon="x" onClick={() => setRemoving("delete")}>
        {t("directory.delete")}
      </Button>
      {canAddFile && <MoreMenu actions={[{ label: t("service.add_file"), onSelect: () => setAddingFile(true) }]} />}
      {addingFile && <AddFile service={service} onClose={() => setAddingFile(false)} />}
      {removing !== null && (
        <DeletePlanDialog
          question={t(ignoring ? "directory.delete_ignore_confirm" : "directory.delete_confirm", service.name)}
          confirmLabel={t(ignoring ? "directory.delete_ignore" : "directory.delete")}
          loadPlan={() => fetchDeclaredServiceDeletePlan(service.id)}
          perform={() => deleteDeclaredService(service.id, ignoring)}
          topic="directory"
          onDone={() => void navigate("/services")}
          onClose={() => setRemoving(null)}
        />
      )}
    </>
  );
}

// « Prendre en main » : la page lit les noms du .env par l'agent, donc le
// bouton se grise, raison à côté, quand la machine est hors ligne.
function AdoptButton({ service, title }: { service: DeclaredServiceDetail; title?: string }) {
  const t = useT();
  return (
    <AgentGate machineIDs={[service.machine_id]}>
      {(offline) => (
        <Button variant="primary" icon="box" to={adoptPath(service.id)} title={title} disabled={offline}>
          {t("service.adopt")}
        </Button>
      )}
    </AgentGate>
  );
}

// « Ranger » : choisir le projet, ou en taper un nouveau ; l'environnement
// n'est demandé que si le projet en a plusieurs. Rien ne bouge sur la
// machine : seul le rangement change (R-C1-4).
function MoveDialog({ service, projects, onClose }: { service: DeclaredServiceDetail; projects: Project[]; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const place = usePlaceChoice(service, projects);
  const destination = place.destination;
  const submit = () => {
    if (destination !== null) {
      action.run(() => moveService(service.id, destination), { topic: "directory", onDone: onClose });
    }
  };
  return (
    <ModalForm
      title={t("directory.move_title", service.name)}
      onClose={onClose}
      dirty={place.dirty}
      onSubmit={submit}
      submitLabel={t("directory.move")}
      submitIcon="archive"
      busy={action.busy}
      canSubmit={destination !== null}
      error={action.error}
    >
      <p className="secondary">{t("directory.move_text")}</p>
      <PlaceFields choice={place} projects={projects} idPrefix="move" />
    </ModalForm>
  );
}
