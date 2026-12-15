import type { APITokenEnv, APIToken, APITokenRequest, APITokenScope, APITokensState, ReachEnvironment, ReachMachine, ReachRequest, ReachService } from "../api/apiTokens";
import type { Translate } from "../i18n/context";

export type ReachMode = "all" | "some";

// Où les verbes portent, tel que le formulaire le saisit : « toutes » ou une
// liste de machines cochées ; « tous » ou des numéros d'invités tapés ; « tous »
// ou des environnements cochés, puis « tous » ou des services cochés.
export interface ReachFormValues {
  machinesMode: ReachMode;
  machines: string[];
  guestsMode: ReachMode;
  guests: string;
  environmentsMode: ReachMode;
  environments: string[];
  servicesMode: ReachMode;
  services: string[];
}

export function emptyReachForm(): ReachFormValues {
  return { machinesMode: "all", machines: [], guestsMode: "all", guests: "", environmentsMode: "all", environments: [], servicesMode: "all", services: [] };
}

// Le libellé d'un environnement à cocher : « projet / environnement ».
export function environmentLabel(environment: ReachEnvironment): string {
  return `${environment.project} / ${environment.name}`;
}

// Les services que le formulaire propose : ceux des environnements cochés
// quand les environnements sont limités, tous sinon. Le serveur refuse un
// service hors des environnements choisis.
export function servicesOffered(values: ReachFormValues, services: ReachService[]): ReachService[] {
  if (values.environmentsMode === "all") {
    return services;
  }
  return services.filter((service) => values.environments.includes(service.environment_id));
}

// Coche ou décoche un environnement ; décoché, ses services cochés partent
// avec lui.
export function toggleEnvironment(values: ReachFormValues, id: string, services: ReachService[]): Partial<ReachFormValues> {
  const environments = toggleVerb(values.environments, id);
  return { environments, services: keptServices({ ...values, environments }, services) };
}

// Change le choix « tous ou certains » des environnements, en retirant les
// services cochés qui ne sont plus proposés.
export function chooseEnvironmentsMode(values: ReachFormValues, mode: ReachMode, services: ReachService[]): Partial<ReachFormValues> {
  return { environmentsMode: mode, services: keptServices({ ...values, environmentsMode: mode }, services) };
}

// Les services cochés qui restent proposés.
function keptServices(values: ReachFormValues, services: ReachService[]): string[] {
  const offered = servicesOffered(values, services).map((service) => service.id);
  return values.services.filter((id) => offered.includes(id));
}

// Le formulaire d'un jeton : son nom, son échéance en jours, sa portée,
// pour l'écriture les verbes cochés, et jusqu'où ils portent. Les cases de
// lecture (reads) se cochent sur toute portée.
interface TokenFormValues extends ReachFormValues {
  name: string;
  client: string;
  days: number;
  scope: APITokenScope;
  verbs: string[];
  reads: string[];
}

// L'échéance part à celle que le serveur propose, la portée à la lecture, et
// aucun verbe ni aucune case n'est coché : l'opérateur choisit ce qu'il ouvre. Les verbes
// portent partout tant que l'opérateur ne limite rien.
export function emptyTokenForm(defaultDays: number): TokenFormValues {
  return { name: "", client: "", days: defaultDays, scope: "read", verbs: [], reads: [], ...emptyReachForm() };
}

// « Brancher un agent IA » (R-G2-10) : les verbes et les cases que le serveur
// coche d'avance, l'écriture, sa durée, et aucune portée limitée. Le nom et le
// client restent à dire.
export function connectedTokenForm(state: Pick<APITokensState, "connect" | "reads">): TokenFormValues {
  const readIDs = state.reads.map((offer) => offer.id);
  return {
    ...emptyTokenForm(state.connect.days),
    scope: state.connect.scope,
    verbs: state.connect.verbs.filter((id) => !readIDs.includes(id)),
    reads: state.connect.verbs.filter((id) => readIDs.includes(id)),
  };
}

// La portée d'un jeton existant, pour la modifier.
export function reachFormOf(token: APIToken): ReachFormValues {
  return {
    machinesMode: token.machines === null ? "all" : "some",
    machines: token.machines ?? [],
    guestsMode: token.guests === null ? "all" : "some",
    guests: (token.guests ?? []).join(" "),
    environmentsMode: token.environments === null ? "all" : "some",
    environments: token.environments ?? [],
    servicesMode: token.services === null ? "all" : "some",
    services: token.services ?? [],
  };
}

// Les verbes de Proxmox sont les seuls à viser un invité : sans l'un d'eux
// coché, le choix des invités n'a pas de sens.
export function hasProxmoxVerb(verbs: string[]): boolean {
  return verbs.some((verb) => verb.startsWith("proxmox."));
}

// Les numéros d'invités tapés, séparés par des espaces ou des virgules ; null
// si l'un n'est pas un entier de 1 à 999999999 (ce que le serveur accepte).
export function parseGuestNumbers(text: string): number[] | null {
  const words = text.split(/[\s,]+/).filter((word) => word !== "");
  const numbers: number[] = [];
  for (const word of words) {
    if (!/^\d{1,9}$/.test(word) || Number(word) < 1) {
      return null;
    }
    const number = Number(word);
    if (!numbers.includes(number)) {
      numbers.push(number);
    }
  }
  return numbers.sort((a, b) => a - b);
}

