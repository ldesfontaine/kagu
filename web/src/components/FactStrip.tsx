import { Stat, type StatFact } from "./Card";
import { Icon } from "./Icon";
import "./FactStrip.scss";

// Un fait qui accompagne la bande sans y prendre une case : une ligne dessous.
export type StripLine = Pick<StatFact, "icon" | "label" | "value" | "foot">;

// La bande de faits d'une fiche : quatre cases compactes sur une rangée,
// deux par ligne sous 1100 px, une sur un téléphone. Chaque case est un
// chiffre clé (Stat), le pied sur toute sa largeur. `line` : un cinquième
// fait, en une ligne sous les cases (le débit du réseau d'une machine).
export function FactStrip({ facts, line }: { facts: readonly [StatFact, StatFact, StatFact, StatFact]; line?: StripLine }) {
  return (
    <div className="fact-strip">
      <div className="grid-4">
        {facts.map((fact) => (
          <Stat key={fact.label} compact wideFoot {...fact} />
        ))}
      </div>
      {line !== undefined && (
        <p className="fact-strip-line">
          <span className="label">
            <Icon name={line.icon} />
            <span>{line.label}</span>
          </span>
          <b>{line.value}</b>
          <span>{line.foot}</span>
        </p>
      )}
    </div>
  );
}
