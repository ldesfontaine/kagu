import { useResource, type Resource } from "../hooks/useResource";
import { api, segment } from "./client";
import { route } from "./routes";
import type { DeletionPlan } from "./deletion";
import type { AddressLine } from "./directory";
import type { Lifecycle } from "./lifecycle";
import type { ProxmoxSummary } from "./proxmox";
import type { ModuleID } from "../lib/modules";
import type { Step } from "../lib/steps";

// Les machines et leurs jetons d'enrôlement, sur le modèle d'api/probes.
// Sujet du direct : « machines », que topicsOf devine du chemin. Ce qu'une
// machine porte (sondes, conteneurs, mesures, réseau) se lit par le module
// de cette ressource.

export type MachinePresence = "online" | "offline" | "unexpected" | "archived";

export interface Machine {
  id: string;
  name: string;
  hostname: string;
  address: string;
  os: string;
  arch: string;
  // Le flux de son agent est ouvert.
  online: boolean;
  // L'état que le serveur juge (machine.PresenceState) : l'écran le lit, il ne
  // le recalcule pas.
  presence: MachinePresence;
  // Ce que l'agent a dit à l'ouverture du flux et que le serveur a refusé
  // (system, version) ; la valeur affichée est celle d'avant.
  report_rejected: string[];
  // À mettre à jour en dernier : la machine porte le chemin des ordres
  // (proxy, VPN…). Réglé par l'opérateur seul.
  update_last: boolean;
  last_seen_at: string | null;
  // L'agent courant : l'actif, sinon le dernier révoqué ; null tant
  // qu'aucun ne s'est enrôlé.
  agent: Agent | null;
  // Le support du système, seulement quand la fin de support est activée
  // sous Paramètres.
  lifecycle?: Lifecycle;
  // Les mises à jour de sécurité en attente, pour trier la liste ; nul tant
  // que le relevé n'est pas observé.
  security_pending: number | null;
  // L'hôte Proxmox que la machine porte, ou la VM qu'elle est sur un hôte.
  proxmox: ProxmoxSummary;
  // Ce que l'agent reconnaît sur la machine par ses signes locaux ; vide sans
  // agent ou quand rien n'est reconnu. Un rôle ne donne aucun droit.
  roles: MachineRole[];
  // Ce que l'opérateur en fait, choisi à l'ajout ; et les modules qu'elle porte,
  // ceux de son rôle et ceux que l'agent observe.
  role: RoleID;
  modules: ModuleID[];
  // Son domaine de base et son nom public ; vides sans valeur.
  base_domain: string;
  public_name: string;
  // Où elle tourne : le type retenu, la correction de l'opérateur seule (vide
  // sans), et l'hôte qui la porte, null s'il n'est pas connu.
  kind: KindID;
  kind_override: KindID | "";
  host: MachineHost | null;
}

// Les types de machine (liste fermée du serveur). « vps » se déduit : virtualisée
// sans hôte connu, avec une adresse publique ; sinon c'est une VM.
export type KindID = "physical" | "vm" | "lxc" | "vps" | "unknown";

// L'hôte d'une machine : celui que l'opérateur a désigné (override), sinon
// celui dont l'API de l'hyperviseur rapproche la machine d'un invité (guest).
export interface MachineHost {
  machine_id: string;
  machine_name: string;
  node: string;
  source: "override" | "guest";
}

// Les rôles qu'une machine peut recevoir (liste fermée du serveur).
export type RoleID = "generic" | "docker" | "proxmox";

// Un rôle de la liste fermée du serveur (« proxmox_ve »), avec la version
// trouvée, vide si elle n'est pas lisible.
export interface MachineRole {
  name: string;
  version: string;
}

// Un droit de l'agent et, pour un droit borné, ses chemins.
export interface Capability {
  name: string;
  paths: string[];
}

// Un droit tel que l'agent le rapporte : unavailable dit pourquoi son compte
// ne peut pas l'exercer sur la machine (vide quand il le peut). Le droit coché
// reste coché : l'agent refusera l'ordre, avec cette raison. until est
// l'échéance d'un droit à durée (R-A3-5), null sans échéance.
export interface ReportedCapability extends Capability {
  unavailable: string;
  until: string | null;
}

// Le compte système sous lequel l'agent tourne ; name est vide quand il n'a
// pas de nom lisible, l'uid 0 dit alors root.
export interface Account {
  uid: number;
  name: string;
}

