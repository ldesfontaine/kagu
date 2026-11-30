import { useState } from "react";
import { Link, Navigate, Outlet, useNavigate, useParams } from "react-router";

import { useAlerts } from "../api/alerts";
import { useBackupOverview } from "../api/backups";
import { useMachineContainers, type Container } from "../api/containers";
import {
  deleteDeclaredService,
  fetchDeclaredServiceDeletePlan,
  moveService,
  useDeclaredService,
  useGaps,
  useProjects,
  type DeclaredServiceDetail,
  type BoundObject,
  type ObservedUnit,
  type Project,
  type ServiceGap,
  type ServiceBindings,
} from "../api/directory";
import { Breadcrumb } from "../components/Breadcrumb";
import { Choice } from "../components/Choice";
import { ExternalLink } from "../components/ExternalLink";
import { FactStrip } from "../components/FactStrip";
import { LogViewer } from "../components/LogViewer";
import { ObjectHead } from "../components/ObjectHead";
import { TabNav } from "../components/TabNav";
import { Button } from "../components/Button";
import { Field, Input } from "../components/Field";
import { ModalForm } from "../components/ModalForm";
import { Select } from "../components/Select";
import { Card, CardBody, CardHeader, Empty, KeyValue } from "../components/Card";
import { DeployCard } from "../components/DeployCard";
import { ImageName } from "../components/ImageName";
import { CategoryPill } from "../components/CategoryPill";
import { DeletePlanDialog } from "../components/DeletePlanDialog";
import { Loaded } from "../components/Loaded";
import { MoreMenu } from "../components/MoreMenu";
import { GapPill } from "../components/GapPill";
import { ServiceLinks } from "../components/ServiceLinks";
import { Pill } from "../components/Pill";
import { List, Table } from "../components/Table";
import { useAction } from "../hooks/useAction";
import { useShowsMachine } from "../hooks/useShowsMachine";
import { useNow } from "../hooks/useNow";
import { useI18n, useT } from "../i18n/context";
import { nextRunAt, serviceSource, sourceStatus } from "../lib/backupOverview";
import { containersByService, memoryInUse } from "../lib/containers";
import { counted } from "../lib/counted";
import { projectHasPage, projectPagePath, serviceCrumbs, servicePath, showsEnvironments } from "../lib/hierarchy";
import { isServiceTab, serviceTabPath, serviceTabsOf } from "../lib/serviceTabs";
import { mainEnvironmentOf } from "../lib/projects";
import { addressHost, formatUnitPorts, hasBindings, projectNames, unitKeyOf } from "../lib/directory";
import { needsPort, observedPill } from "../lib/systemd";
import { newMutePath } from "../lib/alerts";
import { componentLookupPath } from "../lib/status";
import { probePath } from "../lib/probes";
import { formatClock, formatWhen } from "../lib/time";
import { formatBytes } from "../lib/units";
import { AlertRow } from "./alerts/AlertRow";
import { NotFound } from "./NotFound";
import { useProjectGestures } from "./projects/projectGestures";
import "./DeclaredService.scss";

// La fiche d'un service déclaré (06 §4.6) : le fil, l'en-tête, la bande de
// faits, les onglets. Vue : ses conteneurs et l'écart avec ce que sa machine
// montre, ses alertes ouvertes, ses liens, son déploiement ; à droite, ses
// faits et ce qui le lie (sondes et composants de statut). Journaux : le
// journal de chacun de ses conteneurs.
export function DeclaredServicePage() {
  const { id = "", tab = "" } = useParams();
  const service = useDeclaredService(id);
  const projects = useProjects();
  // L'écart se lit pour la machine du service ; le service s'y retrouve par son id.
  const gaps = useGaps(service.data ? { machineID: service.data.machine_id, projectID: "" } : null);
  if (!isServiceTab(tab)) {
    return <NotFound />;
  }
  return (
    <Loaded resource={service}>
      {(data) => (
        <DeclaredServiceView service={data} tab={tab} projects={projects.data?.projects ?? []} gap={gaps.data?.services.find((candidate) => candidate.service_id === data.id)} />
      )}
    </Loaded>
  );
}

