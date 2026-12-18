import { useResource, type Resource } from "../hooks/useResource";
import { api, segment, type RefusalFix } from "./client";
import type { Category } from "./directory";
import { bytesToBase64 } from "../lib/base64";
import { route } from "./routes";

// Le catalogue (06 §4.7) : le serveur dit les modèles, le filtre, et pour une
// fiche ce que le modèle ajouterait à une machine. L'écran affiche ce qu'il
// reçoit : le niveau de la mémoire, le blocage du disque, le port proposé et
// l'état de la sauvegarde viennent de l'API (R-D6-9).

// D'où vient un modèle : la livraison signée d'une version, ou un import.
type ModelSource = "release" | "import";

export interface CatalogModel {
  name: string;
  version: number;
  title: string;
  summary: string;
  category: Category;
  nature: string;
  source: ModelSource;
  // L'adresse de l'icône sur l'interface (R-D6-15), vide sans icône : la tuile
  // garde l'initiale.
  icon: string;
}

export interface CatalogList {
  // Les choix du filtre, dans l'ordre où ils s'affichent.
  categories: Category[];
  models: CatalogModel[];
}

// Où en est une ressource demandée par rapport à ce que la machine a.
export type AddsLevel = "none" | "fits" | "tight" | "over" | "unknown";

interface AddedUnit {
  name: string;
  image: string;
  version: string;
}

interface AddedMemory {
  needed: number;
  // Absent quand la machine ne mesure plus.
  lowest_free: number | null;
  level: AddsLevel;
}

interface AddedDisk {
  needed: number;
  free: number | null;
  // Seul le disque bloque ; reason est la raison de l'agent.
  blocked: boolean;
  reason: string;
}

interface AddedPort {
  published: number;
  target: number;
}

// url : l'adresse proposée ; port : sans proxy ; none : un proxy sert la
// machine mais elle n'a pas de domaine de base.
type AddressKind = "url" | "port" | "none";

interface AddedAddress {
  kind: AddressKind;
  url: string;
  port: number;
}

type BackupState = "none" | "planned";

// memory, disk et address ne sont là qu'avec une machine.
export interface ModelAdds {
  units: AddedUnit[];
  memory?: AddedMemory;
  disk?: AddedDisk;
  folders: string[];
  ports: AddedPort[];
  address?: AddedAddress;
  backup: { state: BackupState };
  // Tirées et à saisir : vides tant que le modèle n'a pas de `variables:`.
  variables: { drawn: string[]; asked: string[] };
  // La clé du refus du plan d'apply, vide sinon.
  refusal: string;
}

export interface CatalogModelSheet extends CatalogModel {
  adds: ModelAdds;
}

const catalogPath = "/api/catalog";

export function useCatalog(): Resource<CatalogList> {
  return useResource<CatalogList>(catalogPath);
}

// La fiche d'un modèle, pour une machine ou pour aucune.
export function useCatalogModel(name: string, machineID: string): Resource<CatalogModelSheet> {
  return useResource<CatalogModelSheet>(() => {
    const path = `${catalogPath}/${segment(name)}`;
    return machineID === "" ? path : `${path}?machine=${segment(machineID)}`;
  });
}

// Le dépôt d'une archive de modèles (D6, R-D6-4) : un geste de niveau 3. Sans
// empreinte, la réponse dit ce que l'import ferait et n'écrit rien ; avec
// l'empreinte de l'archive vue, les modèles entrent, marqués « importé ».

type ImportOutcome = "added" | "unchanged";

export interface ImportedModel {
  name: string;
  version: number;
  // Un texte de tiers : il s'affiche en texte brut, jamais comme du HTML.
  title: string;
  outcome: ImportOutcome;
}

// Un modèle refusé : son dossier, la ligne de son model.yml que le refus cite
// (0 si aucune), et la clé du refus (catalog.* ou manifest.*).
export interface ImportRefusal {
  model: string;
  line: number;
  key: string;
}

export interface CatalogImport {
  // L'empreinte de l'archive, que la confirmation renvoie.
  hash: string;
  imported: boolean;
  models: ImportedModel[];
  refusals: ImportRefusal[];
}

async function send(archive: File, confirmHash: string): Promise<CatalogImport> {
  const bytes = new Uint8Array(await archive.arrayBuffer());
  return api.send<CatalogImport>(route("POST /api/catalog/import"), { archive: bytesToBase64(bytes), confirm_hash: confirmHash });
}

export function previewCatalogImport(archive: File): Promise<CatalogImport> {
  return send(archive, "");
}

export function importCatalog(archive: File, confirmHash: string): Promise<CatalogImport> {
  return send(archive, confirmHash);
}

// L'assistant d'un modèle (D6 §5, R-D6-6) : quatre champs préremplis par le
// serveur, et sous « Plus de réglages » le nom du service et la machine. Le
// serveur dit tout (le projet, « production », l'adresse, « Ne pas indexer »,
// le nom pris en -2, les machines grisées) ; l'écran l'affiche.

// Un champ à choix : sa valeur préremplie, si elle existe déjà, ce qu'on peut
// choisir ; fixed : le modèle est rangé d'office, le champ n'est pas offert.
export interface AssistantField {
  value: string;
  exists: boolean;
  choices: string[];
  fixed: boolean;
}

export interface AssistantTyped {
  name: string;
  required: boolean;
  open: boolean;
}

// Une machine où le modèle peut se déclarer ; usable faux : grisée, avec la
// clé de sa raison et, pour un droit absent, de quoi le lever.
export interface AssistantMachine {
  id: string;
  name: string;
  usable: boolean;
  reason: string;
  fix: RefusalFix | null;
}

export interface Assistant {
  model_digest: string;
  project: AssistantField;
  environment: AssistantField;
  address: { value: string; no_index: boolean; required: boolean };
  secrets: { drawn: string[]; typed: AssistantTyped[] };
  more: { service_name: string; choose_machine: boolean; machine: string; machines: AssistantMachine[] };
  folder: string;
}

// Ce que la personne a changé des champs préremplis : null, elle n'y a pas
// touché, le serveur garde la main.
export interface AssistantQuery {
  machine: string;
  project: string | null;
  environment: string | null;
}

export function useAssistant(name: string, query: AssistantQuery): Resource<Assistant> {
  return useResource<Assistant>(() => {
    const params = new URLSearchParams();
    if (query.machine !== "") {
      params.set("machine", query.machine);
    }
    if (query.project !== null) {
      params.set("project", query.project);
    }
    if (query.environment !== null) {
      params.set("environment", query.environment);
    }
    const text = params.toString();
    return `${catalogPath}/${segment(name)}/assistant${text === "" ? "" : `?${text}`}`;
  });
}

// Ce que l'installation envoie : les noms que la personne a tapés ou laissés
// (un champ vide : « sans y toucher »), et les secrets qu'elle saisit.
export interface InstallRequest {
  model: string;
  model_digest: string;
  machine_id: string;
  project: string;
  environment: string;
  address: string;
  name: string;
  secrets: Record<string, string>;
}

// Ce que l'installation a écrit : l'écran de fin ne recalcule rien.
export interface Installed {
  service: { id: string; name: string };
  project: { id: string; name: string; created: boolean };
  environment: { id: string; name: string; main: boolean; created: boolean };
  folder: string;
  address: string;
  no_index: boolean;
}

export function installModel(request: InstallRequest): Promise<Installed> {
  return api.send<Installed>(route("POST /api/catalog/install"), request);
}
