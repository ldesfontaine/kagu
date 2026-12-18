import { useResource, type Resource } from "../hooks/useResource";
import { ApiError, api, segment } from "./client";
import { route, type WriteRoute } from "./routes";
import type { ContainerState } from "./containers";
import type { ActionRun } from "./actions";
import type { RightState } from "./machines";
import type { DeletionPlan } from "./deletion";

// L'annuaire : ce que l'opérateur déclare (services, projets), l'écart avec
// ce que Docker montre, et ce qu'il choisit d'ignorer. Sujet du direct :
// « directory » ; l'écart suit aussi « containers » (topicsOf).

// Les listes sont fermées côté serveur ; le front les traduit par leur mot.
export type Nature = "application" | "infra";
// Ce qu'est le service ; vide dans une requête : Kagu la déduit de l'image.
export type Category = "web" | "sso" | "database" | "security" | "monitoring" | "application" | "files" | "tools";
export type Origin = "compose" | "container" | "binary";
export type Capability = "sso" | "proxy" | "tls" | "backup-target";
type DeclaredBy = "operator";

// Ce que l'opérateur veut des mises à jour d'une unité : les suivre (watch),
// les taire (hold : vérifiées, jamais montrées), ne jamais interroger le
// registre (ignore).
export type UpdatePolicy = "watch" | "hold" | "ignore";

// Un contrôle de santé de forme CMD : le test est la liste des arguments, les
// durées sont en secondes.
interface UnitHealth {
  test: string[];
  interval: number;
  timeout: number;
  retries: number;
  start_period: number;
}

// Un dossier de données : le chemin dans le conteneur, monté depuis data/<dir>.
export interface DataMount {
  name: string;
  path: string;
}

// Le vocabulaire Compose d'une unité gérée : le serveur le juge et le rend, le
// formulaire ne l'édite pas encore et le renvoie tel quel.
export interface UnitComposeFields {
  command: string[];
  entrypoint: string[];
  // 0 : aucune limite.
  memory_limit_mb: number;
  env: Record<string, string>;
  // L'aide de chaque réglage de env qui en a une, tirée des commentaires d'un .env collé.
  env_help: Record<string, string>;
  expose: string[];
  depends_on: string[];
  health: UnitHealth | null;
}

// Une pièce d'un service déclaré. Pour un service Compose, son nom est celui
// du service dans le projet.
export interface ServiceUnit extends UnitComposeFields {
  id: string;
  name: string;
  kind: "container" | "binary";
  image: string;
  version: string;
  digest: string;
  container_name: string;
  systemd_unit: string;
  ports: string[];
  // Les dossiers du conteneur montés depuis data/ au déploiement ; le dir est
  // celui que le serveur a figé, jamais renvoyé par le formulaire.
  data_mounts: (DataMount & { dir: string })[];
  // « watch » pour un binaire : la politique ne vaut que pour un conteneur.
  update_policy: UpdatePolicy;
  // Ce que le relevé des unités systemd dit d'une unité binaire ; nul pour un conteneur.
  observed: ObservedUnit | null;
}

// found : l'unité est sur la machine, avec ses états ; missing : systemd est lu
// et ne la connaît pas ; unknown : la machine n'a rien relevé (états vides).
type Presence = "found" | "missing" | "unknown";

export interface ObservedUnit {
  presence: Presence;
  load: string;
  active: string;
  sub: string;
  reported_at: string | null;
}

// Ce qui vise un service déclaré : tant que cette liste n'est pas vide, il
// ne se supprime pas.
export interface BoundObject {
  id: string;
  name: string;
}

export interface ServiceBindings {
  probes: BoundObject[];
  components: BoundObject[];
}

// Une variable secrète déclarée (D3 §5) : un nom et comment il naît, jamais
// une valeur. Le formulaire la renvoie telle quelle.
export interface SecretVariable {
  name: string;
  required: boolean;
  birth: "typed" | "generated";
  generator?: "password" | "hex" | "base64url";
  length?: number;
  aliases?: string[];
  source?: "operator" | "model";
  help?: string;
}

// L'état d'une variable, que le serveur dit (directory.VariableState) et que
// l'écran traduit par variables.<état>.
type VariableState = "set" | "missing" | "generated_at_deploy" | "undeclared";

export interface ServiceVariable {
  name: string;
  state: VariableState;
  required: boolean;
  birth: SecretVariable["birth"];
}

export interface ServiceVariablesResponse {
  variables: ServiceVariable[];
}

export interface DeclaredService {
  id: string;
  machine_id: string;
  machine_name: string;
  name: string;
  title: string;
  nature: Nature;
  // La correction de l'opérateur, vide si le type se déduit ; category_deduced
  // est ce que l'image en dit, toujours posée ; category_shown, celle que
  // l'écran affiche.
  category: Category | "";
  category_deduced: Category;
  category_shown: Category;
  origin: Origin;
  compose_project: string;
  public_url: string;
  declared_by: DeclaredBy;
  provides: Capability[];
  units: ServiceUnit[];
  // environment_id vide : le service n'est rangé nulle part ; project_id est
  // le projet de son environnement.
  environment_id: string;
  project_id: string;
  variables: SecretVariable[];
  // L'état que sa puce montre (directory.ServiceState) ; vide quand rien ne
  // le dit. L'écran le lit, il ne le recalcule pas.
  state: DeclaredServiceState;
  // La marque de qui a écrit le Compose (directory.MarkOf, G-18) : lancé à
  // la main, Compose à vous, ou rien pour un service que Kagu déploie.
  mark: ServiceMark;
  // Pris en main, pas encore démarré (directory.IsAdopted) : la fiche garde
  // le chemin vers « Prendre en main ».
  adopting: boolean;
  // D'où vient un service installé du catalogue (R-D6-2) ; null pour un
  // service écrit à la main.
  model: { name: string; version: number; digest: string } | null;
  // R-D6-14 (b) : l'application n'est pas née installée, le premier venu peut
  // y créer le compte ; null sinon. L'écran le dit, il ne le déduit pas.
  first_account: { warning: boolean } | null;
  created_at: string;
  updated_at: string;
}