// Le fil est celui du projet, le même d'où qu'on vienne (06 §1.2) ; la
// machine n'en est pas un segment, et ne se nomme qu'à partir de la
// deuxième (R-OBJ-10). La bande et les onglets restent sur chaque onglet.
function DeclaredServiceView({ service, tab, projects, gap }: { service: DeclaredServiceDetail; tab: string; projects: Project[]; gap: ServiceGap | undefined }) {
  const t = useT();
  const showMachine = useShowsMachine();
  const project = projects.find((candidate) => candidate.id === service.project_id);
  const machineContainers = useMachineContainers(service.machine_id);
  const containers = containersByService(machineContainers.data?.containers ?? []).get(service.id) ?? [];
  const tabs = serviceTabsOf(containers.length);
  // Journaux sans conteneur : l'onglet n'existe pas, son adresse mène à Vue
  // une fois les conteneurs lus.
  if (machineContainers.data !== null && !tabs.some((candidate) => candidate.slug === tab)) {
    return <Navigate to={servicePath(service.id)} replace />;
  }
  return (
    <div className="service-page">
      <Breadcrumb crumbs={serviceCrumbs(t, service, project)} />
      <ObjectHead
        title={service.name}
        state={
          <span className="cluster">
            {gap && <GapPill state={gap.state} weak={gap.weak} observed={gap.observed} />}
            <CategoryPill service={service} />
          </span>
        }
        line={
          <span className="meta">
            {service.title !== "" && (
              <>
                <span>{service.title}</span>
                <span className="sep" />
              </>
            )}
            {showMachine && (
              <>
                <Link to={`/machines/${service.machine_id}`}>{t("directory.on_machine", service.machine_name)}</Link>
                <span className="sep" />
              </>
            )}
            <span>{t(`directory.origin_${service.origin}`)}</span>
          </span>
        }
        actions={
          <>
            <Actions service={service} projects={projects} />
            {project !== undefined && !projectHasPage(project) && <ProjectMenu project={project} />}
          </>
        }
      />
      <ServiceFacts service={service} containers={containers} />
      <TabNav tabs={tabs.map((candidate) => ({ to: serviceTabPath(service.id, candidate.slug), key: candidate.label }))} />
      {tab === "journaux" ? <ServiceLogs containers={containers} /> : <ServiceOverview service={service} projects={projects} gap={gap} />}
      {/* La fenêtre de l'adresse : modifier le service. */}
      <Outlet />
    </div>
  );
}

// La bande de faits (06 §4.6) : Adresse, Version, Mémoire, Sauvegarde. La
// version est celle du premier conteneur déclaré ; la mémoire, ce que ses
// conteneurs occupent d'après leur dernière mesure ; la sauvegarde, la
// prochaine copie, et dessous l'état de sa source dans l'aperçu des
// sauvegardes.
function ServiceFacts({ service, containers }: { service: DeclaredServiceDetail; containers: Container[] }) {
  const t = useT();
  const { language } = useI18n();
  const now = useNow();
  const backups = useBackupOverview();
  const first = service.units[0];
  const memory = memoryInUse(containers);
  const source = backups.data === null ? undefined : serviceSource(backups.data.sources, service.id);
  const backupStatus = source === undefined ? "none" : sourceStatus(source);
  const nextBackup = source === undefined ? null : nextRunAt([source], now);
  return (
    <FactStrip
      facts={[
        {
          icon: "globe",
          label: t("directory.fact_address"),
          value: service.public_url !== "" ? <ExternalLink href={service.public_url}>{addressHost(service.public_url)}</ExternalLink> : "–",
          foot: service.public_url !== "" ? t("directory.fact_address_foot") : t("directory.fact_address_none"),
        },
        {
          icon: "box",
          label: t("directory.fact_version"),
          value: first !== undefined && first.version !== "" ? first.version : "–",
          foot: first === undefined ? t("directory.units_empty") : service.units.length > 1 ? t("directory.fact_version_foot_more", first.name, service.units.length - 1) : first.name,
        },
        {
          icon: "memory",
          label: t("directory.fact_memory"),
          value: memory === null ? "–" : formatBytes(t, language, memory),
          foot: memory === null ? t("directory.fact_memory_none") : counted(t, "directory.fact_memory_foot", containers.filter((container) => container.current !== null).length),
        },
        {
          icon: "archive",
          label: t("directory.fact_backup"),
          value: nextBackup === null ? "–" : formatWhen(nextBackup, now),
          foot: backups.data === null ? "" : t(`backup.status_${backupStatus}`),
          to: "/sauvegardes",
        },
      ]}
    />
  );
}

// L'onglet Vue : la colonne principale, et à droite les faits du service
// (sous ses tuiles sur un téléphone).
function ServiceOverview({ service, projects, gap }: { service: DeclaredServiceDetail; projects: Project[]; gap: ServiceGap | undefined }) {
  return (
    <div className="service-columns">
      <div className="service-main">
        <UnitsCard service={service} gap={gap} />
        <AttachedContainers gap={gap} />
        <AlertsCard serviceID={service.id} />
        <ServiceLinks serviceID={service.id} />
        {service.origin === "compose" && <DeployCard serviceID={service.id} />}
      </div>
      <aside className="service-aside">
        <SummaryCard service={service} />
        <RoleCard service={service} projects={projects} />
        <BindingsCard links={service.links} />
      </aside>
    </div>
  );
}

