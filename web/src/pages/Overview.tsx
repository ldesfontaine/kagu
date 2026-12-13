import { Link } from "react-router";

import type { AlertCounts } from "../api/alerts";
import { useAttention, type AttentionLine } from "../api/attention";
import { useBackupOverview } from "../api/backups";
import { useCounts, type Counts } from "../api/counts";
import { useDeclaredServices, useShownProjects } from "../api/directory";
import { useFirstSteps } from "../api/firstSteps";
import { useMachines, type Machine } from "../api/machines";
import { useCurrentResources } from "../api/resources";
import { ActionButton } from "../components/ActionButton";
import { Card, CardBody, CardHeader, EmptyCard, EmptyLine, Stat } from "../components/Card";
import { Fold } from "../components/Disclosure";
import { Failure } from "../components/Failure";
import { FirstSteps } from "../components/FirstSteps";
import { MachineMaintenanceBand } from "../components/MachineMaintenance";
import { JoinNeedsDomain } from "../components/JoinNeedsDomain";
import { PageHead } from "../components/PageHead";
import { Pill } from "../components/Pill";
import { List, RowText, RowWhen } from "../components/Table";
import { TileGrid } from "../components/Tile";
import { VerbRequestsCard } from "../components/VerbRequestsCard";
import { useNow } from "../hooks/useNow";
import { useCertificateThresholds, useT } from "../i18n/context";
import { certificateTone, daysUntil } from "../lib/certificates";
import { verdictOf } from "../lib/backupOverview";
import { counted } from "../lib/counted";
import { newServicePath, projectsPath } from "../lib/hierarchy";
import { liveMachines, machinesSubtitle, servicesPerMachine } from "../lib/machines";
import { ago } from "../lib/time";
import { MachineTile } from "./machines/MachineTiles";
import { ProjectTile } from "./projects/ProjectTile";
import "./Overview.scss";

// « Ce qui tourne » montre six tuiles de chaque sorte au plus ; « Tout voir »
// mène à la liste entière (06 §4.3).
const runningTiles = 6;

// La tuile des sauvegardes : combien de sources ont une copie à jour, et ce qui
// demande un geste. Elle mène à la page ; sans source, elle n'est pas là.
function BackupsTile() {
  const t = useT();
  const overview = useBackupOverview();
  const sources = overview.data?.sources ?? [];
  if (sources.length === 0) {
    return null;
  }
  const verdict = verdictOf(sources);
  return (
    <Stat
      compact
      wrap
      icon="archive"
      to="/sauvegardes"
      label={t("module.backups")}
      value={verdict.protectedCount}
      foot={
        verdict.failed > 0 ? (
          <Pill tone="danger" small>
            {counted(t, "backup.verdict_failed", verdict.failed)}
          </Pill>
        ) : verdict.attention > 0 ? (
          <Pill tone="warn" small>
            {counted(t, "backup.verdict_attention", verdict.attention)}
          </Pill>
        ) : (
          t("backup.verdict_of_ok", verdict.total)
        )
      }
    />
  );
}

// La carte « À traiter » : la liste du serveur, telle quelle (R-G1-11). Un
// pli par genre, son titre et son compte ; un clic le déplie sur ses lignes
// (décision de Lucas, 29/11/2026). Elle n'en trie, n'en regroupe, n'en filtre
// ni n'en complète aucune : c'est la même qu'un agent IA lit. Chaque ligne
// mène à l'écran du geste ; vide, la carte le dit.
function AttentionCard() {
  const t = useT();
  const attention = useAttention();
  const groups = attention.data?.groups;
  return (
    <Card>
      <CardHeader title={t("attention.title")} />
      <Failure error={attention.error} />
      {groups !== undefined && (
        <CardBody>
          {groups.length === 0 && <EmptyLine text={t("attention.empty")} />}
          {groups.map((group) => (
            <Fold key={group.kind} label={t(`attention.kind_${group.kind}`)} hint={String(group.lines.length)} initiallyOpen={false}>
              <List>
                {group.lines.map((line) => (
                  <AttentionRow key={`${line.object.type}:${line.object.id}:${line.screen}`} line={line} />
                ))}
              </List>
            </Fold>
          ))}
        </CardBody>
      )}
    </Card>
  );
}

