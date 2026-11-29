import type { GlyphShape } from "../lib/machineKind";
import type { StateTone } from "../lib/tone";
import "./Glyph.scss";

// Le dessin d'un objet, en tête de sa tuile : une machine, une VM (le trait en
// pointillé), un hôte qui en porte d'autres (le cadre doublé). Le point dit
// l'état d'un ton ; le mot est sur la puce à côté, jamais la couleur seule
// (G-6) : le dessin se tait pour le lecteur d'écran.
export function Glyph({ shape, tone }: { shape: GlyphShape; tone: StateTone | "neutral" }) {
  return (
    <span className={`glyph ${shape}`} aria-hidden="true">
      <span className={`glyph-dot ${tone}`} />
    </span>
  );
}