// Ce que l'agent rapporte de son fichier, ce que son jeton demandait, et
// s'ils diffèrent. L'agent applique ceux de son fichier.
export interface Agent {
  id: string;
  version: string;
  enrolled_at: string;
  revoked_at: string | null;
  capabilities: ReportedCapability[];
  reported_at: string | null;
  requested: Capability[];
  capabilities_differ: boolean;
  // L'empreinte de la clé du serveur que l'agent a épinglée ; vide tant
  // qu'il n'a rien dit, ou s'il n'en a pas.
  server_key_fingerprint: string;
  // L'empreinte « SHA256:… » de la clé de l'agent : join affiche la même
  // dans le terminal (R-B1-10).
  key_fingerprint: string;
  // Le compte que l'agent a dit à l'ouverture de son flux ; null tant qu'il
  // n'a rien dit (un agent plus ancien).
  run_as: Account | null;
  // L'agent revient seul à sa version d'avant si une mise à jour n'est pas
  // confirmée ; sans cela, le serveur ne lui en envoie aucune.
  rollback_capable: boolean;
  // Les ancres de confiance locales que l'agent dit tenir.
  anchors: AgentAnchors;
  // D'où l'agent tient ses droits : sa politique (policy_digest en est
  // l'empreinte SHA-256), identity.json faute de politique, ou rien
  // (refused : la politique ne se lit pas ou est mal gardée, observe seul).
  // Vide pour un agent d'avant.
  policy_source: "" | "policy" | "identity" | "refused";
  policy_digest: string;
  // Source refused : pourquoi, tel que l'agent le rapporte ; null sinon, et
  // chez un agent d'avant, qui ne le dit pas.
  policy_refusal: PolicyRefusal | null;
  // Source identity : la ligne qui recopie les droits dans la politique
  // (policy migrate), rendue par le serveur ; vide sinon.
  migrate_line: string;
  // Par droit connu, le verdict du serveur : l'écran l'affiche sans le
  // recalculer.
  fit: Record<string, RightFit>;
  // Plus ancien que le serveur (R-B2-9), et les genres d'ordres du serveur
  // qu'il ne reçoit pas : jugés par le serveur, jamais recalculés ici.
  behind: boolean;
  missing_kinds: string[];
  // L'onglet Droits, tel que le serveur l'a jugé et écrit ; null tant que
  // l'agent n'a pas rapporté ses droits, et pour un agent révoqué.
  rights: AgentRights | null;
}

// Pourquoi l'agent refuse sa politique (agentpolicy.RefusedReasons) : le
// détail (le chemin ou la clé en cause) vient de la machine et s'affiche en
// texte brut ; fix_line, la commande qui corrige, écrite par le serveur, vide
// quand il n'y en a pas.
export interface PolicyRefusal {
  reason: "mode" | "owner" | "unknown_key" | "missing" | "unreadable";
  detail: string;
  fix_line: string;
}

// Un jeu de droits (agentpolicy.Set).
export type RightsSet = "observe" | "manage" | "root";

// Les droits d'un agent pour l'onglet Droits (R-A3-13) : le jeu (vide :
// personnalisé ; refused : la politique est refusée, aucun jeu ne tient), les lignes --set des autres jeux, la machine du serveur en
// « Gérer en root » (R-DROIT-5), si le compte de l'agent vaut root sur sa
// machine tel que l'agent le mesure (R-A3-12), cinq groupes, et la ligne du jeu qui refait
// les prérequis quand Docker refuse le compte de l'agent (vide sinon).
// Toutes les lignes sont écrites par le serveur.
export interface AgentRights {
  set: RightsSet | "" | "refused";
  set_lines: SetLine[];
  root_here: boolean;
  root_equivalent: boolean;
  groups: RightsGroup[];
  prepare_line: string;
}

export interface SetLine {
  set: RightsSet;
  line: string;
}

// Un groupe de l'onglet Droits.
export type RightsGroupName = "see" | "deploy" | "backup" | "enter" | "network";

// Un groupe : son verdict (permis jusqu'à until, null sans échéance), « vaut
// root » (worth_root), terminal.host posé (host_terminal), ses droits pour le
// détail, la ligne constante qui l'ouvre (vide s'il est permis), le droit
// que « Demander ce droit à la machine » demande alors (vide s'il est permis)
// et la ligne revoke qui retire ce qu'il porte (vide sans rien à retirer).
export interface RightsGroup {
  name: RightsGroupName;
  state: RightState;
  until: string | null;
  worth_root: boolean;
  host_terminal: boolean;
  rights: GroupRight[];
  grant_line: string;
  request_right: string;
  revoke_line: string;
}