export type ServiceMark = "" | "unmanaged" | "free";

// Les états d'un service (06 §2), les mêmes pour tous les services.
type DeclaredServiceState = "declared" | "running" | "rolled_back" | "failed" | "awaiting_decision" | "stopped" | "removed" | "in_progress" | "";

// La page publique d'un projet, à /statut/<slug>. La langue est résolue par
// le serveur : vide en base, c'est celle de l'interface.
interface ProjectPublication {
  slug: string;
  announcement: string;
  language: string;
  public_url: string;
  published_at: string;
}

// Un état du projet ; le principal est le premier, et le seul d'un projet
// neuf.
export interface Environment {
  id: string;
  name: string;
  main: boolean;
  service_ids: string[];
}

// Un projet regroupe des services par ses environnements ; service_ids les
// réunit. publication nul : il n'a pas de page publique. Le titre de la page
// est le sien.
export interface Project {
  id: string;
  name: string;
  title: string;
  service_ids: string[];
  environments: Environment[];
  publication: ProjectPublication | null;
  created_at: string;
  updated_at: string;
}

// Ce qu'il reste à faire pour une ligne du verdict : la clé du catalogue et
// ses arguments, que le serveur rend ; l'écran écrit la phrase.
export interface AddressTodo {
  key: string;
  args: Record<string, string>;
}

// Une ligne du verdict d'une adresse : un ton (idle : pas essayée), une raison
// d'une liste fermée, et la phrase quand la ligne n'est pas bonne.
export interface AddressLine {
  tone: "ok" | "warn" | "danger" | "idle";
  reason: string;
  todo: AddressTodo | null;
}

// Le dernier relevé d'une adresse, en trois lignes : le nom, le certificat, la
// réponse. received : ce que le service a présenté, un texte de tiers.
export interface AddressVerdict {
  checked_at: string;
  name: AddressLine;
  certificate: AddressLine & { not_after: string | null };
  answer: AddressLine & { code: number | null; received: string };
}

// Une adresse d'un service ; verdict nul : pas encore vérifiée. routed : Kagu
// écrit la route ; checked : il la vérifie seulement.
export interface Address {
  id: string;
  host: string;
  path: string;
  kind: "routed" | "checked";
  // Ce que l'adresse demande devant son service (R-D5-20, R-D5-21) ;
  // basic_user vide : pas de mot de passe. Le mot de passe ne revient jamais.
  sso: boolean;
  noindex: boolean;
  basic_user: string;
  // Ce que l'adresse demande n'est pas encore sur la route en place : la
  // protection se pose au prochain déploiement (R-D5-21).
  protection_pending: boolean;
  // L'état de l'adresse, rendu par le serveur : celui de sa pire ligne ; idle
  // tant qu'elle n'a pas été vérifiée.
  tone: AddressLine["tone"];
  verdict: AddressVerdict | null;
  // La route à coller dans le proxy en place, composée par le serveur ; nulle
  // pour une adresse que Kagu route, et hors de la fiche du service.
  route: AddressRoute | null;
}

// La route d'une adresse vérifiée seulement. reason : « port_unknown » (pas de
// port interne) ou « unsafe » (un nom qu'un fichier de proxy ne porte pas sans
// risque), alors forms est vide. Les notes sont des clés du catalogue.
export interface AddressRoute {
  proxy: "traefik" | "nginx" | "caddy" | "unknown";
  host: string;
  path: string;
  target: string;
  reason: "" | "port_unknown" | "unsafe";
  forms: { form: "file" | "labels" | "server" | "site"; text: string }[];
  notes: { key: string; args: Record<string, string> }[];
}

export interface AddressesResponse {
  addresses: Address[];
}

// La fiche d'un service déclaré dit en plus ce qui le lie et ses adresses.
export interface DeclaredServiceDetail extends DeclaredService {
  links: ServiceBindings;
  addresses: Address[];
  // Ce que la fiche offre devant ses adresses, d'après la machine : le SSO
  // quand elle en a un que le serveur sait écrire, le mot de passe sinon.
  address_protection: ProtectionOffer;
  // L'adresse que le domaine de base de sa machine lui propose ; vide sans.
  proposed_address: string;
  // Ce que « Régler l'adresse héritée » fera de la public_url : la reprendre en
  // adresse (take) ou l'effacer (clear) ; vide quand rien n'est à régler.
  public_url_settlement: PublicURLSettlement;
}

export type PublicURLSettlement = "take" | "clear" | "";

export interface DeclaredServicesResponse {
  services: DeclaredService[];
}

export interface ProjectsResponse {
  projects: Project[];
  // Le nom du principal d'un projet neuf quand rien n'est tapé (R-C1-1).
  main_environment_name: string;
}

// Un projet de la liste Projets ; base : il se range en dernier, sous
// « Socle ». Le serveur juge ce qui s'y montre (« socle » qui ne contient
// que le proxy n'y est pas) : l'écran ne le déduit pas.
export interface ShownProject extends Project {
  base: boolean;
}

// La liste Projets, dans l'ordre où elle se montre ; unfiled : les services
// non rangés, réunis dans une tuile en tête (R-OBJ-3).
export interface ShownProjectsResponse {
  projects: ShownProject[];
  unfiled: number;
}

// Les filtres de la recherche à plat ; un champ vide ne restreint pas.
export interface ServicesFilter {
  machineID: string;
  projectID: string;
  environmentID: string;
  unplaced: boolean;
}

// L'écart entre l'annuaire et ce que les machines montrent. Les états sont
// des faits : le front en fait une pastille et un libellé.
export type GapState = "conform" | "absent" | "diverged" | "unverifiable" | "unobserved";
type GapReason = "image_differs" | "digest_differs" | "tag_latest" | "version_unpinned" | "tag_differs" | "digest_unknown" | "image_unreadable";
type MatchLevel = "label" | "compose" | "name";
// Pourquoi les labels d'un conteneur ne le rattachent à rien ; le serveur
// dit vide quand il n'y a pas de label orphelin.
export type LabelProblem = "invalid" | "incomplete" | "service_unknown" | "unit_unknown" | "unit_binary";
type IgnoreKind = "compose_service" | "compose_project" | "container_name";

