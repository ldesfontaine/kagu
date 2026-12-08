import { useState } from "react";

import { keepService, renameRelease, revertService, type ReleaseState, type ServiceRelease } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import type { SegmentTone, StateTone } from "../lib/tone";
import { ago, formatClock } from "../lib/time";
import { reasonText } from "./ActionsCard";
import { Button } from "./Button";
import { Note } from "./Card";
import { Failure } from "./Failure";
import { Field, Input } from "./Field";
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
// une à une, la plus récente en tête. Aucun rang ne s'affiche (R-D2-12,
// R-VIE-9) : une version se dit par son nom, celui que le serveur rend
// (shown_label), son état, sa date et son auteur. Le rang ne sert qu'à la
// viser, pour la renommer ou y revenir. « Revenir à cette version » sur
// celles que le serveur dit reprenables (R-D2-9). Quand la dernière attend
// une décision, la décision vient en tête (R-VIE-4).
export function ReleaseTimeline({ serviceID, releases, now }: { serviceID: string; releases: readonly ServiceRelease[]; now: number }) {
  const t = useT();
  const [renaming, setRenaming] = useState<ServiceRelease | null>(null);
  const [reverting, setReverting] = useState<ServiceRelease | null>(null);
  const oldestFirst = [...releases].reverse();
  return (
    <>
      <Decision serviceID={serviceID} releases={releases} onRevert={setReverting} />
      <div className="ubar ubar-runs" role="img" aria-label={t("directory.releases_strip", releases.length)}>
        {oldestFirst.map((release) => (
          <span
            className={`ubar-seg ubar-${releaseTones[release.state]}`}
            key={release.number}
            title={`${release.shown_label} · ${t(`directory.release_state_${release.state}`)} · ${formatClock(release.requested_at)}`}
          />
        ))}
      </div>
      <List>
        {releases.map((release) => (
          <ReleaseRow key={release.number} release={release} now={now} onRename={() => setRenaming(release)} onRevert={() => setReverting(release)} />
        ))}
      </List>
      {renaming !== null && <RenameDialog serviceID={serviceID} release={renaming} onClose={() => setRenaming(null)} />}
      {reverting !== null && (
        <RevertWindow serviceID={serviceID} number={reverting.number} name={reverting.shown_label} onClose={() => setReverting(null)} />
      )}
    </>
  );
}

// La décision d'une version qui attend (R-VIE-4, D2 §3) : l'outil ne revient
// pas seul, la base ne reviendra pas avec lui ; « Garder cette version » ou
// « Revenir à » l'active, que le serveur dit reprenable. Rien d'autre : ni
// lien, ni autre geste.
function Decision({ serviceID, releases, onRevert }: { serviceID: string; releases: readonly ServiceRelease[]; onRevert: (release: ServiceRelease) => void }) {
  const t = useT();
  const action = useAction();
  if (releases[0]?.state !== "awaiting_decision") {
    return null;
  }
  const back = releases.find((release) => release.state === "active" && release.revertible);
  return (
    <Note tone="warn">
      <p>{t("service.no_auto_rollback", releases[0].shown_label)}</p>
      <p>{t("service.decision_data")}</p>
      <span className="cluster">
        <Button small variant="primary" disabled={action.busy} onClick={() => action.run(() => keepService(serviceID), { topic: "directory" })}>
          {t("release.keep")}
        </Button>
        {back !== undefined && (
          <Button small variant="secondary" onClick={() => onRevert(back)}>
            {t("service.revert_to", back.shown_label)}
          </Button>
        )}
      </span>
      <Failure error={action.error} />
    </Note>
  );
}

function ReleaseRow({ release, now, onRename, onRevert }: { release: ServiceRelease; now: number; onRename: () => void; onRevert: () => void }) {
  const t = useT();
  const author = release.actor_name !== "" ? release.actor_name : t(`audit.actor_${release.actor_kind}`);
  // Une version que le serveur ne reprendra pas, et qu'il dit : grisé avec sa
  // raison (G-9). Sans raison rendue (une version en échec), pas de bouton.
  const lockedRevert = !release.revertible && release.revert_refusal !== "";
  return (
    <div className="row">
      <Dot tone={dotTone(release.state)} />
      <RowText
        title={
          <span className="cluster">
            <span>{release.shown_label}</span>
            <Pill tone={dotTone(release.state)} small>
              {t(`directory.release_state_${release.state}`)}
            </Pill>
          </span>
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
      <Button small variant="link" onClick={onRename}>
        {t("release.rename")}
      </Button>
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

// « Renommer » (service.release.label, niveau 1) : le nom seul change, le
// serveur le juge et rend le nom montré. Prérempli du nom gardé.
function RenameDialog({ serviceID, release, onClose }: { serviceID: string; release: ServiceRelease; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const [label, setLabel] = useState(release.label);
  const submit = () => {
    action.run(() => renameRelease(serviceID, release.number, label), { topic: "directory", onDone: onClose });
  };
  return (
    <ModalForm
      title={t("release.rename")}
      onClose={onClose}
      dirty={label !== release.label}
      onSubmit={submit}
      submitLabel={t("release.rename")}
      submitIcon="check"
      busy={action.busy}
      canSubmit={label.trim() !== ""}
      error={action.error}
    >
      <Field label={t("release.label")} htmlFor="release-label">
        <Input id="release-label" mono type="text" maxLength={64} value={label} onChange={(event) => setLabel(event.target.value)} />
      </Field>
    </ModalForm>
  );
}
