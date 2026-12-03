import { useState } from "react";

import { revertService, type ReleaseState, type ServiceRelease } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import type { SegmentTone, StateTone } from "../lib/tone";
import { ago, formatClock } from "../lib/time";
import { reasonText } from "./ActionsCard";
import { Button } from "./Button";
import { ModalForm } from "./ModalForm";
import { PickList, type PickOption } from "./PickList";
import { Dot, Pill } from "./Pill";
import { List, RowText, RowWhen } from "./Table";
import "./UptimeBar.scss";
import "./RunStrip.scss";

// Le ton d'une version : failed et refused se disent « en échec » (D2 §5).
const releaseTones: Record<ReleaseState, SegmentTone> = {
  pending: "none",
  active: "ok",
  superseded: "none",
  failed: "danger",
  awaiting_decision: "warn",
  refused: "danger",
};

function dotTone(state: ReleaseState): StateTone | "neutral" {
  const tone = releaseTones[state];
  return tone === "none" ? "neutral" : tone;
}

// Les versions d'un service : la frise dit la tendance, de la plus ancienne à
// la plus récente (le dessin d'UptimeBar, pas son sens) ; la liste les dit
// une à une, la plus récente en tête. Aucun rang ne s'affiche (R-D2-12) :
// une version se dit par son état, sa date et son auteur ; le rang ne sert
// qu'à la viser. « Revenir à cette version » sur celles que le serveur dit
// reprenables (R-D2-9).
export function ReleaseTimeline({ serviceID, releases, now }: { serviceID: string; releases: readonly ServiceRelease[]; now: number }) {
  const t = useT();
  const [reverting, setReverting] = useState<ServiceRelease | null>(null);
  const oldestFirst = [...releases].reverse();
  return (
    <>
      <div className="ubar ubar-runs" role="img" aria-label={t("directory.releases_strip", releases.length)}>
        {oldestFirst.map((release) => (
          <span
            className={`ubar-seg ubar-${releaseTones[release.state]}`}
            key={release.number}
            title={`${t(`directory.release_state_${release.state}`)} · ${formatClock(release.requested_at)}`}
          />
        ))}
      </div>
      <List>
        {releases.map((release) => (
          <ReleaseRow key={release.number} release={release} now={now} onRevert={() => setReverting(release)} />
        ))}
      </List>
      {reverting !== null && (
        <RevertWindow serviceID={serviceID} number={reverting.number} name={formatClock(reverting.requested_at)} onClose={() => setReverting(null)} />
      )}
    </>
  );
}

function ReleaseRow({ release, now, onRevert }: { release: ServiceRelease; now: number; onRevert: () => void }) {
  const t = useT();
  const author = release.actor_name !== "" ? release.actor_name : t(`audit.actor_${release.actor_kind}`);
  // Une ancienne version que le serveur ne reprendra pas : grisé avec sa
  // raison (G-9). Une version en échec n'a pas de bouton.
  const lockedRevert = release.state === "superseded" && !release.revertible && release.revert_refusal !== "";
  return (
    <div className="row">
      <Dot tone={dotTone(release.state)} />
      <RowText
        title={
          <Pill tone={dotTone(release.state)} small>
            {t(`directory.release_state_${release.state}`)}
          </Pill>
        }
      >
        {t("directory.release_by", author, formatClock(release.requested_at))}
        {release.reason !== "" && (
          <>
            {" · "}
            {reasonText(t, release.reason)}
          </>
        )}
        {lockedRevert && (
          <>
            {" · "}
            {t(release.revert_refusal)}
          </>
        )}
      </RowText>
      <RowWhen>{ago(t, release.requested_at, now)}</RowWhen>
      {release.revertible && (
        <Button small variant="link" onClick={onRevert}>
          {t("service.revert")}
        </Button>
      )}
      {lockedRevert && (
        <Button small variant="link" disabled title={t(release.revert_refusal)}>
          {t("service.revert")}
        </Button>
      )}
    </div>
  );
}

// « Revenir » (service.revert, R-D2-14) : la version revient, les données
// d'aujourd'hui restent (R-VIE-2). Revenir aussi aux données d'avant est
// grisé, avec sa raison, tant que la restauration en place n'existe pas
// (T09-15). name est le nom affiché de la version ; number la vise.
export function RevertWindow({ serviceID, number, name, onClose }: { serviceID: string; number: number; name: string; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const [data, setData] = useState("keep");
  const options: PickOption[] = [
    { value: "keep", icon: "database", name: t("service.revert_keep_data"), detail: t("service.revert_data") },
    { value: "with_data", icon: "archive", name: t("service.revert_with_data"), detail: null, unfit: { reason: t("service.revert_with_data_later") } },
  ];
  const submit = () => {
    action.run(() => revertService(serviceID, number), { topic: "directory", onDone: onClose });
  };
  return (
    <ModalForm
      title={t("service.revert_title", name)}
      onClose={onClose}
      dirty={false}
      onSubmit={submit}
      submitLabel={t("service.revert_to", name)}
      submitIcon="refresh"
      busy={action.busy}
      error={action.error}
    >
      <PickList name="revert-data" label={t("service.revert_title", name)} options={options} value={data} onChange={setData} />
    </ModalForm>
  );
}
