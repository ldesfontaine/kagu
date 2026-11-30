import { folded } from "./select";

// La forme courte d'un nom proposé, celle de shape.Shorten côté serveur :
// sans accent, en minuscules, chaque suite de signes qui ne sont ni lettre
// ni chiffre devient un seul tiret, coupé à maxLength, sans tiret aux bords.
// Vide si rien n'en reste. internal/kit/shape/testdata/shorten.json tient
// les deux ensemble.
export function shortenName(text: string, maxLength: number): string {
  return folded(text)
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, maxLength)
    .replace(/-+$/, "");
}
