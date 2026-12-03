import type { RunLine } from "../api/actions";
import { useT } from "../i18n/context";
import { reasonText } from "./ActionsCard";
import { Fold } from "./Disclosure";
import "./DeployCard.scss";

// Ce que le run raté dit de lui-même : sa raison (la clé du protocole) et sa
// sortie, telles que l'API les rend.
export interface FailedRun {
  reason: string;
  output: readonly RunLine[];
}

// Les sorties d'un déploiement raté (R-D2-11), sous la bande d'échec. Étape
// 6 : la première seule, « Voir pourquoi », qui déplie sur place la raison en
// une phrase et la sortie du run, en texte brut. « Ouvrir un terminal » et
// « Ton agent IA » viennent avec leur fiche ; d'ici là elles ne s'affichent
// pas, pas même grisées (D2 §9).
export function FailureExits({ run }: { run: FailedRun }) {
  const t = useT();
  return (
    <Fold label={t("fail.why")} initiallyOpen={false}>
      <span className="stack">
        <span>{reasonText(t, run.reason)}</span>
        {run.output.length > 0 && <pre className="deploy-output secondary">{run.output.map((line) => line.line).join("\n")}</pre>}
      </span>
    </Fold>
  );
}