// Une ligne : une alerte se lit par son titre puis son objet ; une demande ou
// une machine, par son nom.
function AttentionRow({ line }: { line: AttentionLine }) {
  const t = useT();
  const now = useNow();
  const alertTitle = line.alert_kind === undefined ? null : t(`alert.kind_${line.alert_kind}`);
  return (
    <div className="row">
      <RowText title={<Link to={line.screen}>{alertTitle ?? line.object.name}</Link>}>{alertTitle === null ? undefined : line.object.name}</RowText>
      <RowWhen>{ago(t, line.since, now)}</RowWhen>
    </div>
  );
}

// La tuile Alertes : le nombre d'ouvertes, et en pied ce qui reste à lire.
// Laquelle presse, « À traiter » le dit, rangé par le serveur (R-G1-11).
function AlertsTile({ counts }: { counts: Counts | null }) {
  const t = useT();
  const alerts = counts?.alerts;
  return <Stat compact wrap icon="bell" label={t("alerts.title")} value={alerts?.open ?? "–"} foot={alerts === undefined ? "–" : <AlertsFoot alerts={alerts} />} to="/alertes" />;
}

function AlertsFoot({ alerts }: { alerts: AlertCounts }) {
  const t = useT();
  if (alerts.open === 0) {
    return <>{t("alerts.overview_none")}</>;
  }
  if (alerts.unacknowledged === 0) {
    return <>{t("overview.alerts_acknowledged")}</>;
  }
  return (
    <Pill tone="danger" small>
      {t("overview.alerts_unacknowledged", alerts.unacknowledged)}
    </Pill>
  );
}

// Le pied de la carte Disponibilité dit une chose à la fois, la plus pressante :
// une sonde hors ligne, puis un certificat déjà expiré, puis un qui
// approche de sa fin, puis que tout va bien. Un seul fait, celui qui
// appelle une action.
function AvailabilityFoot({ counts }: { counts: Counts }) {
  const t = useT();
  const now = useNow();
  const thresholds = useCertificateThresholds();
  const certificates = counts.certificates;
  if (counts.probes.attention > 0) {
    return (
      <Pill tone="danger" small>
        {t("overview.probes_attention", counts.probes.attention)}
      </Pill>
    );
  }
  if (certificates.expired > 0) {
    const key = certificates.expired === 1 ? "overview.certificate_expired" : "overview.certificates_expired";
    return (
      <Pill tone="danger" small>
        {t(key, certificates.expired)}
      </Pill>
    );
  }
  const soonest = certificates.soonest_expires_at;
  if (certificates.expiring > 0 && soonest !== null) {
    const days = daysUntil(soonest, now);
    const key = certificates.expiring === 1 ? "overview.certificate_expiring" : "overview.certificates_expiring";
    const text = certificates.expiring === 1 ? t(key, days) : t(key, certificates.expiring, days);
    return (
      <Pill tone={certificateTone(days, thresholds)} small title={text}>
        {text}
      </Pill>
    );
  }
  return <>{t("overview.probes_ok")}</>;
}

// La bande de chiffres (DS 03b) : machines, conteneurs, disponibilité, tâches,
// sauvegardes, alertes ; chacune mène à sa liste. Aucun libellé n'y est coupé :
// six sur une rangée quand la page en a la place, sinon trois, puis deux.
function OverviewStats() {
  const t = useT();
  const counts = useCounts().data;
  return (
    <div className="overview-stats">
      <Stat
        compact
        wrap
        icon="server"
        label={t("nav.machines")}
        value={counts?.machines.total ?? "–"}
        foot={counts ? <b>{t("overview.online", counts.machines.online)}</b> : "–"}
        to="/machines"
      />
      <Stat
        compact
        wrap
        icon="box"
        to="/services"
        label={t("module.containers")}
        value={counts?.containers.total ?? "–"}
        foot={
          counts && counts.containers.attention > 0 ? (
            <Pill tone="danger" small>
              {t("overview.services_attention", counts.containers.attention)}
            </Pill>
          ) : counts && counts.containers.unknown > 0 ? (
            <Pill tone="neutral" small>
              {t("overview.services_unknown", counts.containers.unknown)}
            </Pill>
          ) : counts && counts.containers.updates > 0 ? (
            <Pill tone="accent" small>
              {counts.containers.updates === 1 ? t("overview.service_update") : t("overview.services_updates", counts.containers.updates)}
            </Pill>
          ) : (
            t("overview.services_ok")
          )
        }
      />
      <Stat compact wrap icon="globe" to="/disponibilite" label={t("module.probes")} value={counts?.probes.total ?? "–"} foot={counts ? <AvailabilityFoot counts={counts} /> : "–"} />
      <Stat
        compact
        wrap
        icon="clock"
        to="/taches"
        label={t("module.jobs")}
        value={counts?.jobs.total ?? "–"}
        foot={
          counts && counts.jobs.attention > 0 ? (
            <Pill tone="danger" small>
              {t("overview.jobs_attention", counts.jobs.attention)}
            </Pill>
          ) : (
            t("overview.jobs_ok")
          )
        }
      />
      <BackupsTile />
      <AlertsTile counts={counts ?? null} />
    </div>
  );
}