// La portée à envoyer : une clé n'est écrite que si l'opérateur limite.
// Les invités ne partent qu'avec un verbe Proxmox coché ; null si un numéro
// tapé est invalide.
export function reachRequestOf(values: ReachFormValues, withGuests: boolean): ReachRequest | null {
  const request: ReachRequest = {};
  if (values.machinesMode === "some") {
    request.machines = values.machines;
  }
  if (values.environmentsMode === "some") {
    request.environments = values.environments;
  }
  if (values.servicesMode === "some") {
    request.services = values.services;
  }
  if (withGuests && values.guestsMode === "some") {
    const numbers = parseGuestNumbers(values.guests);
    if (numbers === null) {
      return null;
    }
    request.guests = numbers;
  }
  return request;
}

// Les verbes cochés et la portée ne partent qu'avec l'écriture : repasser en
// lecture les oublie, le serveur refuserait la demande sinon. Les cases de
// lecture partent sur toute portée. Null si les numéros d'invités tapés sont
// invalides.
export function tokenRequestOf(values: TokenFormValues): APITokenRequest | null {
  const request: APITokenRequest = { name: values.name, client: values.client, expires_in_days: values.days, scope: values.scope };
  if (values.scope !== "write") {
    return values.reads.length === 0 ? request : { ...request, verbs: values.reads };
  }
  const reach = reachRequestOf(values, hasProxmoxVerb(values.verbs));
  if (reach === null) {
    return null;
  }
  return { ...request, verbs: [...values.verbs, ...values.reads], ...reach };
}

export function toggleVerb(verbs: string[], id: string): string[] {
  return verbs.includes(id) ? verbs.filter((verb) => verb !== id) : [...verbs, id];
}

// La portée et les verbes d'un jeton dans la liste : « Lecture », ou
// « Lecture : Lire les journaux », ou « Écriture : Mettre une sonde en pause,
// … », ou « Écriture : aucun verbe ».
export function scopeLabel(t: Translate, token: APIToken, labelOf: (id: string) => string): string {
  if (token.scope === "read") {
    return token.verbs.length === 0 ? t("api_token.scope_read") : `${t("api_token.scope_read")} : ${token.verbs.map(labelOf).join(", ")}`;
  }
  const verbs = token.verbs.length === 0 ? t("api_token.verbs_none_list") : token.verbs.map(labelOf).join(", ");
  return `${t("api_token.scope_write")} : ${verbs}`;
}

// Ce que la liste à cocher connaît, pour nommer la portée d'un jeton.
interface ReachNames {
  machines: ReachMachine[];
  environments: ReachEnvironment[];
  services: ReachService[];
}

// La portée d'un jeton en écriture dans la liste : une ligne pour les
// machines, une pour les invités quand il a un verbe Proxmox, une pour les
// environnements, une pour les services. Un identifiant que la liste ne
// connaît plus (objet supprimé) se montre tel quel.
export function reachLines(t: Translate, token: APIToken, { machines, environments, services }: ReachNames): string[] {
  if (token.scope !== "write") {
    return [];
  }
  const lines: string[] = [];
  if (token.machines === null) {
    lines.push(t("api_token.reach_machines_value", t("api_token.reach_every_machine")));
  } else {
    const names = token.machines.map((id) => machines.find((machine) => machine.id === id)?.name ?? id);
    lines.push(t("api_token.reach_machines_value", names.length === 0 ? t("api_token.reach_no_machine") : names.join(", ")));
  }
  // Les invités ne se disent que pour un jeton qui a un verbe Proxmox.
  if (token.guests !== null) {
    lines.push(t("api_token.reach_guests_value", token.guests.length === 0 ? t("api_token.reach_no_guest") : token.guests.join(", ")));
  } else if (hasProxmoxVerb(token.verbs)) {
    lines.push(t("api_token.reach_guests_value", t("api_token.reach_every_guest")));
  }
  const environmentNames = token.environments?.map((id) => {
    const found = environments.find((environment) => environment.id === id);
    return found === undefined ? id : environmentLabel(found);
  });
  lines.push(t("api_token.reach_environments_value", listOrWord(t, environmentNames, "api_token.reach_every_environment", "api_token.reach_no_environment")));
  const serviceNames = token.services?.map((id) => services.find((service) => service.id === id)?.name ?? id);
  lines.push(t("api_token.reach_services_value", listOrWord(t, serviceNames, "api_token.reach_every_service", "api_token.reach_no_service")));
  return lines;
}

// Une liste de noms, ou le mot qui dit « tous » (liste absente) ou « aucun »
// (liste vide).
function listOrWord(t: Translate, names: string[] | undefined, every: string, none: string): string {
  if (names === undefined) {
    return t(every);
  }
  return names.length === 0 ? t(none) : names.join(", ");
}

// Les trois lignes que mcp-maison lit dans son .env : où il écoute, où il
// joint l'API en direct, et le jeton.
export function envBlock(env: APITokenEnv, token: string): string {
  return [`MCP_HOST=${env.mcp_host}`, `KAGU_URL=${env.kagu_url}`, `KAGU_TOKEN=${token}`].join("\n");
}
