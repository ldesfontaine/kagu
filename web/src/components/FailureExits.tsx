import { Link } from "react-router";

import type { RunLine } from "../api/actions";
import type { DiagnosisCapture } from "../api/diagnosis";
import type { ServiceAgents } from "../api/directory";
import { useT } from "../i18n/context";
import { agentsPagePath } from "../lib/agentsPage";
import { reasonText } from "./ActionsCard";
import { CapturedLines, latestCapturePerUnit } from "./CapturedLines";
import { CopyButton } from "./Copy";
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

// Les sorties d'un déploiement raté (R-D2-11), sous la bande d'échec.
// « Voir pourquoi » déplie sur place la raison en une phrase, la sortie du run
// et les dernières lignes capturées, en texte brut. La troisième sortie dit si
// un agent IA couvre le service : le serveur compte (agents), l'écran lit.
// « Ouvrir un terminal » vient avec sa fiche ; d'ici là elle ne s'affiche pas,
// pas même grisée (D2 §9). Sans agents (lecture par jeton, ou pas encore lue),
// la troisième sortie n'est pas là.
export function FailureExits({ run, agents = null }: { run: FailedRun; agents?: ServiceAgents | null }) {
  const t = useT();
  return (
    <>
      <Fold label={t("fail.why")} initiallyOpen={false}>
        <span className="stack">
          <span>{reasonText(t, run.reason)}</span>
          {run.output.length > 0 && <PlainText className="deploy-output secondary" source={t("diagnosis.source_command_output")} text={run.output.map((line) => line.line).join("\n")} />}
          {latestCapturePerUnit(run.captures).map((capture) => (
            <CapturedLines key={capture.unit.text} capture={capture} />
          ))}
        </span>
      </Fold>
      {agents !== null && <AgentExit agents={agents} />}
    </>
  );
}

// Un agent IA couvre le service : il voit l'échec dans sa liste « à traiter »,
// et la référence se copie pour la lui donner. Sinon, la page où le brancher.
// Un service qui tient la porte dit son message : aucun agent n'y touche.
function AgentExit({ agents }: { agents: ServiceAgents }) {
  const t = useT();
  if (agents.at_the_door) {
    return <p className="secondary">{t("fail.agent_door")}</p>;
  }
  if (agents.tokens > 0) {
    return (
      <p className="secondary">
        {t("fail.agent_covered")} <CopyButton text={agents.reference} label={t("fail.copy_reference")} />
      </p>
    );
  }
  return (
    <p className="secondary">
      {t("fail.agent_none")} <Link to={agentsPagePath}>{t("fail.agent_connect")}</Link>
    </p>
  );
}