interface ContainerVerdict {
  // L'identifiant de la fiche du conteneur, pas celui d'un service déclaré.
  id: string;
  name: string;
  state: ContainerState;
  image: string;
  match_level: MatchLevel | "";
  verdict: GapState;
  reason: GapReason | "";
}

interface UnitGap {
  unit_id: string;
  name: string;
  kind: "container" | "binary";
  state: GapState;
  weak: boolean;
  containers: ContainerVerdict[];
}

export interface ServiceGap {
  service_id: string;
  state: GapState;
  // Faux : la machine du service ne signale plus, l'écart est celui d'avant
  // son silence.
  observed: boolean;
  weak: boolean;
  units: UnitGap[];
}

export interface UndeclaredContainer {
  id: string;
  name: string;
  state: ContainerState;
  image: string;
  compose_service: string;
  label_service: string;
  label_unit: string;
  label_problem: LabelProblem | "";
}

// Ce qui tourne sans être déclaré, regroupé par la clé qu'on peut ignorer.
export interface UndeclaredGroup {
  machine_id: string;
  machine_name: string;
  key_kind: IgnoreKind;
  key_value: string;
  ignored: boolean;
  // Le groupe d'exécution (projet Compose) et le service Compose du groupe ;
  // vides pour un conteneur seul.
  project: string;
  compose_service: string;
  // Au moins un conteneur du groupe n'a pas de label : un groupe d'orphelins
  // se corrige par le label, pas par l'adoption.
  adoptable: boolean;
  containers: UndeclaredContainer[];
}

export interface GapsResponse {
  services: ServiceGap[];
  undeclared: UndeclaredGroup[];
}

// Ce que la fiche d'un conteneur dit de l'annuaire.
export interface ContainerDirectory {
  declared: boolean;
  service_id: string;
  service_name: string;
  unit_id: string;
  unit_name: string;
  match_level: MatchLevel | "";
  weak: boolean;
  key_kind: IgnoreKind;
  key_value: string;
  ignored: boolean;
  // Les labels du conteneur, et pourquoi ils ne le rattachent à rien ;
  // label_machine_name nomme la machine qui déclare le service visé quand
  // c'en est une autre.
  label_service: string;
  label_unit: string;
  label_problem: LabelProblem | "";
  label_machine_name: string;
}

// Le corps de la création comme de l'édition d'un service ; lib/directory
// le construit depuis le formulaire. Une unité y est celle que le serveur
// rend, sans son genre, que le corps ne porte pas.
// files : absente, l'unité garde ses fichiers ; présente, elle les remplace
// tous (directory.KeepingFilesOf).
type ServiceUnitRequest = Omit<ServiceUnit, "kind" | "observed" | "data_mounts"> & { data_mounts: DataMount[]; files?: FileRequest[] };

export interface ServiceRequest {
  machine_id: string;
  name: string;
  title: string;
  nature: Nature;
  category: Category | "";
  origin: Origin;
  compose_project: string;
  // Toujours "" : refusée si elle n'est pas vide ni celle que la base garde (directory.public_url_not_written). L'adresse d'un service est une Adresse (service_addresses).
  public_url: string;
  provides: Capability[];
  units: ServiceUnitRequest[];
  // Vide : rangé nulle part.
  environment_id: string;
  // Une édition les remplace toutes : absentes, aucune. secret_variables,
  // pas variables : aucun verbe ne porte ce champ (R-SEC-4).
  secret_variables?: SecretVariable[];
  // L'environnement d'un projet qui existe, ou un projet neuf et son
  // principal, créés avec le service ; un seul des trois champs de rangement.
  new_environment?: { project_id: string; name: string };
  new_project?: { name: string; environment: string };
  // Présent seulement quand la personne a confirmé que l'image vient d'un
  // registre sur sa machine ou son réseau (directory.registry_local).
  local_registry?: true;
}

// Une unité que la proposition ajoute n'a pas encore de politique.
type ProposedUnit = Omit<ServiceUnitRequest, "update_policy" | "files" | keyof UnitComposeFields> & { update_policy?: UpdatePolicy } & Partial<UnitComposeFields>;

// Ce que « Accepter » écrit et que « Modifier avant d'accepter » pré-remplit :
// le corps de la création, à ses unités et à l'accord du registre local près.
export interface ProposalResponse {
  definition: Omit<ServiceRequest, "units" | "local_registry" | "new_environment" | "new_project" | "secret_variables"> & { units: ProposedUnit[] };
}

// publication nul : le projet n'est pas publié. environment : le nom du
// principal, lu à la création seulement.
export interface ProjectRequest {
  name: string;
  title: string;
  environment: string;
  publication: { slug: string; announcement: string; language: string } | null;
}

// Ce que l'opérateur dit voulu : une clé d'observation, pas un id Docker.
export interface IgnoreKey {
  machine_id: string;
  kind: IgnoreKind;
  value: string;
}

const directoryPath = "/api/directory";
const servicesPath = `${directoryPath}/services`;
const projectsPath = `${directoryPath}/projects`;

function servicePath(id: string): string {
  return `${servicesPath}/${segment(id)}`;
}

function projectPath(id: string): string {
  return `${projectsPath}/${segment(id)}`;
}

// Le filtre passe dans le chemin : changer de machine ou de projet relit
// l'écart, que le serveur calcule pour ce filtre.
export function gapsPath(machineID: string, projectID: string): string {
  const filters: string[] = [];
  if (machineID !== "") {
    filters.push(`machine=${segment(machineID)}`);
  }
  if (projectID !== "") {
    filters.push(`project=${segment(projectID)}`);
  }
  const path = `${directoryPath}/gaps`;
  return filters.length === 0 ? path : `${path}?${filters.join("&")}`;
}

