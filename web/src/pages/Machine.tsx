import { useState } from "react";
import { Link, Navigate, Outlet, useLocation, useNavigate, useParams, useSearchParams } from "react-router";

import { useMachineContainers } from "../api/containers";
import { useMachineDiagnosis } from "../api/diagnosis";
import type { Lifecycle } from "../api/lifecycle";
import { deleteMachine, installProxy, useMachineSheet, useMachines, type Agent, type Machine } from "../api/machines";
import { useMachineProbes } from "../api/probes";
import { useMachineResources } from "../api/resources";
import { ActionButton } from "../components/ActionButton";
import { ActionsCard } from "../components/ActionsCard";
import { AgentAnchors } from "../components/AgentAnchors";
import { AgentUpdate } from "../components/AgentUpdate";
import { AgentGate } from "../components/AgentGate";
import { Button } from "../components/Button";
import { Breadcrumb } from "../components/Breadcrumb";
import { Card, CardBody, CardHeader, Empty, EmptyCard, KeyValue, Note, type StatFact } from "../components/Card";
import { CertificateList } from "../components/Certificate";
import { TokenBox } from "../components/Copy";
import { MachineDiagnostic } from "../components/Diagnosis";
import { DeleteMachineDialog } from "../components/DeleteMachineDialog";
import { ReplaceMachineDialog } from "../components/ReplaceMachineDialog";
import { FactStrip } from "../components/FactStrip";
import { Failure } from "../components/Failure";
import { MachineHead, Tabs } from "../components/MachineHead";
import { MachineMaintenance } from "../components/MachineMaintenance";
import { MachineHypervisor } from "../components/MachineHypervisor";
import { MachineDomains } from "../components/MachineDomains";
import { MachineIdentity } from "../components/MachineIdentity";
import { MissingRight } from "../components/MissingRight";
import { MachineStorage } from "../components/MachineStorage";
import { MachineTodoCard } from "../components/MachineTodoCard";
import { MachineExposure } from "../components/MachineExposure";
import { MachineSSHKeys } from "../components/MachineSSHKeys";
import { MachineThresholds } from "../components/MachineThresholds";
import { MachineSystemdUnits } from "../components/MachineSystemdUnits";
import { NetworkView } from "../components/NetworkView";
import { RightsList } from "../components/RightsList";
import { RootCommand } from "../components/RootCommand";
import { RoleCard } from "../components/RoleCard";
import { StepTrail } from "../components/StepTrail";
import { ProbeTable } from "../components/ProbeTable";
import { ResourceHistory, useResourceFacts } from "../components/Resources";
import { ContainerFilter, ContainerTable } from "../components/ContainerTable";
import { SupportDetails } from "../components/SupportBlock";
import { ContainerPill } from "../components/Pill";
import { Subject, Table } from "../components/Table";
import { useAction } from "../hooks/useAction";
import { useAgentHint } from "../hooks/useAgentHint";
import { useNow } from "../hooks/useNow";
import { useScrollToHash } from "../hooks/useScrollToHash";
import { useRightNames, useT, type Translate } from "../i18n/context";
import type { Crumb } from "../lib/hierarchy";
import { renamedMachineTabs, resolveMachineTab } from "../lib/machineTabs";
import { engineNote, filterContainers, type Filter } from "../lib/containers";
import { lifecycleHasDetails } from "../lib/lifecycle";
import { lacksSudo, rightsSetLabels, wantedRightOf } from "../lib/rights";
import { alwaysGranted, capabilityLabelKey, describeAccount, hasActiveAgent, isArchived, unavailableRights } from "../lib/machines";
import { formatWhen } from "../lib/time";
import { NotFound } from "./NotFound";
import "./Machine.scss";

