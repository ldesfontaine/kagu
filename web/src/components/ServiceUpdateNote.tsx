import type { ServiceRelease, VersionChange } from "../api/directory";
import { useT } from "../i18n/context";
import { failedUpdate } from "../lib/updates";
import { formatClock } from "../lib/time";
import { Pill } from "./Pill";
import "./ServiceUpdateNote.scss";

// La dernière version d'un service, quand elle porte une montée de version
// qui demande un regard : encore jugée par la machine, ou revenue à la
// version d'avant. Une montée qui tient, un redéploiement sans montée, ou
// aucune version, ne disent rien. Partagée par la carte Mise à jour d'un
// conteneur et la carte Déployer du service.
export function ServiceUpdateNote({ release, change }: { release: ServiceRelease | null; change: VersionChange | null }) {
  const t = useT();
  if (release === null || change === null) {
    return null;
  }
  if (release.state === "pending") {
    return <span className="secondary">{t("update.pending_note", change.to_version)}</span>;
  }
  const failure = failedUpdate(release);
  if (failure === null) {
    return null;
  }
  return (
    <div className="service-update-note">
      <Pill tone={failure.tone}>{t("update.failed_title", change.to_version)}</Pill>
      <span className="secondary">{t(failure.key, formatClock(release.settled_at ?? release.requested_at), change.from_version)}</span>
    </div>
  );
}
