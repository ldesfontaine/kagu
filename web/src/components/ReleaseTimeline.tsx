import { useState } from "react";

import { renameRelease, type ReleaseState, type ServiceRelease } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import type { SegmentTone, StateTone } from "../lib/tone";
import { ago, formatClock } from "../lib/time";
import { reasonText } from "./ActionsCard";
import { Button } from "./Button";
import { Field, Input } from "./Field";
import { ModalForm } from "./ModalForm";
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
// viser, pour la renommer.
export function ReleaseTimeline({ serviceID, releases, now }: { serviceID: string; releases: readonly ServiceRelease[]; now: number }) {
  const t = useT();
  const [renaming, setRenaming] = useState<ServiceRelease | null>(null);
  const oldestFirst = [...releases].reverse();
  return (
    <>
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
          <ReleaseRow key={release.number} release={release} now={now} onRename={() => setRenaming(release)} />
        ))}
      </List>
      {renaming !== null && <RenameDialog serviceID={serviceID} release={renaming} onClose={() => setRenaming(null)} />}
    </>
  );
}

function ReleaseRow({ release, now, onRename }: { release: ServiceRelease; now: number; onRename: () => void }) {
  const t = useT();
  const author = release.actor_name !== "" ? release.actor_name : t(`audit.actor_${release.actor_kind}`);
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
      </RowText>
      <RowWhen>{ago(t, release.requested_at, now)}</RowWhen>
      <Button small variant="link" onClick={onRename}>
        {t("release.rename")}
      </Button>
    </div>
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