// La page d'une machine : le fil, l'en-tête d'objet, la bande de faits, les
// onglets ; le résumé avec l'historique, les services, la disponibilité, le
// réseau, le raccourci des journaux, les droits. Un onglet pas encore livré
// renvoie au résumé.
export function MachinePage() {
  const { id = "", tab = "" } = useParams();
  const location = useLocation();
  const resolved = resolveMachineTab(tab);
  if (resolved === "summary") {
    return <Navigate to={`/machines/${id}`} replace />;
  }
  if (resolved === "renamed") {
    return <Navigate to={{ pathname: `/machines/${id}/${renamedMachineTabs[tab]}`, search: location.search, hash: location.hash }} replace />;
  }
  return <KnownMachinePage id={id} tab={tab} known={resolved === "shown"} />;
}

function KnownMachinePage({ id, tab, known }: { id: string; tab: string; known: boolean }) {
  const machines = useMachines();
  const current = machines.data?.machines.find((machine) => machine.id === id);
  if (!known || (machines.data && !current)) {
    return <NotFound />;
  }
  if (!machines.data || !current) {
    return machines.error ? <Failure error={machines.error} /> : null;
  }
  return <MachineView current={current} all={machines.data.machines} tab={tab} />;
}

// 16 px entre les blocs de la page (.content, global, garde ses 24 px) : le
// fil, l'en-tête, la bande de faits et l'historique tiennent sur un écran de
// portable (#141). Deux colonnes sous les onglets : l'identité fixe à droite
// (où tourne la machine), l'onglet à gauche ; sous 1100 px l'identité passe
// devant.
function MachineView({ current, all, tab }: { current: Machine; all: Machine[]; tab: string }) {
  const t = useT();
  const now = useNow();
  const resources = useMachineResources(current.id);
  const resourceFacts = useResourceFacts(resources.data, resources.error !== null);
  // Un lien « détail du support » mène à son ancre sur la page même.
  useScrollToHash();
  return (
    <div className="machine-page">
      <Breadcrumb crumbs={machineTrail(t, current)} />
      <MachineHead machine={current} all={all} actions={<Actions machine={current} />} />
      <FactStrip facts={[...resourceFacts.facts, rightsFact(t, current)]} line={resourceFacts.network} />
      <Tabs machineID={current.id} modules={current.modules} />
      <div className="machine-columns">
        <div className="machine-main">
          {tab === "" ? (
            <>
              <MachineTodoCard machine={current} all={all} />
              <ProxyInstallCard machineID={current.id} />
              <ResourceHistory machineID={current.id} />
              <MachineStorage machine={current} current={resources.data} />
              <MachineThresholds machineID={current.id} current={resources.data} />
              {current.lifecycle !== undefined && (lifecycleHasDetails(current.lifecycle) || current.lifecycle.status === "pending") && <SystemSupport lifecycle={current.lifecycle} />}
              <RoleCard machine={current} />
              <MachineDiagnosticCard machineID={current.id} now={now} />
            </>
          ) : tab === "agent" ? (
            <>
              <AgentCard machineID={current.id} agent={current.agent} presence={current.presence} reportRejected={current.report_rejected} updateLast={current.update_last} withoutSudo={lacksSudo(current)} now={now} />
              <ActionsCard machineID={current.id} agent={current.agent} presence={current.presence} />
              <ArrivalCard machineID={current.id} />
            </>
          ) : tab === "droits" ? (
            <MachineRights machine={current} now={now} />
          ) : tab === "services" ? (
            <MachineContainers machineID={current.id} />
          ) : tab === "reseau" ? (
            <NetworkView machineID={current.id} />
          ) : tab === "exposition" ? (
            <MachineExposure machine={current} />
          ) : tab === "entretien" ? (
            <MachineMaintenance machineID={current.id} />
          ) : tab === "ssh" ? (
            <MachineSSHKeys machine={current} />
          ) : tab === "systemd" ? (
            <MachineSystemdUnits machineID={current.id} />
          ) : tab === "hyperviseur" ? (
            <MachineHypervisor machine={current} />
          ) : tab === "journaux" ? (
            <MachineLogs machineID={current.id} />
          ) : (
            <MachineProbes machineID={current.id} />
          )}
        </div>
        <aside className="machine-aside">
          <MachineIdentity machine={current} all={all} />
          <MachineDomains machine={current} />
        </aside>
      </div>
      {/* Les fenêtres de l'adresse : ré-enrôler, déclarer l'hôte Proxmox, corriger le type et l'hôte, le domaine de base. */}
      <Outlet />
    </div>
  );
}

