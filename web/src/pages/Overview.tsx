import type { ReactNode } from "react";
import { Link } from "react-router";

import { useAlerts, type AlertsResponse } from "../api/alerts";
import { useAttention, type AttentionLine } from "../api/attention";
import { useBackupOverview } from "../api/backups";
import { useCounts, type Counts } from "../api/counts";
import { useMachines } from "../api/machines";
import { useCurrentResources } from "../api/resources";
import { ActionButton } from "../components/ActionButton";
import { Card, CardBody, CardHeader, EmptyCard, EmptyLine, Stat } from "../components/Card";
import { Fold } from "../components/Disclosure";
import { Failure } from "../components/Failure";
import { JoinNeedsDomain } from "../components/JoinNeedsDomain";
import { NetworkMap } from "../components/netmap/NetworkMap";
import { PageHead } from "../components/PageHead";
import { VerbRequestsCard } from "../components/VerbRequestsCard";
import { MachineKind } from "../components/MachineKind";
import { MachineStatePill, Pill } from "../components/Pill";
import { MachineMeters } from "../components/Resources";
import { List, RowText, RowWhen } from "../components/Table";
import { useNow } from "../hooks/useNow";
import { useCertificateThresholds, useT, useThresholds } from "../i18n/context";
import { describeAlert, mostUrgentAlert } from "../lib/alerts";
import { certificateTone, daysUntil } from "../lib/certificates";
import { liveMachines, machineSeen, machinesSubtitle } from "../lib/machines";
import { verdictOf } from "../lib/backupOverview";
import { counted } from "../lib/counted";
import { ago } from "../lib/time";
import "./Overview.scss";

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

