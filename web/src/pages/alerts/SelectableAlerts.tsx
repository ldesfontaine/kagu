import { useEffect, useState } from "react";

import { acknowledgeAlerts, type Alert } from "../../api/alerts";
import { useRefresh } from "../../api/refresh";
import { Button } from "../../components/Button";
import { Card } from "../../components/Card";
import { Checkbox } from "../../components/Field";
import { Failure } from "../../components/Failure";
import { Pill } from "../../components/Pill";
import { List } from "../../components/Table";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { acknowledgedMessage, coverage, groupByMachine, groupCountLabel, keepSelectable, selectableIDs, selectedLabel, toggleAll } from "../../lib/alertSelection";
import { AlertRow } from "./AlertRow";
import "./Alerts.scss";

// Les ouvertes à lire : une case par alerte, une par machine, « tout
// sélectionner », et le marquage groupé comme lues en une requête. La sélection se
// vide d'elle-même de ce qui a été lu ou résolu en direct.
export function SelectableAlerts({ alerts, notice: message, setNotice: setMessage }: { alerts: Alert[]; notice: string | null; setNotice: (notice: string | null) => void }) {
  const t = useT();
  const { refresh } = useRefresh();
  const action = useAction();
  const [selected, setSelected] = useState<Set<number>>(new Set());
  useEffect(() => setSelected((current) => keepSelectable(current, alerts)), [alerts]);
  const all = selectableIDs(alerts);
  const toggle = (ids: number[]) => {
    setMessage(null);
    setSelected((current) => toggleAll(current, ids));
  };
  // Relire même après un refus : une partie de la sélection a pu passer, ou
  // être résolue entre-temps.
  const acknowledge = (ids: number[]) => {
    const perform = () => {
      setMessage(null);
      return acknowledgeAlerts(ids);
    };
    action.run(perform, {
      onDone: (response) => {
        setMessage(acknowledgedMessage(t, response.acknowledged));
        setSelected(new Set());
      },
      onSettled: () => refresh("alerts"),
    });
  };
  const groups = groupByMachine(alerts);
  const allCovered = coverage(selected, all);
  return (
    <Card>
      <div className="alert-bulk">
        <Checkbox
          className="alert-check"
          label={<span>{t("alerts.select_all")}</span>}
          checked={allCovered === "all"}
          indeterminate={allCovered === "some"}
          onChange={() => toggle(all)}
        />
        <span className="secondary" aria-live="polite">
          {selected.size > 0 && selectedLabel(t, selected.size)}
        </span>
        <span className="alert-bulk-actions">
          {selected.size > 0 && (
            <Button small variant="primary" icon="check" onClick={() => acknowledge([...selected])} disabled={action.busy}>
              {t("alerts.acknowledge_selection")}
            </Button>
          )}
          <Button small icon="check" onClick={() => acknowledge(all)} disabled={action.busy || all.length === 0}>
            {t("alerts.acknowledge_all")}
          </Button>
        </span>
      </div>
      {(message !== null || action.error !== null) && (
        <div className="alert-bulk-result" role="status">
          {message !== null && <Pill tone="ok">{message}</Pill>}
          <Failure error={action.error} />
        </div>
      )}
      {groups.map((group) => {
        const ids = selectableIDs(group.alerts);
        const name = group.machineName === "" ? t("alert.no_machine") : group.machineName;
        const covered = coverage(selected, ids);
        return (
          <section className="alert-group" key={group.machineID || "none"}>
            <div className="alert-group-head">
              <Checkbox
                className="alert-check"
                label={<b>{name}</b>}
                readLabel={t("alerts.select_machine", name)}
                checked={covered === "all"}
                indeterminate={covered === "some"}
                onChange={() => toggle(ids)}
              />
              <span className="secondary">{groupCountLabel(t, group.alerts.length)}</span>
            </div>
            <List>
              {group.alerts.map((alert) => (
                <AlertRow key={alert.id} alert={alert} selected={selected.has(alert.id)} onSelect={() => toggle([alert.id])} />
              ))}
            </List>
          </section>
        );
      })}
    </Card>
  );
}