// La clé passe en paramètres de requête : sa valeur est un nom de projet ou
// de conteneur, pas un identifiant, URLSearchParams l'encode.
function unignoreQuery(key: IgnoreKey): URLSearchParams {
  return new URLSearchParams({ machine: key.machine_id, kind: key.kind, value: key.value });
}

// wanted faux : rien à lire (le sélecteur d'un silence, tant qu'un autre genre est choisi).
export function useDeclaredServices(wanted = true): Resource<DeclaredServicesResponse> {
  return useResource<DeclaredServicesResponse>(wanted ? servicesPath : null);
}

// Les services que la recherche garde : le serveur filtre par machine,
// projet, environnement, et sur les non rangés.
export function useFilteredServices(filter: ServicesFilter): Resource<DeclaredServicesResponse> {
  const query = new URLSearchParams();
  if (filter.machineID !== "") {
    query.set("machine", filter.machineID);
  }
  if (filter.projectID !== "") {
    query.set("project", filter.projectID);
  }
  if (filter.environmentID !== "") {
    query.set("environment", filter.environmentID);
  }
  if (filter.unplaced) {
    query.set("unplaced", "1");
  }
  const search = query.toString();
  return useResource<DeclaredServicesResponse>(search === "" ? servicesPath : `${servicesPath}?${search}`);
}

// Les services qu'un projet regroupe ; projectID nul : rien à lire.
export function useProjectServices(projectID: string | null): Resource<DeclaredServicesResponse> {
  return useResource<DeclaredServicesResponse>(projectID === null ? null : () => `${servicesPath}?project=${segment(projectID)}`);
}

// id nul : rien à lire (un formulaire de création).
export function useDeclaredService(id: string | null): Resource<DeclaredServiceDetail> {
  return useResource<DeclaredServiceDetail>(id === null ? null : () => servicePath(id));
}

// wanted faux : rien à lire (la recherche vide).
export function useProjects(wanted = true): Resource<ProjectsResponse> {
  return useResource<ProjectsResponse>(wanted ? projectsPath : null);
}

// La liste Projets ; wanted faux : rien à lire (la recherche vide).
export function useShownProjects(wanted = true): Resource<ShownProjectsResponse> {
  return useResource<ShownProjectsResponse>(wanted ? "/api/projects" : null);
}

// id nul : rien à lire (un formulaire de création).
export function useProject(id: string | null): Resource<Project> {
  return useResource<Project>(id === null ? null : () => projectPath(id));
}

// Ce qu'un service en déclaration recevrait comme adresse : la machine, son
// rangement (vides : non rangé) et son nom.
export interface AddressProposalFor {
  machineID: string;
  projectID: string;
  environmentID: string;
  name: string;
}

// host vide : la machine n'a pas de domaine de base.
export interface AddressProposal {
  host: string;
}

// L'adresse que le serveur propose (R-D5-6) ; l'écran ne la compose pas.
// wanted nul : rien à lire.
export function useAddressProposal(wanted: AddressProposalFor | null): Resource<AddressProposal> {
  const query = wanted === null ? null : new URLSearchParams({ machine_id: wanted.machineID, project_id: wanted.projectID, environment_id: wanted.environmentID, name: wanted.name });
  return useResource<AddressProposal>(query === null ? null : `${directoryPath}/address-proposal?${query.toString()}`);
}

// D'où part une proposition : un conteneur que la machine montre, ou une unité
// systemd qu'elle a relevée.
export type ProposalSource = { container: string } | { machine: string; unit: string };

function proposalPath(source: ProposalSource): string {
  if ("container" in source) {
    return `${directoryPath}/proposal?container=${segment(source.container)}`;
  }
  // Le nom d'une unité n'est pas un identifiant (il porte un point) : il
  // s'échappe comme un texte, la machine, elle, reste un identifiant.
  return `${directoryPath}/proposal?machine=${segment(source.machine)}&unit=${encodeURIComponent(source.unit)}`;
}

// Ce que le serveur propose pour cette source ; source nulle : rien à lire.
export function useProposal(source: ProposalSource | null): Resource<ProposalResponse> {
  const path = source === null ? null : proposalPath(source);
  return useResource<ProposalResponse>(path === null ? null : () => path);
}

// La proposition du moment, relue à l'instant d'accepter : si le conteneur est
// ignoré ou déclaré depuis, le serveur la refuse (409) et rien n'est écrit.
export async function fetchProposal(containerID: string): Promise<ProposalResponse> {
  return api.get<ProposalResponse>(proposalPath({ container: containerID }));
}

// L'écart pour une machine et un projet, vides pour tous ; filtre nul :
// rien à lire (la machine du service n'est pas encore connue).
interface GapsFilter {
  machineID: string;
  projectID: string;
}

export function useGaps(filter: GapsFilter | null): Resource<GapsResponse> {
  return useResource<GapsResponse>(filter === null ? null : () => gapsPath(filter.machineID, filter.projectID));
}

// Sans id, une création ; avec, le remplacement de ce service.
export async function saveDeclaredService(id: string | undefined, body: ServiceRequest): Promise<DeclaredService> {
  return id === undefined
    ? api.send<DeclaredService>(route("POST /api/directory/services"), body)
    : api.send<DeclaredService>(route("PUT /api/directory/services/{id}", { id }), body);
}

// Les projets restent, seul le lien s'efface. Un service lié est refusé
// en 409, avec le plan qui dit ce qui le lie. Ses conteneurs qui tournent
// redeviennent une proposition ; avec ignore, ils sont dits voulus du même
// geste.
export async function deleteDeclaredService(id: string, ignore = false): Promise<void> {
  const query = ignore ? new URLSearchParams({ ignore: "true" }) : undefined;
  return api.send(route("DELETE /api/directory/services/{id}", { id }, query));
}