// Le fil d'une machine (06 §1.2) : « Machines › nom », et son hôte entre les
// deux pour un invité. Ni projet ni environnement : une machine n'en a pas
// (R-OBJ-10).
function machineTrail(t: Translate, machine: Machine): Crumb[] {
  const crumbs: Crumb[] = [{ label: t("nav.machines"), to: "/machines" }];
  if (machine.host !== null) {
    crumbs.push({ label: machine.host.machine_name === "" ? machine.host.machine_id : machine.host.machine_name, to: `/machines/${machine.host.machine_id}` });
  }
  crumbs.push({ label: machine.name });
  return crumbs;
}

// La case Droits de la bande : le jeu posé et combien de ses cinq groupes il
// permet, tels que le serveur les a jugés ; elle mène à l'onglet Droits.
function rightsFact(t: Translate, machine: Machine): StatFact {
  const fact = { icon: "lock", label: t("tab.rights"), to: `/machines/${machine.id}/droits` } as const;
  const agent = machine.agent;
  // `agent === null` ne sert qu'à typer : le serveur juge de l'agent actif.
  if (!hasActiveAgent(machine) || agent === null) {
    return { ...fact, value: "–", foot: t("rights.fact_no_agent") };
  }
  if (agent.rights === null) {
    return { ...fact, value: "–", foot: t("rights.fact_unreported") };
  }
  const allowed = agent.rights.groups.filter((group) => group.state === "ok").length;
  return { ...fact, value: t(rightsSetLabels[agent.rights.set]), foot: t("rights.fact_groups", allowed, agent.rights.groups.length) };
}

// Le détail du support du système : l'état et sa phrase sont dans l'en-tête,
// la carte garde le reste (branches, lecture, source). Tant que la source n'a
// pas été lue, elle seule le dit, en une ligne.
function SystemSupport({ lifecycle }: { lifecycle: Lifecycle }) {
  const t = useT();
  return (
    <div id="support">
      <Card>
        <CardHeader title={t("lifecycle.title_system")} />
        <CardBody gap={8}>
          {lifecycle.status === "pending" ? <span className="secondary">{t("lifecycle.reading")}</span> : <SupportDetails lifecycle={lifecycle} />}
        </CardBody>
      </Card>
    </div>
  );
}

// L'agent de la machine : sa version, depuis quand, s'il est révoqué, son
// compte. Ses droits sont dans l'onglet Droits ; un lien qui nomme un droit
// (?droit=) mène encore ici, où sa ligne se montre tant qu'il manque.
// Le bloc « Diagnostic » : le dossier de la machine, tel que le serveur le rend.
function MachineDiagnosticCard({ machineID, now }: { machineID: string; now: number }) {
  const diagnosis = useMachineDiagnosis(machineID).data;
  return diagnosis === null ? null : <MachineDiagnostic document={diagnosis} now={now} />;
}

