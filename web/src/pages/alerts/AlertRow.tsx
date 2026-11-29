import { Link } from "react-router";

import { acknowledgeAlert, type Alert } from "../../api/alerts";
import { useRefresh } from "../../api/refresh";
import { Fold } from "../../components/Disclosure";
import { Failure } from "../../components/Failure";
import { Checkbox } from "../../components/Field";
import { MoreMenu, type MenuAction } from "../../components/MoreMenu";
import { Dot, Pill } from "../../components/Pill";
import { useAction } from "../../hooks/useAction";
import { useNow } from "../../hooks/useNow";
import { useT, useThresholds, type Translate } from "../../i18n/context";
import { alertStateTones, describeAlert, mutePathOf, objectPath, severityTones, stateOf } from "../../lib/alerts";
import { ago } from "../../lib/time";
import "./Alerts.scss";

// Une alerte tient sur une ligne : le point de sa gravité, le fait (en gras
// tant qu'elle n'est pas lue), la cause, le moment, et le menu « … » de ce
// qu'on peut en faire. Le reste (la machine, l'objet, le geste, le journal
// d'une montée revenue en arrière) est sur la fiche : detailed le déplie sous
// la ligne. compact : la ligne seule, sans case ni menu.
export function AlertRow({
  alert,
  compact = false,
  detailed = false,
  selected,
  onSelect,
}: {
  alert: Alert;
  compact?: boolean;
  detailed?: boolean;
  selected?: boolean;
  onSelect?: () => void;
}) {
  const t = useT();
  const now = useNow();
  const thresholds = useThresholds();
  const { refresh } = useRefresh();
  const action = useAction();
  const text = describeAlert(t, alert, now, thresholds);
  const state = stateOf(alert);
  const path = objectPath(alert.object, alert.machine_id);
  const log = alert.details.log ?? [];
  // On relit même après un refus : l'alerte a pu être lue ou résolue
  // entre-temps, et la ligne doit le dire.
  const acknowledge = () => {
    action.run(() => acknowledgeAlert(alert.id), { onSettled: () => refresh("alerts") });
  };
  const actions: MenuAction[] = [];
  if (state === "unseen") {
    actions.push({ label: t("alert.acknowledge"), onSelect: acknowledge, disabled: action.busy });
  }
  if (state !== "resolved") {
    actions.push({ label: t("alerts.silence"), to: mutePathOf(alert) });
  }
  const fact = (
    <Link className={state === "unseen" ? "alert-fact unread" : "alert-fact"} to={`/alertes/alerte/${alert.id}`}>
      {text.fact}
    </Link>
  );
  return (
    <div className="row alert-row">
      {onSelect !== undefined && (
        <Checkbox className="alert-check alert-row-check" readLabel={t("alerts.select_alert", `${text.fact} · ${alert.object.name}`)} checked={selected === true} onChange={onSelect} />
      )}
      <Dot tone={severityTones[alert.severity]} />
      <span className="txt">
        {fact}
        <span className="cause" title={text.cause}>
          {text.cause}
        </span>
      </span>
      <span className="when">{when(t, alert, now)}</span>
      {!compact && actions.length > 0 && <MoreMenu actions={actions} />}
      <Failure error={action.error} />
      {detailed && (
        <div className="alert-detail">
          <span className="secondary">
            {path !== null ? <Link to={path}>{alert.object.name}</Link> : alert.object.name}
            {alert.machine_name !== "" && alert.object.kind !== "machine" && (
              <>
                {" · "}
                <Link to={`/machines/${alert.machine_id}`}>{alert.machine_name}</Link>
              </>
            )}
          </span>
          <span className="cluster">
            {alert.muted && (
              <Pill tone="neutral" dot={false}>
                {t("alert.muted")}
              </Pill>
            )}
            <Pill tone={alertStateTones[state]}>{t(`alert.state_${state}`)}</Pill>
          </span>
          <span>{text.action}</span>
          {log.length > 0 && (
            <Fold label={t("alert.logs_label")} initiallyOpen={false}>
              <pre className="snippet mono">{log.join("\n")}</pre>
            </Fold>
          )}
        </div>
      )}
    </div>
  );
}

function when(t: Translate, alert: Alert, now: number): string {
  if (alert.resolved_at !== null) {
    return t("alert.resolved_ago", ago(t, alert.resolved_at, now));
  }
  if (alert.acknowledged_at !== null) {
    return t("alert.acknowledged_ago", ago(t, alert.acknowledged_at, now));
  }
  return t("alert.opened_ago", ago(t, alert.opened_at, now));
}
