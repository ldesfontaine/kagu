import type { DiagnosisCapture } from "../api/diagnosis";
import { useT } from "../i18n/context";
import { formatClock } from "../lib/time";
import { PlainText } from "./PlainText";

// Les dernières lignes d'une unité, prises à l'échec et masquées par l'agent.
// La marque se lit par sa source (« journal du conteneur app »).
export function CapturedLines({ capture }: { capture: DiagnosisCapture }) {
  const t = useT();
  return (
    <span className="stack">
      <PlainText source={t("diagnosis.source_container_log", capture.unit.text)} text={capture.lines.map((line) => line.text).join("\n")} />
      <span className="secondary muted">
        {formatClock(capture.captured_at)}
        {capture.truncated && ` · ${t("diagnosis.capture_truncated")}`}
      </span>
    </span>
  );
}

// La capture la plus récente de chaque unité : le serveur les rend de la plus
// récente à la plus ancienne.
export function latestCapturePerUnit(captures: readonly DiagnosisCapture[]): DiagnosisCapture[] {
  const latest: DiagnosisCapture[] = [];
  for (const capture of captures) {
    if (!latest.some((kept) => kept.unit.text === capture.unit.text)) {
      latest.push(capture);
    }
  }
  return latest;
}
