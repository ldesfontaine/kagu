import type { APIToken } from "../api/apiTokens";
import type { Gesture } from "../api/gestures";

// La page « Agents IA » (G2) : son adresse, et l'ancre de chacun de ses cinq
// blocs, dans l'ordre de la page. internal/kit/lang/links.go écrit les mêmes
// ancres ; le test des renvois (menuLinks.test.ts) échoue si l'une manque.
export const agentsPagePath = "/agents-ia";

export const agentsBlockAnchors = {
  requests: "demandes",
  tokens: "jetons",
  activity: "activite",
  mcp: "point-mcp",
  gestures: "gestes",
} as const;

// Le filtre de la liste des jetons : tous, ou un usage (R-G2-6).
export type UsageFilter = "all" | APIToken["usage"];

export function tokensOfUsage(tokens: readonly APIToken[], filter: UsageFilter): APIToken[] {
  return filter === "all" ? [...tokens] : tokens.filter((token) => token.usage === filter);
}

// Le bloc Jetons s'ouvre sur « Brancher un agent IA » tant qu'aucun jeton
// d'agent IA n'existe.
export function hasAgentToken(tokens: readonly APIToken[]): boolean {
  return tokens.some((token) => token.usage === "agent");
}

// Le filtre de la table des gestes : un niveau (0 à 4) et un objet, ou tous.
export interface GestureFilter {
  level: number | null;
  object: string | null;
}

export function gesturesFiltered(gestures: readonly Gesture[], filter: GestureFilter): Gesture[] {
  return gestures.filter((gesture) => (filter.level === null || gesture.level === filter.level) && (filter.object === null || gesture.object === filter.object));
}

// Les objets que la table offre au filtre : ceux que le serveur rend, rangés
// par nom, sans doublon ni objet vide.
export function objectsOf(gestures: readonly Gesture[]): string[] {
  return [...new Set(gestures.map((gesture) => gesture.object).filter((object) => object !== ""))].sort();
}

// Les niveaux que le serveur rend, du plus bas au plus haut.
export function levelsOf(gestures: readonly Gesture[]): number[] {
  return [...new Set(gestures.map((gesture) => gesture.level))].sort((a, b) => a - b);
}