export async function fetchDeclaredServiceDeletePlan(id: string): Promise<DeletionPlan> {
  return api.get<DeletionPlan>(`${servicePath(id)}/delete-plan`);
}

// Sans id, une création ; avec, le remplacement de ce projet.
export async function saveProject(id: string | undefined, body: ProjectRequest): Promise<Project> {
  return id === undefined ? api.send<Project>(route("POST /api/directory/projects"), body) : api.send<Project>(route("PUT /api/directory/projects/{id}", { id }), body);
}

// Les services du projet gardent leur déclaration.
export async function deleteProject(id: string): Promise<void> {
  return api.send(route("DELETE /api/directory/projects/{id}", { id }));
}

export async function fetchProjectDeletePlan(id: string): Promise<DeletionPlan> {
  return api.get<DeletionPlan>(`${projectPath(id)}/delete-plan`);
}

// Un environnement vide ; le principal naît avec le projet.
export async function createEnvironment(projectID: string, name: string): Promise<Environment> {
  return api.send<Environment>(route("POST /api/directory/projects/{id}/environments", { id: projectID }), { name });
}

// Ses déclarations partent avec lui, tant qu'aucun de ses services n'a
// quitté « declared » ; le serveur refuse le principal.
export async function deleteEnvironment(id: string): Promise<void> {
  return api.send(route("DELETE /api/environments/{id}", { id }));
}

export async function fetchEnvironmentDeletePlan(id: string): Promise<DeletionPlan> {
  return api.get<DeletionPlan>(`/api/environments/${segment(id)}/delete-plan`);
}

// Ce que copier un environnement ferait (C2), lu avant d'écrire. Chaque
// service copié : son dossier, ses adresses, ce que la copie laisse (ports en
// conflit, variables à saisir, sondes) ; jamais une valeur. conflicts : ce qui
// est déjà pris, la copie ne s'écrit pas.
export interface PlannedCopy {
  source_id: string;
  name: string;
  machine_id: string;
  machine_name: string;
  folder: string;
  compose_project: string;
  addresses: string[];
  dropped_ports: number[];
  port_only: number[];
  variables: string[];
  paused_probes: string[];
  skipped_probes: string[];
  passwords_not_copied: string[];
}

export interface CopyMachineNote {
  machine_id: string;
  machine_name: string;
  kind: "no_base_domain" | "no_proxy";
}

export interface CopyConflict {
  kind: "name" | "folder" | "compose_project" | "address";
  subject: string;
}

export interface CopyPlan {
  environment_id: string;
  source_name: string;
  project_id: string;
  project_name: string;
  name: string;
  // Vide : chaque service garde la machine de sa source.
  machine_id: string;
  services: PlannedCopy[];
  recreate: string[];
  copied_once: string[];
  machines: CopyMachineNote[];
  conflicts: CopyConflict[];
  applicable: boolean;
  // L'empreinte que la copie renvoie : elle refuse un plan que la source a
  // périmé.
  hash: string;
}

export interface CopyRequest {
  name: string;
  machine_id: string;
  plan_hash: string;
}

export type CopiedEnvironment = Environment & { plan: CopyPlan };

export async function fetchCopyPlan(environmentID: string, name: string, machineID: string): Promise<CopyPlan> {
  const query = new URLSearchParams({ name, machine_id: machineID });
  return api.get<CopyPlan>(`/api/environments/${segment(environmentID)}/copy-plan?${query}`);
}

// Déclare, ne déploie rien. Un plan périmé ou retenu est refusé (409) avec le
// plan d'aujourd'hui : voir copyPlanOfRefusal.
export async function copyEnvironment(environmentID: string, request: CopyRequest): Promise<CopiedEnvironment> {
  return api.send<CopiedEnvironment>(route("POST /api/environments/{id}/actions/copy", { id: environmentID }), request);
}

// Le plan que porte le refus d'une copie (409), sinon null.
export function copyPlanOfRefusal(error: unknown): CopyPlan | null {
  if (!(error instanceof ApiError) || error.status !== 409 || typeof error.payload !== "object" || error.payload === null || !("plan" in error.payload)) {
    return null;
  }
  return error.payload.plan as CopyPlan;
}

// Où ranger un service : un environnement qui existe (vide : nulle part), ou
// un projet à créer avec son principal.
export type MoveDestination = { environment_id: string } | { project_name: string };

// Rien ne bouge sur la machine : seul le rangement change. Son choix d'après
// la migration, s'il en avait un, est fait.
export async function moveService(id: string, to: MoveDestination): Promise<DeclaredService> {
  return api.send<DeclaredService>(route("POST /api/directory/services/{id}/actions/move", { id }), to);
}

// « Prendre en main » (D1 §3) : ce que le serveur a lu et prérempli. Les
// refus viennent clé par clé, subject est le chemin relevé sur la machine ;
// les commandes restent vides tant que le service n'est pas pris en main.
export interface Adoption {
  service_id: string;
  adopted: boolean;
  compose_dir: string;
  units: AdoptedUnit[];
  mounts: AdoptedMount[];
  refusals: AdoptRefusal[];
  env_names: string[];
  env_names_read: boolean;
  commands: AdoptionCommands;
}

interface AdoptedUnit {
  name: string;
  image: string;
  version: string;
  ports: string[];
}

// Un montage repris : sa source sur la machine, son chemin dans le conteneur,
// sa place sous data/<dir> ; volume : un volume nommé, sinon un dossier.
interface AdoptedMount {
  unit: string;
  name: string;
  path: string;
  dir: string;
  source: string;
  volume: boolean;
}

interface AdoptRefusal {
  key: string;
  subject: string;
}

interface AdoptionCommands {
  stop: string;
  copies: string[];
  env: string;
}

interface Adopted {
  service: DeclaredService;
  run: ActionRun;
}

// Une écriture, jamais une lecture : l'agent lit les noms du .env à cette
// ouverture. La requête attend l'agent.
export async function proposeAdoption(id: string): Promise<Adoption> {
  return api.send<Adoption>(route("POST /api/directory/services/{id}/actions/propose-adoption", { id }), {});
}

