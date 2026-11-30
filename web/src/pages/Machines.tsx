import { useMemo } from "react";
import { Outlet } from "react-router";

import { useAgentUpdatePlan } from "../api/actions";
import { useCounts } from "../api/counts";
import { deleteMachineToken, useMachines, type PendingToken } from "../api/machines";
import { useDeclaredServices } from "../api/directory";
import { useCurrentResources } from "../api/resources";
import { ActionButton } from "../components/ActionButton";
import { Button } from "../components/Button";
import { Card, CardBody, CardHeader, Note } from "../components/Card";
import { TokenBox } from "../components/Copy";
import { Failure } from "../components/Failure";
import { JoinNeedsDomain } from "../components/JoinNeedsDomain";
import { NetworkMap } from "../components/netmap/NetworkMap";
import { PageHead } from "../components/PageHead";
import { TabNav } from "../components/TabNav";
import { Tile, TileGrid } from "../components/Tile";
import { Dot, Pill } from "../components/Pill";
import { List, RowText, Table } from "../components/Table";
import { Verdict } from "../components/Verdict";
import { ViewToggle } from "../components/ViewToggle";
import { useNow } from "../hooks/useNow";
import { useAction } from "../hooks/useAction";
import { useViewMode } from "../hooks/useViewMode";
import { useT, type Translate } from "../i18n/context";
import { behindAgents } from "../lib/agentUpdate";
import { buildMachineTree, summarizeMachines, type TreeSummary } from "../lib/machineTree";
import { liveMachines, machinesSubtitle, servicesPerMachine } from "../lib/machines";
import { machinesListTabs, moduleHref } from "../lib/modules";
import { formatRemaining } from "../lib/time";
import { machineViews } from "../lib/viewMode";
import { MachineTiles } from "./machines/MachineTiles";
import { MachineTreeRows } from "./machines/MachineTree";
import { SSHAccess } from "./machines/SSHAccess";

export type MachinesTab = "list" | "ssh";

// La page Machines : la liste, en tuiles, en tableau ou en carte du réseau
// (G-12), et la vue globale des modules que les machines portent (l'accès
// SSH), en onglets. La liste se montre même pour une seule machine : c'est
// par elle qu'on en ajoute (R-OBJ-10).
export function Machines({ tab }: { tab: MachinesTab }) {
  const t = useT();
  const now = useNow();
  const machines = useMachines();
  const resources = useCurrentResources();
  const declared = useDeclaredServices(tab === "list");
  const [mode, setMode] = useViewMode("machines", "cards", machineViews);
  const list = machines.data?.machines ?? [];
  const live = liveMachines(list);
  const online = live.filter((machine) => machine.presence === "online").length;
  const rows = useMemo(() => buildMachineTree(list), [list]);
  const currents = useMemo(() => new Map((resources.data?.machines ?? []).map((current) => [current.machine_id, current])), [resources.data]);
  const services = useMemo(() => servicesPerMachine(declared.data?.services ?? []), [declared.data]);
  return (
    <>
      <PageHead
        title={t("nav.machines")}
        subtitle={machines.data ? machinesSubtitle(t, live.length, online) : ""}
        actions={
          <>
            {tab === "list" && <ViewToggle mode={mode} onChange={setMode} offered={machineViews} />}
            <ActionButton route="POST /api/machines/tokens" icon="plus" to="/machines/nouvelle" disabled={machines.data?.join.ready !== true}>
              {t("machine.add")}
            </ActionButton>
          </>
        }
      />
      <JoinNeedsDomain join={machines.data?.join} />
      {machines.data && <TabNav tabs={machinesListTabs(list)} />}
      {machines.error && <Failure error={machines.error} />}
      {machines.data && tab === "ssh" && <SSHAccess />}
      {machines.data && tab === "list" && (
        <>
          {list.length > 0 && <MachinesVerdict summary={summarizeMachines(list, rows)} />}
          <AgentsBehind count={behindAgents(list)} />
          <ImportedAhead />
          {mode === "cards" && <MachineTiles rows={rows} resources={currents} services={services} now={now} canJoin={machines.data.join.ready} />}
          {mode === "cards" && <FirewallTile />}
          {mode === "table" && (
            <Card>
              <Table>
                <thead>
                  <tr>
                    <th>{t("machines.col_machine")}</th>
                    <th className="wide-only">{t("machines.col_address")}</th>
                    <th className="wide-only">{t("machines.col_resources")}</th>
                    <th>{t("machines.col_state")}</th>
                    <th>{t("machines.col_seen")}</th>
                    <th className="wide-only">{t("machines.col_agent")}</th>
                    <th className="th-end wide-only" />
                  </tr>
                </thead>
                <tbody>
                  <MachineTreeRows rows={rows} resources={currents} now={now} canJoin={machines.data.join.ready} />
                </tbody>
              </Table>
            </Card>
          )}
          {mode === "map" && <NetworkMap />}
          {machines.data.pending.length > 0 && <Pending tokens={machines.data.pending} now={now} onChange={machines.reload} />}
        </>
      )}
      {/* La fenêtre de l'adresse : « Ajouter une machine », ou le jeton d'un ré-enrôlement. */}
      <Outlet />
    </>
  );
}