// La tuile Alertes : le nombre d'ouvertes, puis en pied, sur une ligne
// tronquée, ce qui reste à lire et la plus urgente (son fait et sa
// machine ; le texte entier est en infobulle). La liste des alertes ne tient
// plus sur cette page (#141) : la tuile mène à elle.
function AlertsTile({ alerts }: { alerts: AlertsResponse | null }) {
  const t = useT();
  const now = useNow();
  const thresholds = useThresholds();
  const counts = alerts?.counts;
  let foot: ReactNode = "–";
  if (alerts && counts) {
    if (counts.open === 0) {
      foot = t("alerts.overview_none");
    } else {
      const lead = counts.unacknowledged > 0 ? t("overview.alerts_unacknowledged", counts.unacknowledged) : t("overview.alerts_acknowledged");
      const urgent = mostUrgentAlert(alerts.alerts);
      const urgentText = urgent === null ? "" : t("overview.alerts_top", describeAlert(t, urgent, now, thresholds).fact, urgent.machine_name !== "" ? urgent.machine_name : urgent.object.name);
      foot = (
        <span title={urgentText === "" ? lead : `${lead} · ${urgentText}`}>
          {counts.unacknowledged > 0 ? (
            <Pill tone="danger" small>
              {lead}
            </Pill>
          ) : (
            lead
          )}
          {urgentText !== "" && ` · ${urgentText}`}
        </span>
      );
    }
  }
  return (
    <Stat compact icon="bell" label={t("alerts.title")} value={counts?.open ?? "–"} foot={foot} to="/alertes" />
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

// La vue d'ensemble tient sur un écran de portable : une bande de cinq
// tuiles (machines, conteneurs, disponibilité, tâches, alertes dont la plus
// urgente), le réseau de toutes les machines mis à l'échelle,
// puis une rangée de cartes de machine serrées avec leurs trois jauges ;
// sans machine, elle invite à en ajouter une.
export function Overview() {
  const t = useT();
  const now = useNow();
  const machines = useMachines();
  const counts = useCounts();
  const alerts = useAlerts();
  const resources = useCurrentResources();
  const list = machines.data?.machines ?? [];
  // Un agent revenu à sa version d'avant : l'alerte ouverte de sa machine.
  const rolledBack = new Set(
    (alerts.data?.alerts ?? []).filter((alert) => alert.kind === "agent_rolled_back" && alert.status === "open").map((alert) => alert.object.id),
  );
  const live = liveMachines(list);
  const online = live.filter((machine) => machine.online).length;
  const currentOf = (machineID: string) => resources.data?.machines.find((current) => current.machine_id === machineID);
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
      <VerbRequestsCard />
      <AttentionCard />
      {machines.data && list.length === 0 && (
        <EmptyCard icon="server" title={t("overview.empty_title")} text={t("overview.empty_text")} />
      )}
      {machines.data && list.length > 0 && (
        <>
          <div className="overview-stats">
            <Stat compact icon="server" label={t("nav.machines")} value={live.length} foot={<b>{t("overview.online", online)}</b>} to="/machines" />
            <Stat
              compact
              icon="box"
              to="/services"
              label={t("module.containers")}
              value={counts.data?.containers.total ?? "–"}
              foot={
                counts.data && counts.data.containers.attention > 0 ? (
                  <Pill tone="danger" small>
                    {t("overview.services_attention", counts.data.containers.attention)}
                  </Pill>
                ) : counts.data && counts.data.containers.unknown > 0 ? (
                  <Pill tone="neutral" small>
                    {t("overview.services_unknown", counts.data.containers.unknown)}
                  </Pill>
                ) : counts.data && counts.data.containers.updates > 0 ? (
                  <Pill tone="accent" small>
                    {counts.data.containers.updates === 1 ? t("overview.service_update") : t("overview.services_updates", counts.data.containers.updates)}
                  </Pill>
                ) : (
                  t("overview.services_ok")
                )
              }
            />
            <Stat
              compact
              icon="globe"
              to="/disponibilite"
              label={t("module.probes")}
              value={counts.data?.probes.total ?? "–"}
              foot={counts.data ? <AvailabilityFoot counts={counts.data} /> : "–"}
            />
            <Stat
              compact
              icon="clock"
              to="/taches"
              label={t("module.jobs")}
              value={counts.data?.jobs.total ?? "–"}
              foot={
                counts.data && counts.data.jobs.attention > 0 ? (
                  <Pill tone="danger" small>
                    {t("overview.jobs_attention", counts.data.jobs.attention)}
                  </Pill>
                ) : (
                  t("overview.jobs_ok")
                )
              }
            />
            <BackupsTile />
            <AlertsTile alerts={alerts.data} />
          </div>
          <div className="overview-block">
            <div className="overview-head">
              <span className="card-t">{t("tab.network")}</span>
              {list.length === 1 && list[0] !== undefined && <Link to={`/machines/${list[0].id}/reseau`}>{t("network.overview_detail")}</Link>}
            </div>
            <NetworkMap />
          </div>
          <div className="overview-block">
            <div className="overview-head">
              <span className="card-t">{t("nav.machines")}</span>
              <Link to="/machines">{t("overview.see_all")}</Link>
            </div>
            <div className="overview-machines-grid">
              {list.map((machine) => (
                <div className="card machine-card" key={machine.id}>
                  <div className="machine-card-head">
                    <span className="machine-card-title">
                      <Link className="card-t machine-card-link machine-card-clip" to={`/machines/${machine.id}`}>
                        {machine.name}
                      </Link>
                      <span className="mono muted machine-card-clip" title={machine.address !== "" ? machine.address : machine.os}>
                        {machine.address !== "" ? machine.address : machine.os}
                      </span>
                    </span>
                    <span className="machine-card-pills">
                      {rolledBack.has(machine.id) && (
                        <Pill tone="warn" small title={t("alert.fact_agent_rolled_back")}>
                          {t("overview.agent_rolled_back")}
                        </Pill>
                      )}
                      <MachineStatePill machine={machine} />
                    </span>
                  </div>
                  <MachineKind machine={machine} />
                  <MachineMeters current={currentOf(machine.id)} />
                  <div className="machine-card-foot secondary">
                    <span className="machine-card-clip">{machine.os}</span>
                    <span className="machine-card-clip machine-card-seen">{machineSeen(t, machine, now)}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </>
      )}
    </div>
  );
}
