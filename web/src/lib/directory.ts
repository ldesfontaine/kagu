import type { Capability, Category, DataMount, DeclaredService, FileRequest, Nature, Origin, Project, ProposalResponse, SecretVariable, ServiceBindings, ServiceRequest, ServiceUnit, UnitComposeFields, UpdatePolicy } from "../api/directory";
import type { ApiError } from "../api/client";
import type { Translate } from "../i18n/context";

// Les listes fermées du serveur, dans l'ordre des formulaires. Un test Go
// vérifie que chaque valeur a son libellé dans les deux langues.
export const natures: readonly Nature[] = ["application", "infra"];
// Dans l'ordre du menu : « Application » ne vient qu'en dernier, quand rien ne dit mieux.
export const categories: readonly Category[] = ["web", "sso", "database", "security", "monitoring", "application", "files", "tools"];
export const origins: readonly Origin[] = ["compose", "container", "binary"];
export const capabilities: readonly Capability[] = ["sso", "proxy", "tls", "backup-target"];
export const updatePolicies: readonly UpdatePolicy[] = ["watch", "hold", "ignore"];

// Une unité telle que l'opérateur la tape : des textes. Les ports se
// saisissent sur une ligne, séparés par des virgules ou des espaces.
export interface UnitFormValues {
  // Vide pour une unité nouvelle ; à l'édition, celui de l'unité gardée.
  id: string;
  name: string;
  image: string;
  version: string;
  digest: string;
  containerName: string;
  systemdUnit: string;
  ports: string;
  // Les dossiers du conteneur que le déploiement monte ; le champ de
  // l'écran n'édite que le premier, les autres repartent tels quels.
  dataMounts: DataMount[];
  // Command, entrypoint, memory_limit_mb, env, expose, depends_on, health :
  // lus du serveur et renvoyés tels quels.
  compose: UnitComposeFields;
  // Ce que l'opérateur veut des mises à jour de l'unité ; un binaire n'en a pas.
  updatePolicy: UpdatePolicy;
  // Les fichiers de configuration que la création déclare (D4) ; absents, la
  // requête n'en dit rien et une unité gardée garde les siens.
  files?: FileRequest[];
}

export interface ServiceFormValues {
  machineID: string;
  name: string;
  title: string;
  nature: Nature;
  // Vide : le type se déduit de l'image.
  category: Category | "";
  origin: Origin;
  composeProject: string;
  provides: Capability[];
  units: UnitFormValues[];
  // Vide : rangé nulle part.
  environmentID: string;
  // Les variables secrètes : lues du serveur et renvoyées telles quelles.
  variables: SecretVariable[];
}

// Une copie sans le dir : le serveur le fige, une requête ne le dit pas.
function dataMountsOf(mounts: readonly DataMount[]): DataMount[] {
  return mounts.map((mount) => ({ name: mount.name, path: mount.path }));
}

export function firstDataPath(mounts: readonly DataMount[]): string {
  return mounts[0]?.path ?? "";
}

// Le champ de l'écran change le chemin du premier dossier, lié par sa place
// de tête. Un chemin vide retire ce dossier quand il est seul ; avec d'autres
// dossiers il le laisse en place, vide : le champ ne bascule pas sur le
// suivant, et hasBlankFirstFolder refuse l'enregistrement. Un premier dossier
// neuf part sans nom : le serveur lui donne le sien.
export function withFirstDataPath(mounts: readonly DataMount[], path: string): DataMount[] {
  const others = dataMountsOf(mounts.slice(1));
  if (path === "" && others.length === 0) {
    return [];
  }
  const first = mounts[0]?.name ?? "";
  return [{ name: first, path }, ...others];
}

// Un premier chemin vide devant d'autres dossiers : l'enregistrer perdrait
// ce dossier et son dir.
export function hasBlankFirstFolder(mounts: readonly DataMount[]): boolean {
  return mounts.length > 1 && firstDataPath(mounts).trim() === "";
}

function emptyComposeFields(): UnitComposeFields {
  return { command: [], entrypoint: [], memory_limit_mb: 0, env: {}, env_help: {}, expose: [], depends_on: [], health: null };
}

