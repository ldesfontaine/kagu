import { Stat, type StatFact } from "./Card";

// La bande de faits d'une fiche : quatre cases compactes sur une rangée,
// deux par ligne sous 1100 px, une sur un téléphone. Chaque case est un
// chiffre clé (Stat), le pied sur toute sa largeur.
export function FactStrip({ facts }: { facts: readonly [StatFact, StatFact, StatFact, StatFact] }) {
  return (
    <div className="grid-4 fact-strip">
      {facts.map((fact) => (
        <Stat key={fact.label} compact wideFoot {...fact} />
      ))}
    </div>
  );
}
