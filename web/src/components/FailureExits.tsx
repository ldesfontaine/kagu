import type { RunLine } from "../api/actions";
import type { DiagnosisCapture } from "../api/diagnosis";
import { useT } from "../i18n/context";
import { reasonText } from "./ActionsCard";
import { CapturedLines, latestCapturePerUnit } from "./CapturedLines";
import { Fold } from "./Disclosure";
import { PlainText } from "./PlainText";
import "./DeployCard.scss";

// Ce que le run raté dit de lui-même : sa raison (la clé du protocole), sa
// sortie, et les dernières lignes que l'agent a capturées à l'échec, telles
// que l'API les rend.
export interface FailedRun {
  reason: string;
  output: readonly RunLine[];
  captures: readonly DiagnosisCapture[];
}

// Les sorties d'un déploiement raté (R-D2-11), sous la bande d'échec. Étape
// 6 : la première seule, « Voir pourquoi », qui déplie sur place la raison en
// une phrase, la sortie du run et les dernières lignes capturées, en texte
// brut. « Ouvrir un terminal » et « Ton agent IA » viennent avec leur fiche ;
// d'ici là elles ne s'affichent pas, pas même grisées (D2 §9).
export function FailureExits({ run }: { run: FailedRun }) {
  const t = useT();
  return (
    <Fold label={t("fail.why")} initiallyOpen={false}>
      <span className="stack">
        <span>{reasonText(t, run.reason)}</span>
        {run.output.length > 0 && <PlainText className="deploy-output secondary" source={t("diagnosis.source_command_output")} text={run.output.map((line) => line.line).join("\n")} />}
        {latestCapturePerUnit(run.captures).map((capture) => (
          <CapturedLines key={capture.unit.text} capture={capture} />
        ))}
      </span>
    </Fold>
  );
}