function AgentCard({ machineID, agent, presence, reportRejected, updateLast, withoutSudo, now }: { machineID: string; agent: Agent | null; presence: Machine["presence"]; reportRejected: string[]; updateLast: boolean; withoutSudo: boolean; now: number }) {
  const t = useT();
  const [search] = useSearchParams();
  const wanted = wantedRightOf(useRightNames(), search);
  if (agent === null) {
    return (
      <Card>
        <CardHeader title={t("machine.agent_title")} />
        <CardBody>
          <Note tone="warn">{t("machine.agent_none")}</Note>
        </CardBody>
      </Card>
    );
  }
  const archived = isArchived({ presence });
  const account = describeAccount(agent.run_as);
  const wantedFit = wanted === null ? undefined : agent.fit[wanted.name];
  const wantedMissing = wanted !== null && !archived && (wantedFit === undefined || wantedFit.state === "missing");
  return (
    <Card>
      <CardHeader title={t("machine.agent_title")} />
      <CardBody gap={10}>
        {archived && agent.revoked_at !== null && <Note tone="danger">{t("machine.agent_revoked", formatWhen(agent.revoked_at, now))}</Note>}
        <KeyValue label={t("machine.field_agent")} value={agent.version} mono />
        {reportRejected.length > 0 && <Note tone="warn">{t("machine.report_rejected")}</Note>}
        {!archived && <AgentUpdate machineID={machineID} agent={agent} updateLast={updateLast} withoutSudo={withoutSudo} />}
        <KeyValue label={t("machine.field_agent_enrolled")} value={formatWhen(agent.enrolled_at, now)} />
        <KeyValue label={t("machine.agent_account")} value={account ?? t("machine.agent_account_unreported")} mono={account !== null} />
        {agent.run_as?.uid === 0 && <p className="secondary">{t("machine.agent_account_root_note")}</p>}
        {wantedMissing && (
          <MissingRight machineID={machineID} right={wanted.name} path={wanted.path}>
            {t("machine.fit_right_missing", t(capabilityLabelKey(wanted.name)))}
          </MissingRight>
        )}
        <Link to={`/machines/${machineID}/droits`}>{t("rights.open_tab")}</Link>
        {!archived && <AgentAnchors agent={agent} />}
      </CardBody>
    </Card>
  );
}

// La frise de l'arrivée de la machine, celle que la tuile montrait pendant
// join (R-B1-11) : le serveur la relit par le jeton de son agent. Rien tant
// qu'elle n'est pas lue, ni si ce jeton est purgé.
function ArrivalCard({ machineID }: { machineID: string }) {
  const t = useT();
  const sheet = useMachineSheet(machineID);
  const arrival = sheet.data?.arrival ?? [];
  if (arrival.length === 0) {
    return null;
  }
  return (
    <Card>
      <CardHeader title={t("machine.arrival_title")} />
      <CardBody>
        <StepTrail steps={arrival} />
      </CardBody>
    </Card>
  );
}

// « Installer le proxy sur cette machine » : offert seulement quand le serveur
// le juge (80 et 443 libres, aucun proxy déjà déclaré) ; absent sinon. Quand
// les ports sont pris, la fiche dit « Proxy déjà en place » : les routes se
// collent depuis la fiche de chaque service. Le geste déclare le modèle dans l'environnement de « socle »
// que le serveur indique ; sans socle, c'est lui qui refuse, et le refus
// s'affiche comme tout refus.
function ProxyInstallCard({ machineID }: { machineID: string }) {
  const t = useT();
  const sheet = useMachineSheet(machineID);
  const action = useAction();
  const install = sheet.data?.proxy_install;
  if (install?.reason === "ports_taken") {
    return (
      <Card>
        <CardHeader title={t("machine.proxy_title")} />
        <CardBody gap={10}>
          <Note tone="neutral">
            <strong>{t("machine.proxy_in_place")}</strong> {t("machine.proxy_in_place_text")}
          </Note>
        </CardBody>
      </Card>
    );
  }
  if (install === undefined || !install.offered) {
    return null;
  }
  return (
    <Card>
      <CardBody gap={10}>
        <Failure error={action.error} />
        <div>
          <ActionButton route="POST /api/catalog/install" icon="plus" disabled={action.busy} onClick={() => action.run(() => installProxy(machineID, install.environment_id), { topic: "all" })}>
            {t("machine.install_proxy")}
          </ActionButton>
        </div>
      </CardBody>
    </Card>
  );
}