// Une copie : le formulaire ne partage rien avec la réponse du serveur.
function composeFieldsOf(unit: Partial<UnitComposeFields>): UnitComposeFields {
  return {
    command: [...(unit.command ?? [])],
    entrypoint: [...(unit.entrypoint ?? [])],
    memory_limit_mb: unit.memory_limit_mb ?? 0,
    env: { ...unit.env },
    env_help: { ...unit.env_help },
    expose: [...(unit.expose ?? [])],
    depends_on: [...(unit.depends_on ?? [])],
    health: unit.health === undefined || unit.health === null ? null : { ...unit.health, test: [...unit.health.test] },
  };
}

export function emptyUnitForm(): UnitFormValues {
  return { id: "", name: "", image: "", version: "", digest: "", containerName: "", systemdUnit: "", ports: "", dataMounts: [], compose: emptyComposeFields(), updatePolicy: "watch" };
}

// Un service neuf : une application Compose et sa première unité vide. Une
// fonction, pas une constante : les listes ne se partagent pas entre deux
// formulaires.
export function emptyServiceForm(): ServiceFormValues {
  return {
    machineID: "",
    name: "",
    title: "",
    nature: "application",
    category: "",
    origin: "compose",
    composeProject: "",
    provides: [],
    units: [emptyUnitForm()],
    environmentID: "",
    variables: [],
  };
}

function unitFormOf(unit: ServiceUnit): UnitFormValues {
  return {
    id: unit.id,
    name: unit.name,
    image: unit.image,
    version: unit.version,
    digest: unit.digest,
    containerName: unit.container_name,
    systemdUnit: unit.systemd_unit,
    ports: formatUnitPorts(unit.ports),
    dataMounts: dataMountsOf(unit.data_mounts),
    compose: composeFieldsOf(unit),
    updatePolicy: unit.update_policy,
  };
}

// Le formulaire d'édition part du service tel que le serveur le garde.
export function serviceFormOf(service: DeclaredService): ServiceFormValues {
  return {
    machineID: service.machine_id,
    name: service.name,
    title: service.title,
    nature: service.nature,
    category: service.category,
    origin: service.origin,
    composeProject: service.compose_project,
    provides: [...service.provides],
    units: service.units.map(unitFormOf),
    environmentID: service.environment_id,
    variables: service.variables.map((variable) => ({ ...variable, aliases: [...(variable.aliases ?? [])] })),
  };
}

// Le formulaire part de ce que le serveur propose pour un conteneur : la
// forme du corps de la création, que le formulaire reprend sans la
// reconstruire.
export function serviceFormOfDefinition(definition: ProposalResponse["definition"]): ServiceFormValues {
  return {
    machineID: definition.machine_id,
    name: definition.name,
    title: definition.title,
    nature: definition.nature,
    category: definition.category,
    origin: definition.origin,
    composeProject: definition.compose_project,
    provides: [...definition.provides],
    units: definition.units.map((unit) => ({
      id: unit.id,
      name: unit.name,
      image: unit.image,
      version: unit.version,
      digest: unit.digest,
      containerName: unit.container_name,
      systemdUnit: unit.systemd_unit,
      ports: formatUnitPorts(unit.ports),
      dataMounts: dataMountsOf(unit.data_mounts),
      compose: composeFieldsOf(unit),
      // Une unité proposée n'en porte pas : elle se suit.
      updatePolicy: unit.update_policy ?? "watch",
    })),
    environmentID: definition.environment_id,
    variables: [],
  };
}

// « Accepter » écrit la proposition telle quelle, sans la repasser par le
// formulaire : le corps est celui que l'assistant enverrait sans y toucher.
export function acceptanceOf(proposal: ProposalResponse): ServiceRequest {
  return serviceRequestOf(serviceFormOfDefinition(proposal.definition));
}

// Les valeurs dont part le formulaire d'un service, ou null tant qu'il faut
// attendre. En édition : le service tel qu'il est gardé. En création : la
// proposition pour le conteneur choisi, si elle est arrivée.
export function serviceFormStart(service: DeclaredService | null, proposal: ProposalResponse | null): ServiceFormValues | null {
  if (service !== null) {
    return serviceFormOf(service);
  }
  return proposal === null ? null : serviceFormOfDefinition(proposal.definition);
}

export function parsePorts(text: string): string[] {
  return text.split(/[\s,]+/).filter((port) => port !== "");
}

export function formatUnitPorts(ports: readonly string[]): string {
  return ports.join(", ");
}

// Un nom de projet par identifiant, pour dire à quel projet appartient
// chaque service sans relire la liste ligne par ligne.
export function projectNames(projects: Project[]): Map<string, string> {
  return new Map(projects.map((project) => [project.id, project.name]));
}