// « Confirmer » : ranger (le même corps que « Ranger »), prendre en main et
// préparer le dossier ; l'ancien tourne toujours.
export async function adoptService(id: string, to: MoveDestination): Promise<Adopted> {
  return api.send<Adopted>(route("POST /api/directory/services/{id}/actions/adopt", { id }), to);
}

// « Rendre la main » : refusé dès que le service a démarré dans son dossier.
export async function unadoptService(id: string): Promise<DeclaredService> {
  return api.send<DeclaredService>(route("POST /api/directory/services/{id}/actions/unadopt", { id }), {});
}

// « Vérifier » : le serveur refait le verdict de chaque adresse du service et le
// rend. Une lecture : rien n'est écrit sur une machine.
export async function checkAddresses(id: string): Promise<AddressesResponse> {
  return api.send<AddressesResponse>(route("POST /api/directory/services/{id}/addresses/actions/check", { id }));
}

// Ce que l'opérateur donne pour une adresse : un nom et, s'il le faut, un
// chemin ; le serveur juge l'un et l'autre (address.host_reserved,
// address.host_taken).
export interface AddressRequest {
  host: string;
  path: string;
}

// L'identifiant de l'adresse écrite : celui que son retrait vise.
export interface AddressCreated {
  id: string;
}

export async function addAddress(serviceID: string, body: AddressRequest): Promise<AddressCreated> {
  return api.send<AddressCreated>(route("POST /api/directory/services/{id}/addresses", { id: serviceID }), body);
}

// Le geste de la personne connectée seule (service.public_url.settle) : le
// serveur dit s'il a repris la public_url en adresse ou l'a effacée.
export async function settlePublicURL(serviceID: string): Promise<{ outcome: "take" | "clear" }> {
  return api.send(route("POST /api/directory/services/{id}/actions/settle-public-url", { id: serviceID }));
}

export async function removeAddress(serviceID: string, addressID: string): Promise<void> {
  return api.send(route("DELETE /api/directory/services/{id}/addresses/{address}", { id: serviceID, address: addressID }));
}

export interface ProtectionOffer {
  sso: boolean;
  password: boolean;
}

// « Ne pas indexer » (service.address.update) : la base seule ; la route suit
// au prochain déploiement.
export async function setAddressNoIndex(serviceID: string, addressID: string, noindex: boolean): Promise<void> {
  return api.send(route("PUT /api/directory/services/{id}/addresses/{address}", { id: serviceID, address: addressID }), { noindex });
}

// Le SSO ou le mot de passe devant une adresse (service.address.protect,
// niveau 3). Le mot de passe part vers la machine dans le secret d'un
// redéploiement : run est cet ordre, nul quand rien n'est parti.
export interface AddressProtection {
  sso: boolean;
  basic_user: string;
  password: string;
}

export async function protectAddress(serviceID: string, addressID: string, body: AddressProtection): Promise<{ run: ActionRun | null }> {
  return api.send(route("PUT /api/directory/services/{id}/addresses/{address}/protection", { id: serviceID, address: addressID }), body);
}

// Un projet où ranger un service qui en avait plusieurs, et son principal ;
// environment_id vide : le projet n'existe pas, le choisir le crée.
export interface PlacementOption {
  project_name: string;
  environment_id: string;
}

// Un service qui était dans plusieurs projets avant les environnements : ses
// anciens projets, le projet proposé (le premier des options), s'il y est déjà
// rangé (applied), et son nom d'avant s'il est entré sous « <nom>-2 ».
export interface PlacementChoice {
  service_id: string;
  service_name: string;
  machine_name: string;
  former_name: string;
  former_projects: string[];
  proposed_project: string;
  applied: boolean;
  options: PlacementOption[];
}

export interface PlacementChoicesResponse {
  choices: PlacementChoice[];
}

export function usePlacementChoices(): Resource<PlacementChoicesResponse> {
  return useResource<PlacementChoicesResponse>(`${directoryPath}/placement-choices`);
}

// Le port à publier que le serveur propose sur une machine : le premier libre
// à partir de 8081 (0 : aucun). via_proxy : un proxy la sert, le port ne se dit pas.
export interface ProposedPort {
  host_port: number;
  via_proxy: boolean;
}

// machineID vide : rien à lire (la machine n'est pas encore connue).
export function useProposedPort(machineID: string): Resource<ProposedPort> {
  return useResource<ProposedPort>(machineID === "" ? null : `${directoryPath}/proposed-port?machine=${encodeURIComponent(machineID)}`);
}