// Un pare-feu OPNsense n'a pas d'agent ni de machine : réglé, il a sa tuile
// ici, qui ouvre sa page ; sans pare-feu, rien n'en parle (06 §1.1).
function FirewallTile() {
  const t = useT();
  const counts = useCounts();
  const configured = (counts.data?.modules ?? []).some((state) => state.id === "firewall" && state.configured);
  if (!configured) {
    return null;
  }
  return (
    <TileGrid>
      <Tile to={moduleHref("firewall") ?? "/pare-feu"} icon="firewall" name={t("module.firewall")} line={t("module.firewall_text")} />
    </TileGrid>
  );
}

// Est-ce que ça va ? Une machine qui ne répond pas teinte le verdict ; des
// invités que nul agent ne suit se disent, sans l'alarmer : ce n'est pas une panne.
function MachinesVerdict({ summary }: { summary: TreeSummary }) {
  const t = useT();
  const hasMissing = summary.missing.length > 0;
  const names = summary.missing.map((machine) => machine.name).join(", ");
  return (
    <Verdict
      tone={hasMissing ? "danger" : "ok"}
      pill={<Pill tone={hasMissing ? "danger" : "ok"}>{t(hasMissing ? "machines.verdict_down" : "machines.verdict_ok")}</Pill>}
      fact={hasMissing ? missingFact(t, summary.missing.length, names) : t("machines.verdict_all", summary.total)}
      context={summary.guestsWithoutAgent === 0 ? null : summary.guestsWithoutAgent === 1 ? t("machines.verdict_guests_one") : t("machines.verdict_guests", summary.guestsWithoutAgent)}
    >
      {t("machines.verdict_counts", summary.total, summary.online)}
    </Verdict>
  );
}

// R-B2-13 : les agents en retard se mettent à jour avant tout déploiement.
function AgentsBehind({ count }: { count: number }) {
  const t = useT();
  if (count === 0) {
    return null;
  }
  return (
    <Note tone="warn">
      <b>{count === 1 ? t("machines.agents_behind_one") : t("machines.agents_behind", count)}</b> {t("machines.agents_behind_text")}
    </Note>
  );
}

// Une version importée plus récente que le serveur, que root n'a pas
// installée : la ligne qui l'installe, telle que le serveur l'écrit.
function ImportedAhead() {
  const t = useT();
  const plan = useAgentUpdatePlan();
  if (plan.data === null || plan.data.imported_ahead === "") {
    return null;
  }
  return (
    <Card>
      <CardHeader title={t("machines.imported_ahead", plan.data.imported_ahead)} />
      <CardBody gap={8}>
        <span className="secondary">{t("machines.imported_ahead_text")}</span>
        <TokenBox value={plan.data.upgrade_line} />
      </CardBody>
    </Card>
  );
}

function missingFact(t: Translate, count: number, names: string): string {
  return count === 1 ? t("machines.verdict_missing_one", names) : t("machines.verdict_missing", count, names);
}

// Les jetons émis dont la commande n'a pas encore été jouée.
function Pending({ tokens, now, onChange }: { tokens: PendingToken[]; now: number; onChange: () => void }) {
  const t = useT();
  const action = useAction();
  const cancel = (id: string) => {
    action.run(() => deleteMachineToken(id), { topic: "all", onDone: onChange });
  };
  return (
    <Card>
      <CardHeader title={t("machines.pending_title")} aside={t("machines.pending_text")} />
      <Failure error={action.error} />
      <List>
        {tokens.map((token) => (
          <div className="row" key={token.id}>
            <Dot tone="neutral" />
            <RowText title={token.name}>
              <span className="mono">{token.masked}</span> · {t("machines.pending_expires", formatRemaining(t, Date.parse(token.expires_at) - now))}
              {token.reenroll && <> · {t("machines.pending_reenroll")}</>}
            </RowText>
            <span className="when">
              <Button variant="ghost" small onClick={() => cancel(token.id)}>
                {t("machines.cancel_token")}
              </Button>
            </span>
          </div>
        ))}
      </List>
    </Card>
  );
}