export interface GroupRight {
  name: string;
  paths: string[];
  state: RightState;
  until: string | null;
}

// L'état d'un droit, tel que le serveur le rend (agentpolicy.Fit) : ok, le
// droit couvre ce qu'on veut ; missing, l'agent en a rapporté et aucun ne le
// couvre ; unavailable, le droit couvre mais le compte de l'agent ne peut pas
// l'exercer ; unknown, l'agent n'a pas encore rapporté ses droits, il jugera
// lui-même.
export type RightState = "ok" | "missing" | "unavailable" | "unknown";

// reason dit pourquoi un droit porté est unavailable.
export interface RightFit {
  state: RightState;
  reason: string;
}

// L'état d'un type d'ancre sur une machine : des valeurs posées, rien de posé
// (l'ordre qu'il borne est refusé), ou un fichier dont les valeurs ne se
// lisent pas (refusé aussi, autrement corrigé).
type AnchorState = "set" | "none" | "unreadable";

// Un type d'ancre du registre du serveur (internal/fact/anchor), tel qu'un agent le
// tient : right est le droit dont l'ordre est borné.
export interface AnchorKind {
  name: string;
  right: string;
  max: number;
  state: AnchorState;
  values: string[];
}

// reported est faux chez un agent d'avant les ancres : il ne les applique pas.
export interface AgentAnchors {
  reported: boolean;
  kinds: AnchorKind[];
}

export interface PendingToken {
  id: string;
  name: string;
  masked: string;
  expires_at: string;
  reenroll: boolean;
}

export interface MachinesResponse {
  machines: Machine[];
  pending: PendingToken[];
  join: JoinOffer;
}

// Ce que l'écran « Ajouter une machine » montre (B1) : ready est faux sans
// adresse publique en https, l'ajout est alors fermé et domain_line dit la
// commande qui pose le domaine (R-B1-13) ; sets, les trois jeux dans l'ordre,
// chacun avec ses droits groupés comme l'onglet Droits.
export interface JoinOffer {
  ready: boolean;
  domain_line: string;
  sets: JoinSet[];
}

export interface JoinSet {
  set: RightsSet;
  groups: JoinGroup[];
}

export interface JoinGroup {
  name: RightsGroupName;
  rights: string[];
}

// La réponse d'un jeton d'enrôlement : command est la ligne join, sans le
// jeton, qui se colle seul en seconde ligne. reenroll_lines, les deux
// commandes qui arrêtent l'agent en place et retirent son identité avant
// join, l'une après l'autre ; vide pour un ajout.
export interface TokenResponse {
  id: string;
  name: string;
  token: string;
  set: RightsSet;
  command: string;
  cloud_init: string;
  reenroll_lines: string[];
  expires_at: string;
}

// L'arrivée d'une machine, lue sur son jeton (R-B1-11) : son état, que le
// serveur juge, et les étapes que join a cochées, dans l'ordre.
export type ArrivalState = "pending" | "expired" | "enrolled";

export interface Arrival {
  state: ArrivalState;
  expires_at: string;
  steps: Step[];
}

// « Installer le proxy sur cette machine » : offert ou non, et pourquoi pas.
// Le serveur le juge (R-D5-13) ; l'écran l'affiche sans le recalculer.
type ProxyInstallReason = "" | "present" | "ports_unknown" | "ports_taken";

export interface ProxyInstall {
  offered: boolean;
  reason: ProxyInstallReason;
  // L'environnement de « socle » où le geste range le modèle ; vide sans
  // socle, le serveur refuse alors.
  environment_id: string;
}

// La fiche : la machine, et la frise de son arrivée, vide si son jeton est
// purgé.
export interface MachineSheet extends Machine {
  arrival: Step[];
  proxy_install: ProxyInstall;
}

const machinesPath = "/api/machines";

function machinePath(id: string): string {
  return `${machinesPath}/${segment(id)}`;
}

// wanted à faux : rien n'est lu, pour une liste qui ne sert que sous un choix.
export function useMachines(wanted = true): Resource<MachinesResponse> {
  return useResource<MachinesResponse>(wanted ? machinesPath : null);
}

// Un jeton à usage unique pour enrôler une machine neuve, avec le jeu de
// droits choisi, que la ligne join porte en clair.
export async function createMachineToken(name: string, role: RoleID, set: RightsSet): Promise<TokenResponse> {
  return api.send<TokenResponse>(route("POST /api/machines/tokens"), { name, role, set });
}