// L'onglet Droits : d'où l'agent les tient, ce que son compte ne peut pas
// exercer, puis le jeu et les cinq groupes (RightsList), tels que le serveur
// les a jugés. Sans agent actif, rien à montrer.
function MachineRights({ machine, now }: { machine: Machine; now: number }) {
  const t = useT();
  const agent = machine.agent;
  if (agent === null) {
    return <EmptyCard icon="lock" text={t("machine.agent_none")} />;
  }
  if (isArchived(machine) && agent.revoked_at !== null) {
    return <EmptyCard icon="lock" text={t("machine.agent_revoked", formatWhen(agent.revoked_at, now))} />;
  }
  const unavailable = agent.reported_at !== null ? unavailableRights(t, agent) : [];
  return (
    <>
      <Card>
        <CardHeader title={t("machine.agent_policy")} />
        <CardBody gap={10}>
          <PolicySource agent={agent} />
          {agent.capabilities_differ && <Note tone="warn">{t("machine.agent_rights_differ")}</Note>}
          {unavailable.length > 0 && (
            <Note tone="warn">
              <strong>{t("machine.agent_rights_unavailable")}</strong>
              <ul>
                {unavailable.map((line) => (
                  <li key={line}>{line}</li>
                ))}
              </ul>
              {agent.rights !== null && agent.rights.prepare_line !== "" && <RootCommand command={agent.rights.prepare_line} notes={[t("rights.paste_shows_change")]} />}
            </Note>
          )}
          {agent.rights === null && <p className="secondary">{t("machine.agent_rights_unreported")}</p>}
        </CardBody>
      </Card>
      {agent.rights !== null && <RightsList rights={agent.rights} refusal={agent.policy_refusal} machineID={machine.id} machineName={machine.name} now={now} />}
    </>
  );
}

// D'où l'agent tient ses droits, tel qu'il le rapporte : sa politique (son
// empreinte, à comparer avec « agent rights » sur la machine), identity.json
// faute de politique (droits non protégés, et la ligne « policy migrate » que
// le serveur rend), ou une politique refusée : sa raison est dans le jeu posé
// (RightsList) ; un agent qui ne la dit pas garde la phrase générale. Rien
// pour un agent d'avant la politique.
function PolicySource({ agent }: { agent: Agent }) {
  const t = useT();
  if (agent.policy_source === "refused" && agent.policy_refusal === null) {
    return <Note tone="danger">{t("machine.agent_policy_refused", t(capabilityLabelKey(alwaysGranted)))}</Note>;
  }
  if (agent.policy_source === "policy") {
    return <KeyValue label={t("machine.agent_policy")} value={agent.policy_digest} mono />;
  }
  if (agent.policy_source === "identity") {
    return (
      <Note tone="warn">
        <p>{t("rights.unprotected")}</p>
        {agent.migrate_line !== "" && <TokenBox value={agent.migrate_line} />}
      </Note>
    );
  }
  return null;
}

// L'onglet Disponibilité : les sondes que cette machine exécute,
// puis les certificats qu'elles ont vus, avec ce qu'il leur reste.
function MachineProbes({ machineID }: { machineID: string }) {
  const t = useT();
  const probes = useMachineProbes(machineID);
  const list = probes.data?.probes ?? [];
  return (
    <>
      {probes.error && <Failure error={probes.error} />}
      {probes.data && list.length === 0 && (
        <EmptyCard icon="globe" text={t("probes.machine_empty")} />
      )}
      {probes.data && list.length > 0 && (
        <>
          <Card className="scroll-x">
            <ProbeTable probes={list} days={probes.data.days} />
          </Card>
          <CertificateList probes={list} />
        </>
      )}
    </>
  );
}

// L'onglet Services : le tableau de la planche avec son filtre ; sans
// conteneur, ce que la machine a dit de son Docker.
function MachineContainers({ machineID }: { machineID: string }) {
  const t = useT();
  const containers = useMachineContainers(machineID);
  const [filter, setFilter] = useState<Filter>("all");
  const all = containers.data?.containers ?? [];
  const shown = filterContainers(all, filter);
  const note = containers.data && all.length === 0 ? engineNote(t, containers.data.engines[0]) : null;
  return (
    <Card className="scroll-x">
      <CardHeader title={t("module.containers")} aside={containers.data ? t("services.machine_subtitle", all.length) : ""} />
      {containers.error && <Failure error={containers.error} />}
      {all.length > 0 && (
        <div className="table-bar">
          <ContainerFilter value={filter} onChange={setFilter} />
        </div>
      )}
      {note !== null && (
        <CardBody>
          <Note tone="warn">{note}</Note>
        </CardBody>
      )}
      {containers.data && all.length === 0 && note === null && <Empty text={t("services.empty_title")} />}
      {shown.length > 0 && <ContainerTable containers={shown} />}
      {all.length > 0 && shown.length === 0 && <Empty text={t("services.empty_title")} />}
    </Card>
  );
}