// Ce que l'opérateur lit avant de déployer : où le service ira, ce qu'il y
// aura, et où il en est.
export interface DeployPlan {
  service_id: string;
  machine_id: string;
  machine_name: string;
  // Vide tant que l'agent n'a pas dit sa racine.
  root_dir: string;
  path: string;
  // Le dossier est écrit sur la machine : le geste est « redéployer ».
  deployed: boolean;
  right: RightState;
  // La raison de « unavailable » ; absente sinon.
  right_reason?: string;
  compose: string;
  // Les unités dont un dossier de données est monté.
  data_dirs: string[];
  // Les autres services déclarés qui partagent le projet Compose : tant qu'il
  // y en a, le serveur refuse de déployer (le fichier écrit les retirerait).
  shared_with: string[];
  // Les variables saisies, obligatoires, que la machine n'a pas : le serveur
  // refuserait le déploiement sans leur valeur.
  missing_variables: string[];
  // L'état du service tel que le serveur le rend : « in_progress » quand un
  // geste tient son verrou (le serveur refuserait un second) ; vide quand
  // rien ne dit l'état.
  state: DeclaredServiceState;
  // Un geste tient le verrou du service, même quand sa machine ne signale plus
  // et que state se tait : « Redéployer » et « Passer à » grisent d'après lui.
  service_busy: boolean;
  // Le dernier ordre du service : déployer, redéployer ou un geste ; une
  // purge en échec y dit sa raison.
  last_run: ActionRun | null;
  // L'agent sait revenir seul à la version d'avant ; faux, le serveur refuse
  // la montée de version (deploy.rollback_unavailable).
  rollback_capable: boolean;
  // La version active du service et la dernière, quel que soit son état ;
  // null : aucune (R-D2-8, lues dans les versions, jamais dans les runs).
  active_release: ServiceRelease | null;
  latest_release: ServiceRelease | null;
  // La montée de version que porte la dernière ; null : elle n'en est pas une.
  latest_change: VersionChange | null;
  // Le nom de la prochaine version quand l'opérateur n'en donne pas :
  // l'étiquette de l'unité principale, choisie par le serveur.
  default_label: string;
  // Les gestes que la vie du service permet (deploy.Plan.Gestures) : la
  // carte montre leurs boutons, sans juger la vie elle-même.
  gestures: ServiceGesture[];
  // La sauvegarde d'avant (R-SAUV-7), jugée par le serveur : « backup », elle
  // part d'abord ; « no_destination », l'écran prévient ; vide : rien.
  backup_before: "" | "backup" | "no_destination";
  // La dernière sauvegarde d'avant, ratée, quand rien n'est parti depuis :
  // l'écran dit sa raison et offre « Déployer sans sauvegarde ».
  backup_before_failed: ActionRun | null;
}

export type ServiceGesture = "stop" | "start" | "remove" | "purge";

// Une montée de version : l'unité, de quelle version à quelle autre
// (deploy.VersionChangeOf).
export interface VersionChange {
  unit_name: string;
  from_version: string;
  to_version: string;
}

// Les états d'une version (R-D2-9) : la liste de deploy.ReleaseStates.
export type ReleaseState = "pending" | "active" | "superseded" | "failed" | "awaiting_decision" | "refused";

// Une version : une tentative de déploiement envoyée (D2). number est le rang,
// qui vise la version dans l'API ; il ne s'affiche jamais (R-D2-12). label est
// le nom gardé ; shown_label celui que l'écran montre, tel que le serveur le
// rend (« 5.96 · réglages du 12 nov. »).
export interface ServiceRelease {
  number: number;
  label: string;
  shown_label: string;
  state: ReleaseState;
  // L'empreinte tirée de l'image de chaque unité ; null si l'ordre n'en a
  // rapporté aucune.
  image_digests: Record<string, string> | null;
  judged_by: string;
  reason: string;
  // null une fois le run purgé.
  run_id: string | null;
  actor_kind: string;
  actor_name: string;
  compose_sha256: string;
  // La déclaration figée à l'envoi, sous la forme du corps de l'API.
  snapshot: Record<string, unknown>;
  requested_at: string;
  settled_at: string | null;
  // Le rang de la version reprise ; null si ce n'est pas un retour.
  reverts_number: number | null;
  // L'ordre a lancé des commandes d'avant (R-D2-5).
  pre_deploy_ran: boolean;
  // On peut y revenir : le serveur le juge (R-D2-9). Quand la dernière
  // version attend une décision, l'active l'est aussi.
  revertible: boolean;
  // La clé du refus du retour (deploy.release_unpinned…), vide si revertible.
  revert_refusal: string;
  // La clé du refus qui grise « Revenir aussi aux données d'avant », vide si ce
  // choix est ouvert (ou si la version n'offre pas « Revenir »).
  revert_data_refusal: string;
}

// La bande d'un déploiement raté, jugée par le serveur (R-D2-11).
export type FailureBandKind = "rolled_back" | "first_failed" | "failed";

// Les versions, la plus récente d'abord, les champs de la déclaration qui
// attendent le prochain déploiement, et la bande d'un déploiement raté (null
// sans bande ; elle parle de la première version) : le serveur juge, l'écran
// lit.
export interface ServiceReleasesResponse {
  releases: ServiceRelease[];
  pending_changes: string[];
  failure_band: FailureBandKind | null;
  agents: ServiceAgents | null;
}

// Les jetons d'agent IA qui couvrent le service, comptés par le serveur avec la
// garde des verbes (portée, échéance, révocation) : l'écran lit le nombre.
// at_the_door : le service tient la porte, aucun jeton ne le couvre. reference :
// ce que « Copier la référence » copie, « nom (identifiant) » ou l'identifiant
// seul. null pour un jeton, qui ne voit pas les autres jetons.
export interface ServiceAgents {
  tokens: number;
  at_the_door: boolean;
  reference: string;
}

// id nul : rien à lire.
export function useServiceReleases(id: string | null): Resource<ServiceReleasesResponse> {
  return useResource<ServiceReleasesResponse>(id === null ? null : () => `${servicePath(id)}/releases`);
}

// Un fichier de configuration déclaré (D4), tel que la déclaration le garde :
// jamais le fichier rempli, qui n'existe que sur la machine. mount : où le
// conteneur le voit ; sha256 : l'empreinte que l'enregistrement rend pour
// prouver ce qu'il a lu ; pending : enregistré, pas encore déployé.
export interface ServiceFile {
  unit: string;
  name: string;
  path: string;
  mount: string;
  size: number;
  sha256: string;
  refs: string[];
  content: string;
  pending: boolean;
}

export interface ServiceFilesResponse {
  files: ServiceFile[];
}

// Un fichier tel qu'une modification l'envoie ; read_sha256 : l'empreinte du
// contenu que l'éditeur a lu, vide pour un fichier qu'il n'a pas lu. Une
// modification partie d'une autre empreinte est refusée (directory.file_changed).
export interface FileRequest {
  name: string;
  path: string;
  content: string;
  read_sha256?: string;
}

// Les fichiers déclarés d'un service : la déclaration les change, un ordre
// dit lesquels sont déployés (topicsOf).
export function useServiceFiles(id: string | null): Resource<ServiceFilesResponse> {
  return useResource<ServiceFilesResponse>(id === null ? null : () => `${servicePath(id)}/files`);
}

