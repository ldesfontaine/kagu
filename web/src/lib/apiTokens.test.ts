import { expect, test } from "vitest";

import type { Translate } from "../i18n/context";
import type { APIToken } from "../api/apiTokens";
import {
  emptyReachForm,
  emptyTokenForm,
  chooseEnvironmentsMode,
  environmentLabel,
  envBlock,
  hasProxmoxVerb,
  parseGuestNumbers,
  reachFormOf,
  reachLines,
  reachRequestOf,
  scopeLabel,
  servicesOffered,
  toggleEnvironment,
  toggleVerb,
  tokenRequestOf,
} from "./apiTokens";

const french: Record<string, string> = {
  "api_token.scope_read": "Lecture",
  "api_token.scope_write": "Écriture",
  "api_token.verbs_none_list": "aucun verbe",
  "api_token.reach_machines_value": "Machines : %s",
  "api_token.reach_guests_value": "Invités : %s",
  "api_token.reach_every_machine": "toutes les machines",
  "api_token.reach_no_machine": "aucune machine",
  "api_token.reach_no_guest": "aucun invité",
  "api_token.reach_every_guest": "tous les invités",
  "api_token.reach_environments_value": "Environnements : %s",
  "api_token.reach_services_value": "Services : %s",
  "api_token.reach_every_environment": "tous les environnements",
  "api_token.reach_no_environment": "aucun environnement",
  "api_token.reach_every_service": "tous les services",
  "api_token.reach_no_service": "aucun service",
};

const t: Translate = (key, ...args) => {
  let text = french[key] ?? key;
  for (const arg of args) {
    text = text.replace(/%[sd]/, String(arg));
  }
  return text;
};

test("un nouveau jeton part à l'échéance proposée, en lecture, sans verbe ni case cochés", () => {
  expect(emptyTokenForm(90)).toEqual({ name: "", client: "", days: 90, scope: "read", verbs: [], reads: [], ...emptyReachForm() });
  expect(emptyReachForm()).toEqual({ machinesMode: "all", machines: [], guestsMode: "all", guests: "", environmentsMode: "all", environments: [], servicesMode: "all", services: [] });
});

test("tokenRequestOf nomme l'échéance et la portée comme l'API", () => {
  expect(tokenRequestOf({ ...emptyTokenForm(90), name: "ci", days: 7 })).toEqual({ name: "ci", client: "", expires_in_days: 7, scope: "read" });
});

test("tokenRequestOf n'envoie les verbes qu'avec l'écriture", () => {
  expect(tokenRequestOf({ ...emptyTokenForm(30), name: "ci", scope: "write", verbs: ["probe.pause"] })).toEqual({
    name: "ci",
    client: "",
    expires_in_days: 30,
    scope: "write",
    verbs: ["probe.pause"],
  });
  // Cochés puis repassés en lecture : le serveur refuserait la demande.
  expect(tokenRequestOf({ ...emptyTokenForm(30), name: "ci", scope: "read", verbs: ["probe.pause"], machinesMode: "some", machines: ["m1"] })).toEqual({ name: "ci", client: "", expires_in_days: 30, scope: "read" });
});

test("toggleVerb coche puis décoche", () => {
  expect(toggleVerb([], "probe.pause")).toEqual(["probe.pause"]);
  expect(toggleVerb(["probe.pause", "job.pause"], "probe.pause")).toEqual(["job.pause"]);
});

const token = (patch: Partial<APIToken>): APIToken => ({
  id: "t",
  name: "n",
  client: "c",
  masked: "kgk_…",
  scope: "read",
  usage: "agent",
  verbs: [],
  machines: null,
  guests: null,
  environments: null,
  services: null,
  created_at: "2026-10-28T10:00:00Z",
  expires_at: "2027-01-26T10:00:00Z",
  last_used_at: null,
  requests_suspended_at: null,
  narrowed_at: null,
  ...patch,
});