// Change le rôle de la machine, donc ses modules ; ses droits ne bougent pas.
export async function setMachineRole(machineID: string, role: RoleID): Promise<void> {
  await api.send(route("PUT /api/machines/{id}/role", { id: machineID }), { role });
}

// Corrige où tourne la machine : son type (vide : le type déduit) et l'hôte qui
// la porte (vide : aucun désigné).
export async function setMachinePlacement(machineID: string, kindOverride: KindID | "", hostOverride: string): Promise<Machine> {
  return api.send<Machine>(route("PUT /api/machines/{id}/placement", { id: machineID }), { kind_override: kindOverride, host_override: hostOverride });
}

// Pose, change ou retire (vide) le domaine de base de la machine.
export async function setMachineBaseDomain(machineID: string, baseDomain: string): Promise<Machine> {
  return api.send<Machine>(route("PUT /api/machines/{id}/base-domain", { id: machineID }), { base_domain: baseDomain });
}

// Pose, change ou retire (vide) le nom public de la machine.
export async function setMachinePublicName(machineID: string, publicName: string): Promise<Machine> {
  return api.send<Machine>(route("PUT /api/machines/{id}/public-name", { id: machineID }), { public_name: publicName });
}

// Le relevé de l'enregistrement générique : le nom tiré au hasard et résolu,
// valide quand il ne pointe que vers la machine ; la ligne est celle d'une
// adresse, que le serveur a jugée.
export interface BaseDomainVerdict extends AddressLine {
  checked_at: string;
  name: string;
  valid: boolean;
}

// « Vérifier » : une lecture, rien n'est écrit.
export async function checkMachineBaseDomain(machineID: string): Promise<BaseDomainVerdict> {
  return api.send<BaseDomainVerdict>(route("POST /api/machines/{id}/actions/check-base-domain", { id: machineID }));
}

// L'avancement d'un jeton, servi ou non ; null : rien n'est lu.
export function useTokenArrival(id: string | null): Resource<Arrival> {
  return useResource<Arrival>(id === null ? null : `${machinesPath}/tokens/${segment(id)}/progress`);
}

export function useMachineSheet(id: string): Resource<MachineSheet> {
  return useResource<MachineSheet>(machinePath(id));
}

export async function deleteMachineToken(id: string): Promise<void> {
  return api.send(route("DELETE /api/machines/tokens/{id}", { id }));
}

// Un nouveau jeton pour le même identifiant de machine, avec le jeu de son
// nouvel agent.
export async function reenrollMachine(id: string, set: RightsSet): Promise<TokenResponse> {
  return api.send<TokenResponse>(route("POST /api/machines/{id}/actions/reenroll", { id }), { set });
}

// Ce que « Remplacer par cette machine » a lancé : le sujet des étapes de
// chaque service restauré, les services passés sans sauvegarde, et la ligne
// que root colle sur chaque machine qui n'a pas la clé du serveur.
export interface Replacement {
  subjects: Record<string, string>;
  not_restored: string[];
  trust_lines: { machine_id: string; machine_name: string; line: string }[];
}

// Les services de la machine perdue passent sur `by`, dans le même dossier ;
// `name` est le nom de la machine perdue, tapé.
export async function replaceMachine(id: string, by: string, name: string): Promise<Replacement> {
  return api.send<Replacement>(route("POST /api/machines/{id}/actions/replace", { id }), { by, name });
}

// Supprimer la machine : effacée avec son historique, ou, avec keepHistory,
// archivée (l'agent est refusé et s'arrête, rien n'est effacé).
export async function deleteMachine(id: string, keepHistory: boolean): Promise<void> {
  return api.send(route("DELETE /api/machines/{id}", { id }), { keep_history: keepHistory });
}

// Ce que le retrait ferait, lu avant de le confirmer.
export async function fetchMachineDeletePlan(id: string): Promise<DeletionPlan> {
  return api.get<DeletionPlan>(`${machinePath(id)}/delete-plan`);
}

// La machine vérifie ses images à son rythme ; la réponse dit seulement que
// la demande est partie.
export async function checkMachineUpdates(id: string): Promise<void> {
  return api.send(route("POST /api/machines/{id}/actions/check-updates", { id }));
}

// Déclarer le modèle du proxy dans « socle » : rien n'est déployé. Le serveur
// juge les ports, le proxy déjà là et l'environnement ; il refuse sinon.
export async function installProxy(machineID: string, environmentID: string): Promise<void> {
  return api.send(route("POST /api/catalog/install"), { model: "proxy", machine_id: machineID, environment_id: environmentID });
}