function SummaryCard({ service }: { service: DeclaredServiceDetail }) {
  const t = useT();
  const showMachine = useShowsMachine();
  return (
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
  );
}

function RoleCard({ service, projects }: { service: DeclaredServiceDetail; projects: Project[] }) {
  const t = useT();
  const names = projectNames(projects);
  return (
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
  );
}

function UnitsCard({ service, gap }: { service: DeclaredServiceDetail; gap: ServiceGap | undefined }) {
  const t = useT();
  return (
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
  );
}

// L'onglet Journaux : une puce par conteneur quand il y en a plusieurs, puis
// le journal de celui qui est choisi.
function ServiceLogs({ containers }: { containers: Container[] }) {
  const t = useT();
  const [chosenID, setChosenID] = useState("");
  const chosen = containers.find((container) => container.id === chosenID) ?? containers[0];
  if (chosen === undefined) {
    return null;
  }
  const names = new Map(containers.map((container) => [container.id, container.name]));
  return (
    <Card>
      <CardHeader
        title={t("container.logs_title")}
        aside={
          containers.length > 1 && (
            <Choice label={t("directory.logs_container")} name="service-logs" choices={containers.map((container) => container.id)} value={chosen.id} text={(id) => names.get(id) ?? id} onChange={setChosenID} />
          )
        }
      />
      <LogViewer key={chosen.id} containerID={chosen.id} machineID={chosen.machine_id} />
    </Card>
  );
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
function Actions({ service, projects }: { service: DeclaredServiceDetail; projects: Project[] }) {
  const t = useT();
  const navigate = useNavigate();
  const [removing, setRemoving] = useState<"delete" | "ignore" | null>(null);
  const [moving, setMoving] = useState(false);
  const ignoring = removing === "ignore";
  return (
    <>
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

// La valeur du choix « un projet nouveau », qu'aucun identifiant de projet ne
// porte.
const newProjectChoice = "";

// « Ranger » : choisir le projet, ou en taper un nouveau ; l'environnement
// n'est demandé que si le projet en a plusieurs. Rien ne bouge sur la
// machine : seul le rangement change (R-C1-4).
function MoveDialog({ service, projects, onClose }: { service: DeclaredServiceDetail; projects: Project[]; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const [projectID, setProjectID] = useState(service.project_id !== "" ? service.project_id : (projects[0]?.id ?? newProjectChoice));
  const [projectName, setProjectName] = useState("");
  const project = projects.find((candidate) => candidate.id === projectID);
  const [environmentID, setEnvironmentID] = useState(service.environment_id);
  const chosenEnvironment = project?.environments.find((environment) => environment.id === environmentID) ?? (project && mainEnvironmentOf(project));
  const submit = () => {
    const to = project === undefined ? { project_name: projectName.trim() } : { environment_id: chosenEnvironment?.id ?? "" };
    action.run(() => moveService(service.id, to), { topic: "directory", onDone: onClose });
  };
  const projectOptions = [
    ...projects.map((candidate) => ({ value: candidate.id, label: candidate.name })),
    { value: newProjectChoice, label: t("directory.move_new_project") },
  ];
  return (
    <ModalForm
      title={t("directory.move_title", service.name)}
      onClose={onClose}
      dirty={projectID !== service.project_id || projectName !== ""}
      onSubmit={submit}
      submitLabel={t("directory.move")}
      submitIcon="archive"
      busy={action.busy}
      canSubmit={project !== undefined ? chosenEnvironment !== undefined : projectName.trim() !== ""}
      error={action.error}
    >
      <p className="secondary">{t("directory.move_text")}</p>
      <Field label={t("project.col_project")} htmlFor="move-project">
        <Select id="move-project" value={projectID} options={projectOptions} onChange={setProjectID} />
      </Field>
      {project === undefined && (
        <Field label={t("project.name_label")} htmlFor="move-project-name" help={t("project.name_help")}>
          <Input id="move-project-name" mono type="text" value={projectName} onChange={(event) => setProjectName(event.target.value)} placeholder={t("project.name_placeholder")} />
        </Field>
      )}
      {project !== undefined && showsEnvironments(project) && (
        <Field label={t("project.environment_label")} htmlFor="move-environment">
          <Select
            id="move-environment"
            value={chosenEnvironment?.id ?? ""}
            options={project.environments.map((environment) => ({ value: environment.id, label: environment.name }))}
            onChange={setEnvironmentID}
          />
        </Field>
      )}
    </ModalForm>
  );
}