test("scopeLabel dit la portée, et les verbes d'un jeton en écriture", () => {
  const labelOf = (id: string) => `<${id}>`;
  expect(scopeLabel(t, token({}), labelOf)).toBe("Lecture");
  expect(scopeLabel(t, token({ scope: "write", verbs: ["a.b", "c.d"] }), labelOf)).toBe("Écriture : <a.b>, <c.d>");
  expect(scopeLabel(t, token({ scope: "write" }), labelOf)).toBe("Écriture : aucun verbe");
});

test("envBlock écrit les trois lignes du .env de mcp-maison", () => {
  const token = ["ock", "exemple"].join("_");
  expect(envBlock({ mcp_host: "127.0.0.1", kagu_url: "http://127.0.0.1:8080" }, token)).toBe(
    `MCP_HOST=127.0.0.1\nKAGU_URL=http://127.0.0.1:8080\nKAGU_TOKEN=${token}`,
  );
});

test("sans limite, la demande ne dit rien des machines ni des invités", () => {
  const request = tokenRequestOf({ ...emptyTokenForm(30), name: "ci", scope: "write", verbs: ["proxmox.vm.start"] });
  expect(request).toEqual({ name: "ci", client: "", expires_in_days: 30, scope: "write", verbs: ["proxmox.vm.start"] });
  expect(request).not.toHaveProperty("machines");
  expect(request).not.toHaveProperty("guests");
  expect(request).not.toHaveProperty("environments");
  expect(request).not.toHaveProperty("services");
});

test("limiter aux environnements et aux services cochés envoie les listes, même vides", () => {
  const some = { ...emptyTokenForm(30), name: "ci", scope: "write" as const, verbs: ["probe.pause"], environmentsMode: "some" as const, servicesMode: "some" as const };
  expect(tokenRequestOf({ ...some, environments: ["e1"], services: ["s1"] })).toMatchObject({ environments: ["e1"], services: ["s1"] });
  expect(tokenRequestOf(some)).toMatchObject({ environments: [], services: [] });
  expect(tokenRequestOf({ ...some, servicesMode: "all" })).not.toHaveProperty("services");
});

const environments = [
  { id: "e1", project: "blog", name: "production" },
  { id: "e2", project: "blog", name: "essai" },
];
const services = [
  { id: "s1", name: "wordpress", environment_id: "e1" },
  { id: "s2", name: "wordpress-essai", environment_id: "e2" },
];

test("environmentLabel dit « projet / environnement »", () => {
  expect(environmentLabel({ id: "e1", project: "blog", name: "production" })).toBe("blog / production");
});

test("les services offerts sont ceux des environnements cochés, tous sans limite d'environnement", () => {
  expect(servicesOffered(emptyReachForm(), services)).toEqual(services);
  expect(servicesOffered({ ...emptyReachForm(), environmentsMode: "some", environments: ["e2"] }, services).map((service) => service.id)).toEqual(["s2"]);
  expect(servicesOffered({ ...emptyReachForm(), environmentsMode: "some" }, services)).toEqual([]);
});

test("décocher un environnement retire d'office ses services cochés", () => {
  const values = { ...emptyReachForm(), environmentsMode: "some" as const, environments: ["e1", "e2"], servicesMode: "some" as const, services: ["s1", "s2"] };
  expect(toggleEnvironment(values, "e1", services)).toEqual({ environments: ["e2"], services: ["s2"] });
  expect(toggleEnvironment({ ...values, environments: ["e2"], services: ["s2"] }, "e1", services)).toEqual({ environments: ["e2", "e1"], services: ["s2"] });
});

test("passer à certains environnements retire les services qui n'y sont pas ; revenir à tous les garde", () => {
  const values = { ...emptyReachForm(), environments: ["e2"], servicesMode: "some" as const, services: ["s1", "s2"] };
  expect(chooseEnvironmentsMode(values, "some", services)).toEqual({ environmentsMode: "some", services: ["s2"] });
  expect(chooseEnvironmentsMode(values, "all", services)).toEqual({ environmentsMode: "all", services: ["s1", "s2"] });
});

