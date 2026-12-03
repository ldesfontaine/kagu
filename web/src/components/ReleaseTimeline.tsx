import type { ReleaseState, ServiceRelease } from "../api/directory";
import { useT } from "../i18n/context";
import type { SegmentTone, StateTone } from "../lib/tone";
import { ago, formatClock } from "../lib/time";
import { reasonText } from "./ActionsCard";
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
// une version se dit par son état, sa date et son auteur.
export function ReleaseTimeline({ releases, now }: { releases: readonly ServiceRelease[]; now: number }) {
  const t = useT();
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
          <ReleaseRow key={release.number} release={release} now={now} />
        ))}
      </List>
    </>
  );
}

function ReleaseRow({ release, now }: { release: ServiceRelease; now: number }) {
  const t = useT();
  const author = release.actor_name !== "" ? release.actor_name : t(`audit.actor_${release.actor_kind}`);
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
      </RowText>
      <RowWhen>{ago(t, release.requested_at, now)}</RowWhen>
    </div>
  );
}
