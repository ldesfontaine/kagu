import { useResource, type Resource } from "../hooks/useResource";
import { api } from "./client";
import { route } from "./routes";

// Les jetons d'API : ce qu'un jeton lit de l'API, pour mcp-maison ou un
// script, et en écriture les verbes qu'il peut déclencher. Chemin sans sujet du direct : relu à la demande de la page, ou
// quand tout se relit. Le jeton n'y figure que masqué ; le clair ne sort
// qu'à sa création.

export type APITokenUsage = "agent" | "ci";

export interface APIToken {
  id: string;
  name: string;
  // Le client qui porte ce jeton, et lui seul (R-A4-19).
  client: string;
  masked: string;
  scope: "read" | "write";
  // À quoi il sert : un agent IA, ou une intégration continue (D8).
  usage: APITokenUsage;
  // Les verbes déclenchés et les cases de lecture cochées, vide pour une
  // lecture ou une écriture sans case cochée.
  verbs: string[];
  // Où les verbes portent : null pour toutes les machines (les invités
  // Proxmox, les environnements, les services), une liste sinon, vide pour
  // aucune.
  machines: string[] | null;
  guests: number[] | null;
  environments: string[] | null;
  services: string[] | null;
  created_at: string;
  // Toujours une date : aucun jeton n'est sans échéance.
  expires_at: string;
  last_used_at: string | null;
  // Quand ses demandes ont été suspendues (trois refus en une heure) ; nul sinon.
  requests_suspended_at: string | null;
  // L'instant où la mise à jour a resserré ce jeton (échéance, machines) ;
  // nul pour un jeton qu'elle n'a pas touché.
  narrowed_at: string | null;
}

// Un verbe offert à la création : label et summary sont des clés de
// catalogue, reverse l'identifiant du verbe qui le défait, level son niveau
// (1 ou 2). Un verbe de niveau 2 (confirm, déduit par le serveur) n'a pas
// d'inverse : le jeton dépose une demande, l'opérateur la confirme.
export interface VerbOffer {
  id: string;
  label: string;
  summary: string;
  reverse: string;
  level: number;
  confirm: boolean;
}

// Une case de lecture offerte à la création (R-A4-2) : « lire les journaux ».
// Elle se coche exprès, sur toute portée, et part dans verbs avec les verbes.
export interface ReadOffer {
  id: string;
  label: string;
  summary: string;
}

// Ce que mcp-maison lit dans son .env, tiré de l'adresse d'écoute.
export interface APITokenEnv {
  mcp_host: string;
  kagu_url: string;
}

// Une machine que la liste à cocher offre.
export interface ReachMachine {
  id: string;
  name: string;
}

// Un environnement que la liste à cocher offre, avec le nom de son projet.
// Le serveur n'y met jamais le socle.
export interface ReachEnvironment {
  id: string;
  project: string;
  name: string;
}

// Un service que la liste à cocher offre, avec l'environnement où il est rangé.
export interface ReachService {
  id: string;
  name: string;
  environment_id: string;
}

// Ce que « Brancher un agent IA » préremplit (R-G2-10) : le serveur le dit,
// l'écran ne tient aucune liste de verbes. Aucune portée limitée : tous les
// environnements, ceux créés plus tard aussi ; le socle reste fermé par la porte.
export interface APITokenConnect {
  usage: APITokenUsage;
  scope: APITokenScope;
  // Les verbes et les cases de lecture cochés d'avance.
  verbs: string[];
  days: number;
}

export interface APITokensState {
  tokens: APIToken[];
  // Les machines connues, par nom, pour limiter un jeton.
  machines: ReachMachine[];
  environments: ReachEnvironment[];
  services: ReachService[];
  limit: number;
  // Les échéances offertes, en jours : aucune n'est sans échéance.
  lifetimes: { days: number[]; default_days: number };
  verbs: VerbOffer[];
  reads: ReadOffer[];
  env: APITokenEnv;
  connect: APITokenConnect;
}

export interface APITokenResponse {
  token: string;
  item: APIToken;
}

export type APITokenScope = APIToken["scope"];

// Les verbes ne vont qu'avec l'écriture ; une case de lecture part aussi dans
// verbs, sur toute portée.
export interface APITokenRequest extends ReachRequest {
  name: string;
  client: string;
  expires_in_days: number;
  scope: APITokenScope;
  // Absent : un agent IA.
  usage?: APITokenUsage;
  verbs?: string[];
}

// Une clé absente vaut « toutes » ; une liste, même vide, limite.
export interface ReachRequest {
  machines?: string[];
  guests?: number[];
  environments?: string[];
  services?: string[];
}

const apiTokensPath = "/api/settings/api-tokens";

export function useAPITokens(): Resource<APITokensState> {
  return useResource<APITokensState>(apiTokensPath);
}

// Le jeton revient en clair, cette fois seulement.
export async function createAPIToken(body: APITokenRequest): Promise<APITokenResponse> {
  return api.send<APITokenResponse>(route("POST /api/settings/api-tokens"), body);
}

export async function deleteAPIToken(id: string): Promise<void> {
  return api.send(route("DELETE /api/settings/api-tokens/{id}", { id }));
}

// « Relancer » : le jeton peut de nouveau déposer des demandes.
export async function resumeAPITokenRequests(id: string): Promise<void> {
  return api.send(route("POST /api/settings/api-tokens/{id}/actions/resume-requests", { id }));
}

// Révoque tous les jetons d'un coup ; rend leur nombre.
export async function revokeAllAPITokens(): Promise<{ revoked: number }> {
  return api.send<{ revoked: number }>(route("POST /api/settings/api-tokens/revoke-all"));
}

// Remplace la portée du jeton : ce que la requête ne dit pas redevient « toutes ».
export async function setAPITokenReach(id: string, body: ReachRequest): Promise<APIToken> {
  return api.send<APIToken>(route("PUT /api/settings/api-tokens/{id}/reach", { id }), body);
}