test("limiter aux machines cochées envoie la liste, même vide", () => {
  const some = { ...emptyTokenForm(30), name: "ci", scope: "write" as const, verbs: ["agent.ping"], machinesMode: "some" as const };
  expect(tokenRequestOf({ ...some, machines: ["m1", "m2"] })).toMatchObject({ machines: ["m1", "m2"] });
  expect(tokenRequestOf(some)).toMatchObject({ machines: [] });
});

test("les invités ne partent qu'avec un verbe Proxmox coché, triés et sans doublon", () => {
  const form = { ...emptyTokenForm(30), name: "ci", scope: "write" as const, guestsMode: "some" as const, guests: "312, 200 200" };
  expect(tokenRequestOf({ ...form, verbs: ["agent.ping"] })).not.toHaveProperty("guests");
  expect(tokenRequestOf({ ...form, verbs: ["proxmox.vm.start"] })).toMatchObject({ guests: [200, 312] });
});

test("un numéro d'invité invalide bloque la demande", () => {
  const form = { ...emptyTokenForm(30), name: "ci", scope: "write" as const, verbs: ["proxmox.vm.start"], guestsMode: "some" as const };
  expect(tokenRequestOf({ ...form, guests: "200 abc" })).toBeNull();
  expect(tokenRequestOf({ ...form, guests: "0" })).toBeNull();
  expect(tokenRequestOf({ ...form, guests: "1234567890" })).toBeNull();
  expect(tokenRequestOf({ ...form, guests: "" })).toMatchObject({ guests: [] });
});

test("parseGuestNumbers lit des entiers séparés par des espaces ou des virgules", () => {
  expect(parseGuestNumbers("")).toEqual([]);
  expect(parseGuestNumbers(" 7 ,3\n5 ")).toEqual([3, 5, 7]);
  expect(parseGuestNumbers("1.5")).toBeNull();
  expect(parseGuestNumbers("-3")).toBeNull();
});

test("hasProxmoxVerb ne reconnaît que les verbes proxmox.", () => {
  expect(hasProxmoxVerb(["agent.ping", "proxmox.vm.snapshot"])).toBe(true);
  expect(hasProxmoxVerb(["agent.ping", "probe.pause"])).toBe(false);
});

test("reachFormOf relit la portée d'un jeton, et null reste « toutes »", () => {
  expect(reachFormOf(token({ scope: "write" }))).toEqual(emptyReachForm());
  expect(reachFormOf(token({ scope: "write", machines: ["m1"], guests: [200, 312], environments: ["e1"], services: [] }))).toEqual({
    machinesMode: "some",
    machines: ["m1"],
    guestsMode: "some",
    guests: "200 312",
    environmentsMode: "some",
    environments: ["e1"],
    servicesMode: "some",
    services: [],
  });
  expect(reachRequestOf(reachFormOf(token({ scope: "write", machines: [] })), false)).toEqual({ machines: [] });
});

test("reachLines dit les machines par nom, les invités s'il y a limite, les environnements, les services, et rien pour une lecture", () => {
  const names = { machines: [{ id: "m1", name: "vps-1" }], environments, services };
  const everywhere = ["Environnements : tous les environnements", "Services : tous les services"];
  expect(reachLines(t, token({}), names)).toEqual([]);
  expect(reachLines(t, token({ scope: "write" }), names)).toEqual(["Machines : toutes les machines", ...everywhere]);
  expect(reachLines(t, token({ scope: "write", machines: ["m1", "gone"], guests: [200] }), names)).toEqual(["Machines : vps-1, gone", "Invités : 200", ...everywhere]);
  expect(reachLines(t, token({ scope: "write", verbs: ["proxmox.vm.start"] }), names)).toEqual(["Machines : toutes les machines", "Invités : tous les invités", ...everywhere]);
  expect(reachLines(t, token({ scope: "write", machines: [], guests: [], environments: [], services: [] }), names)).toEqual([
    "Machines : aucune machine",
    "Invités : aucun invité",
    "Environnements : aucun environnement",
    "Services : aucun service",
  ]);
  expect(reachLines(t, token({ scope: "write", environments: ["e1", "gone"], services: ["s1"] }), names)).toEqual([
    "Machines : toutes les machines",
    "Environnements : blog / production, gone",
    "Services : wordpress",
  ]);
});
