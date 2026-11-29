// Le ton d'un état : ce qui va, ce qui demande attention, ce qui est en danger.
export type StateTone = "ok" | "warn" | "danger";

// Le ton d'une pastille : un état, ou une teinte sans verdict.
export type Tone = StateTone | "neutral" | "accent";

// Le ton d'un segment de frise : un état, ou rien quand il n'y a rien à dire.
export type SegmentTone = StateTone | "none";

// Les tons qu'une pastille sait dessiner ; la table couvre tout Tone, un ton
// de plus se refuse au typage.
const pillTones: Record<Tone, true> = { ok: true, warn: true, danger: true, neutral: true, accent: true };

// isTone : le ton reçu (du serveur, d'une page) est-il un ton que le front dessine ?
export function isTone(value: string): value is Tone {
  return Object.hasOwn(pillTones, value);
}
