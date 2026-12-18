import { useState } from "react";
import { Link } from "react-router";

import { useAgentActivity, type AgentActivityLine } from "../../api/agentActivity";
import type { APIToken } from "../../api/apiTokens";
import { Button } from "../../components/Button";
import { Failure } from "../../components/Failure";
import { Select } from "../../components/Select";
import { SettingBlock } from "../../components/SettingRow";
import { Table } from "../../components/Table";
import { useT } from "../../i18n/context";
import { agentsBlockAnchors } from "../../lib/agentsPage";
import { actionLabel, objectLabel, shownActorName } from "../../lib/audit";
import { formatClock } from "../../lib/time";
import { SettingsSection } from "../settings/SettingsSection";

// Le bloc Activité : ce que les jetons ont fait (gestes, demandes, refus), lu
// dans l'audit, du plus récent au plus ancien, par pages. Chaque ligne dont
// l'objet est une machine ou un service mène à sa fiche, où est son dossier de
// diagnostic. Le filtre par jeton et la colonne « Jeton » n'existent qu'à
// partir de deux jetons (R-OBJ-10).
export function ActivityBlock({ tokens }: { tokens: readonly APIToken[] }) {
  const t = useT();
  const [token, setToken] = useState("");
  // Les curseurs des pages déjà quittées : revenir, c'est dépiler.
  const [cursors, setCursors] = useState<number[]>([]);
  const activity = useAgentActivity(token, cursors.at(-1) ?? null);
  const lines = activity.data?.lines ?? [];
  const nextBefore = activity.data?.next_before ?? null;
  const several = tokens.length > 1;
  const options = [{ value: "", label: t("agents.activity_all_tokens") }, ...tokens.map((candidate) => ({ value: candidate.id, label: candidate.name }))];
  const choose = (id: string) => {
    setToken(id);
    setCursors([]);
  };

  return (
    <SettingsSection id={agentsBlockAnchors.activity} titleKey="agents.activity_title" text={t("agents.activity_text")}>
      <SettingBlock>
        {several && <Select value={token} options={options} onChange={choose} aria-label={t("agents.activity_filter_token")} />}
        <Failure error={activity.error} />
        {activity.data !== null && lines.length === 0 && <p className="secondary">{t("agents.activity_empty")}</p>}
        {lines.length > 0 && (
          <div className="scroll-x">
            <Table>
              <thead>
                <tr>
                  <th>{t("audit.col_when")}</th>
                  {several && <th>{t("agents.activity_col_token")}</th>}
                  <th>{t("audit.col_action")}</th>
                  <th>{t("audit.col_object")}</th>
                </tr>
              </thead>
              <tbody>
                {lines.map((line) => (
                  <ActivityRow key={line.id} line={line} showToken={several} />
                ))}
              </tbody>
            </Table>
          </div>
        )}
        {(cursors.length > 0 || nextBefore !== null) && (
          <div className="audit-pages">
            <Button small disabled={cursors.length === 0} onClick={() => setCursors(cursors.slice(0, -1))}>
              {t("audit.newer")}
            </Button>
            <Button small disabled={nextBefore === null} onClick={() => nextBefore !== null && setCursors([...cursors, nextBefore])}>
              {t("audit.older")}
            </Button>
          </div>
        )}
      </SettingBlock>
    </SettingsSection>
  );
}

function ActivityRow({ line, showToken }: { line: AgentActivityLine; showToken: boolean }) {
  const t = useT();
  const name = objectLabel(line);
  return (
    <tr>
      <td className="nowrap mono">{formatClock(line.at)}</td>
      {showToken && <td>{shownActorName(line.actor_name, line.actor_label)}</td>}
      <td>{actionLabel(t, line)}</td>
      <td>
        <span className="muted">{t(`audit.object_${line.object_kind}`)}</span>{" "}
        {line.screen === undefined ? <span>{name}</span> : <Link to={line.screen} title={t("agents.activity_dossier")}>{name}</Link>}
      </td>
    </tr>
  );
}