// L'onglet Journaux : un raccourci. Les journaux se lisent sur la fiche
// du conteneur ; chaque ligne y mène, à l'ancre des journaux.
function MachineLogs({ machineID }: { machineID: string }) {
  const t = useT();
  const containers = useMachineContainers(machineID);
  const all = containers.data?.containers ?? [];
  const note = containers.data && all.length === 0 ? engineNote(t, containers.data.engines[0]) : null;
  return (
    <Card>
      <CardHeader title={t("tab.logs")} aside={containers.data ? t("services.machine_subtitle", all.length) : ""} />
      {containers.error && <Failure error={containers.error} />}
      {note !== null && (
        <CardBody>
          <Note tone="warn">{note}</Note>
        </CardBody>
      )}
      {containers.data && all.length === 0 && note === null && <Empty icon="file" text={t("logs.machine_empty")} />}
      {all.length > 0 && (
        <Table>
          <thead>
            <tr>
              <th>{t("services.col_container")}</th>
              <th className="wide-only">{t("services.col_state")}</th>
              <th className="th-end">{t("logs.col_action")}</th>
            </tr>
          </thead>
          <tbody>
            {all.map((container) => (
              <tr key={container.id}>
                <td>
                  <Subject icon="box">
                    <span className="svc-name">
                      <span>{container.name}</span>
                      <span className="narrow-only">
                        <ContainerPill container={container} />
                      </span>
                    </span>
                  </Subject>
                </td>
                <td className="wide-only">
                  <ContainerPill container={container} />
                </td>
                <td className="td-end">
                  <AgentGate machineIDs={[machineID]}>
                    {(blocked) => (
                      <Button small icon="file" to={`/services/conteneurs/${container.id}#journaux`} disabled={blocked}>
                        {t("logs.open")}
                      </Button>
                    )}
                  </AgentGate>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

// Ré-enrôler (une fenêtre) donne un nouveau
// jeton pour le même id et remet une machine archivée en service. Supprimer la
// machine est un seul geste : garder l'historique l'archive, sinon elle est
// effacée après confirmation sur le plan (ce qui la retient, ce qui part avec
// elle). C'est aussi un verbe : un agent peut le demander, l'opérateur confirme.
function Actions({ machine }: { machine: Machine }) {
  const t = useT();
  const agentHint = useAgentHint();
  const navigate = useNavigate();
  const [deleting, setDeleting] = useState(false);
  const [replacing, setReplacing] = useState(false);
  const archived = isArchived(machine);

  return (
    <>
      <Button icon="refresh" to={`/machines/${machine.id}/reenroller`}>
        {t("machine.reenroll")}
      </Button>
      {machine.presence === "offline" && (
        <Button icon="refresh" onClick={() => setReplacing(true)}>
          {t("machine.replace")}
        </Button>
      )}
      <Button variant="danger" icon="x" title={agentHint("DELETE /api/machines/{id}")} onClick={() => setDeleting(true)}>
        {t("machine.delete")}
      </Button>
      {replacing && <ReplaceMachineDialog machine={machine} onClose={() => setReplacing(false)} />}
      {deleting && (
        <DeleteMachineDialog
          machine={machine}
          archived={archived}
          perform={(keepHistory) => deleteMachine(machine.id, keepHistory)}
          onDone={(keptHistory) => {
            setDeleting(false);
            if (!keptHistory) {
              void navigate("/machines");
            }
          }}
          onClose={() => setDeleting(false)}
        />
      )}
    </>
  );
}