// Les variables d'un service et leur état : le rapport d'un déploiement dit
// lesquelles sont posées (topicsOf).
export function useServiceVariables(id: string | null): Resource<ServiceVariablesResponse> {
  return useResource<ServiceVariablesResponse>(id === null ? null : () => `${servicePath(id)}/variables`);
}

// id nul : rien à lire. Le plan suit l'annuaire, les ordres et les machines
// (topicsOf).
export function useDeployPlan(id: string | null): Resource<DeployPlan> {
  return useResource<DeployPlan>(id === null ? null : () => `${servicePath(id)}/deploy-plan`);
}

// Ce que la dernière version du modèle d'un service changerait : les images
// qu'on déploie, les unités sautées (hors « watch »), et le reste en YAML, à
// reporter à la main. available faux : rien à montrer.
export interface ModelUpdate {
  available: boolean;
  model?: string;
  from?: number;
  to?: number;
  images: { unit: string; from_version: string; to_version: string }[];
  skipped: string[];
  before: string;
  after: string;
}

// La réponse de l'application : l'ordre des images, les unités sautées, et
// si un reste attend.
export interface ModelUpdateApplied {
  run: ActionRun;
  skipped: string[];
  rest: boolean;
}

// id nul : rien à lire.
export function useModelUpdate(id: string | null): Resource<ModelUpdate> {
  return useResource<ModelUpdate>(id === null ? null : () => `${servicePath(id)}/model-update`);
}

// Déploie les images de la version du modèle que la personne a vue, rien d'autre.
export async function updateModel(id: string, version: number): Promise<ModelUpdateApplied> {
  return api.send<ModelUpdateApplied>(route("POST /api/directory/services/{id}/actions/update-model", { id }), { version });
}

// Un geste sur un service déployé : la réponse est l'ordre, la vie suit le
// rapport de l'agent par le direct. Purger efface la déclaration au rapport.
export async function sendServiceGesture(id: string, gesture: ServiceGesture): Promise<ActionRun> {
  return api.send<ActionRun>(gestureRoutes[gesture](id), {});
}

const gestureRoutes = {
  stop: (id: string) => route("POST /api/directory/services/{id}/actions/stop", { id }),
  start: (id: string) => route("POST /api/directory/services/{id}/actions/start", { id }),
  remove: (id: string) => route("POST /api/directory/services/{id}/actions/remove", { id }),
  purge: (id: string) => route("POST /api/directory/services/{id}/actions/purge", { id }),
} satisfies Record<ServiceGesture, (id: string) => WriteRoute>;

// Les valeurs saisies partent dans ce corps et nulle part ailleurs (nom →
// valeur) ; null : aucune, l'.env de la machine reste. label est le nom de la
// version ; vide, le serveur prend celui de l'outil. L'ordre rendu avance
// ensuite par le direct ; quand la sauvegarde d'avant part d'abord, c'est
// elle. withoutBackup : « Déployer sans sauvegarde ».
export async function deployService(id: string, redeploy: boolean, variables: Record<string, string> | null, label: string, withoutBackup = false): Promise<ActionRun> {
  return api.send<ActionRun>(
    redeploy ? route("POST /api/directory/services/{id}/actions/redeploy", { id }) : route("POST /api/directory/services/{id}/actions/deploy", { id }),
    { variables, label, without_backup: withoutBackup },
  );
}

// Revient à la version de ce rang : la déclaration reprend son instantané,
// l'ordre part. Seul le rang vise une version, jamais son nom ; ni .env ni
// données dans le corps (R-D2-3).
export async function revertService(id: string, number: number): Promise<ActionRun> {
  return api.send<ActionRun>(route("POST /api/directory/services/{id}/actions/revert", { id }), { number });
}

// Un retour aux données d'avant est une restauration en place de cette
// sauvegarde, suivie de la version : ses étapes se lisent comme les siennes
// (restorationPath).
export interface RevertStarted {
  machine_id: string;
  backup_id: string;
  subject: string;
}

// Revient à la version de ce rang et aux données d'avant son remplacement
// (R-VIE-10, niveau 3) : le nom du service, retapé, accompagne la demande.
export async function revertServiceWithData(id: string, number: number, name: string): Promise<RevertStarted> {
  return api.send<RevertStarted>(route("POST /api/directory/services/{id}/actions/revert-with-data", { id }), { number, name });
}

// Garde la version qui attend une décision (R-VIE-4) : elle devient
// l'active, rien ne part vers la machine. Un jeton dépose une demande.
export async function keepService(id: string): Promise<ServiceReleasesResponse> {
  return api.send<ServiceReleasesResponse>(route("POST /api/directory/services/{id}/actions/keep", { id }), {});
}

// Renomme une version, visée par son rang : deux versions peuvent porter le
// même nom.
export async function renameRelease(id: string, number: number, label: string): Promise<ServiceRelease> {
  return api.send<ServiceRelease>(route("PUT /api/directory/services/{id}/releases/{number}/label", { id, number: String(number) }), { label });
}

// Change la version déclarée de l'unité, puis redéploie son service : un
// geste. La version est celle que l'agent propose, rien d'autre.
export async function upgradeUnit(unitID: string, version: string): Promise<ActionRun> {
  return api.send<ActionRun>(route("POST /api/directory/units/{id}/actions/upgrade", { id: unitID }), { version });
}

export async function ignoreObservation(key: IgnoreKey): Promise<void> {
  return api.send(route("POST /api/directory/ignored"), key);
}

export async function unignoreObservation(key: IgnoreKey): Promise<void> {
  return api.send(route("DELETE /api/directory/ignored", unignoreQuery(key)));
}

// La politique vit sur l'unité de l'annuaire, pas sur le conteneur : elle
// survit à sa recréation.
export async function saveUpdatePolicy(unitID: string, policy: UpdatePolicy): Promise<void> {
  return api.send(route("PUT /api/directory/units/{id}/update-policy", { id: unitID }), { policy });
}