// « Ce qui tourne » (06 §4.3) : les tuiles des machines, puis celles des
// projets, six de chaque au plus. Sans projet, la grille se termine par
// « Ajouter » : une seule machine montre alors sa tuile et ce geste, sans
// projet ni environnement (R-OBJ-10).
function Running({ machines }: { machines: Machine[] }) {
  const t = useT();
  const now = useNow();
  const shown = useShownProjects();
  const declared = useDeclaredServices();
  const resources = useCurrentResources();
  const projects = shown.data?.projects ?? [];
  const services = declared.data?.services ?? [];
  const byID = new Map(services.map((service) => [service.id, service]));
  const perMachine = servicesPerMachine(services);
  const currentOf = (machineID: string) => resources.data?.machines.find((current) => current.machine_id === machineID);
  return (
    <section className="overview-block" aria-labelledby="overview-running">
      <div className="overview-head">
        <span className="card-t" id="overview-running">
          {t("home.running")}
        </span>
        <span className="overview-see-all">
          {machines.length > runningTiles && <Link to="/machines">{t("overview.see_all")}</Link>}
          {projects.length > runningTiles && <Link to={projectsPath}>{t("overview.see_all")}</Link>}
        </span>
      </div>
      <Failure error={shown.error} />
      <TileGrid
        add={
          shown.data && projects.length === 0
            ? {
                action: (
                  <ActionButton route="POST /api/directory/services" icon="plus" to={newServicePath}>
                    {t("project.new_service")}
                  </ActionButton>
                ),
                text: t("home.running_add_text"),
              }
            : undefined
        }
      >
        {machines.slice(0, runningTiles).map((machine) => (
          <MachineTile key={machine.id} machine={machine} current={currentOf(machine.id)} services={perMachine.get(machine.id) ?? 0} now={now} />
        ))}
        {projects.slice(0, runningTiles).map((project) => (
          <ProjectTile key={project.id} project={project} services={byID} />
        ))}
      </TileGrid>
    </section>
  );
}

// L'accueil, de haut en bas (06 §4.3, DS 03b) : la bande de chiffres,
// « Premiers pas » tant que le serveur en rend, « À traiter » et la carte des
// demandes (jusqu'à T11-17), puis « Ce qui tourne ». Sans machine, il invite à
// en ajouter une.
export function Overview() {
  const t = useT();
  const machines = useMachines();
  const firstSteps = useFirstSteps();
  const list = machines.data?.machines ?? [];
  const live = liveMachines(list);
  return (
    <div className="overview-page">
      <PageHead
        title={t("nav.overview")}
        subtitle={machines.data && list.length === 0 ? machinesSubtitle(t, 0, 0) : ""}
        actions={
          <ActionButton route="POST /api/machines/tokens" icon="plus" to="/machines/nouvelle" disabled={machines.data?.join.ready !== true}>
            {t("machine.add")}
          </ActionButton>
        }
      />
      {machines.error && <Failure error={machines.error} />}
      <JoinNeedsDomain join={machines.data?.join} />
      {machines.data && list.length > 0 && <OverviewStats />}
      {/* Une seule machine (R-OBJ-10) : sa bande d'entretien paraît ici, sans fiche à ouvrir. */}
      {live.length === 1 && live[0] !== undefined && <MachineMaintenanceBand machineID={live[0].id} />}
      <Failure error={firstSteps.error} />
      {firstSteps.data && <FirstSteps lines={firstSteps.data.steps} />}
      <AttentionCard />
      <VerbRequestsCard />
      {machines.data && list.length === 0 && <EmptyCard icon="server" title={t("overview.empty_title")} text={t("overview.empty_text")} />}
      {machines.data && list.length > 0 && <Running machines={live} />}
    </div>
  );
}
