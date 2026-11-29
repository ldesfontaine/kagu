import { isTone } from "../lib/tone";
import { Pill } from "./Pill";

// La puce d'état à mot (G-6) : le mot de l'état et son ton, tels que
// l'appelant les reçoit ; elle ne choisit rien. Le serveur rendra l'un et
// l'autre (B-7). Un ton que le front ne connaît pas reste neutre, jamais vert.
// Le mot seul : ni machine ni environnement à côté (R-OBJ-10).
export function StatusPill({ word, tone, small = false }: { word: string; tone: string; small?: boolean }) {
  return (
    <Pill tone={isTone(tone) ? tone : "neutral"} small={small}>
      {word}
    </Pill>
  );
}