// Le corps de la création comme de l'édition : le serveur remplace la
// définition entière et refuse ce qui n'a pas d'objet pour l'origine. Le
// formulaire garde ce que l'opérateur a tapé en changeant d'origine ; la
// requête, elle, ne porte que ce qui compte. Elle ne porte pas l'accord du
// registre local : withLocalRegistry l'ajoute, après la question.
export function serviceRequestOf(values: ServiceFormValues): ServiceRequest {
  const isCompose = values.origin === "compose";
  const isContainer = values.origin === "container";
  const isBinary = values.origin === "binary";
  return {
    machine_id: values.machineID,
    name: values.name,
    title: values.title,
    nature: values.nature,
    category: values.category,
    origin: values.origin,
    compose_project: isCompose ? values.composeProject : "",
    public_url: "",
    provides: values.nature === "infra" ? values.provides : [],
    units: values.units.map((unit) => ({
      id: unit.id,
      name: unit.name,
      image: isBinary ? "" : unit.image,
      version: unit.version,
      digest: isBinary ? "" : unit.digest,
      container_name: isContainer ? unit.containerName : "",
      systemd_unit: isBinary ? unit.systemdUnit : "",
      ports: parsePorts(unit.ports),
      // Un binaire n'a pas de conteneur où monter un dossier.
      data_mounts: isBinary ? [] : dataMountsOf(unit.dataMounts),
      // Un binaire n'a pas de vocabulaire Compose ; le reste repart tel quel.
      ...(isBinary ? emptyComposeFields() : composeFieldsOf(unit.compose)),
      // La politique ne vaut que pour un conteneur : un binaire se suit.
      update_policy: isBinary ? "watch" : unit.updatePolicy,
      ...(unit.files === undefined ? {} : { files: unit.files }),
    })),
    environment_id: values.environmentID,
    secret_variables: values.variables,
  };
}

// Le corps déjà envoyé, renvoyé tel quel avec l'accord : la personne a
// confirmé que l'image vient d'un registre sur sa machine ou son réseau
// (R-D1-16). Le seul lieu qui pose la clé.
export function withLocalRegistry(body: ServiceRequest): ServiceRequest {
  return { ...body, local_registry: true };
}

// Le refus d'une image nouvelle venue d'un registre local : l'assistant pose
// la question plutôt que de laisser le refus seul (R-D1-16).
export function asksLocalRegistry(error: ApiError | null): boolean {
  return error !== null && error.code === "directory.registry_local";
}

export function unitKeyOf(unit: ServiceUnit, origin: Origin): string {
  switch (origin) {
    case "compose":
      return unit.name;
    case "container":
      return unit.container_name;
    case "binary":
      return unit.systemd_unit;
  }
}

// L'unité en une ligne, pour le récapitulatif : ce qui la retrouve parmi ce
// que la machine montre (selon l'origine), l'image, la version.
export function unitSummary(unit: UnitFormValues, origin: Origin): string {
  const key = origin === "container" ? unit.containerName : origin === "binary" ? unit.systemdUnit : unit.name;
  const image = origin === "binary" ? "" : unit.image;
  return [key, image, unit.version].filter((part) => part.trim() !== "").join(" · ");
}

// Les réglages techniques d'une unité (version, ports, dossier de données,
// empreinte, politique) sont-ils remplis ? Le pli « Avancé » s'ouvre alors :
// ce qu'une proposition a rempli ne reste pas caché. Le port d'un binaire n'y
// est pas : il se demande à côté de l'unité.
export function hasAdvancedUnitValues(unit: UnitFormValues, origin: Origin): boolean {
  const ports = origin === "binary" ? "" : unit.ports;
  return [unit.version, ports, firstDataPath(unit.dataMounts), unit.digest].some((value) => value.trim() !== "") || unit.updatePolicy !== "watch";
}

export function toggled<Value>(values: readonly Value[], value: Value): Value[] {
  return values.includes(value) ? values.filter((candidate) => candidate !== value) : [...values, value];
}

export function directorySubtitle(t: Translate, count: number): string {
  if (count === 0) {
    return t("directory.subtitle_none");
  }
  return count === 1 ? t("directory.subtitle_one") : t("directory.subtitle", count);
}

export function hasBindings(links: ServiceBindings): boolean {
  return links.probes.length > 0 || links.components.length > 0;
}
