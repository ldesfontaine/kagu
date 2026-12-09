import type { RestorationSteps } from "../api/backups";
import { useT } from "../i18n/context";
import { StepTrail } from "./StepTrail";

// Les étapes d'une chaîne de gestes (une restauration en place, un retour aux
// données d'avant), telles que le serveur les rend, et la phrase qu'il dit en
// plus quand elle s'est arrêtée (note : une clé de catalogue, vide sinon). Rien
// avant la première étape.
export function ChainTrail({ chain }: { chain: RestorationSteps }) {
  const t = useT();
  if (chain.steps.length === 0) {
    return null;
  }
  return (
    <>
      <StepTrail steps={chain.steps.map((one) => ({ key: one.key, state: one.state, at: one.at }))} />
      {chain.note !== "" && <p className="secondary">{t(chain.note)}</p>}
    </>
  );
}
