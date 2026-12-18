import { expect, test } from "vitest";

import type { Counts } from "../api/counts";
import type { Machine } from "../api/machines";
import { knownMachineTabs, machineTabsOf, machinesListTabs, menuEntries, moduleHref, moduleSetupHref, type ModuleID } from "./modules";

function countsWith(configured: ModuleID[], pending = 0): Counts {
  const all: ModuleID[] = ["probes", "firewall", "backups", "jobs"];
  return {
    machines: { total: 3, online: 2 },
    projects: 4,
    jobs: { total: 2, attention: 1 },
    containers: { total: 4, attention: 0, unknown: 0, updates: 0 },
    probes: { total: 5, attention: 2 },
    certificates: { total: 0, expiring: 0, expired: 0, soonest_expires_at: null },
    status: { open_incidents: 1 },
    alerts: { open: 3, unacknowledged: 1 },
    modules: all.map((id) => ({ id, configured: configured.includes(id) })),
    verb_requests: { pending },
  };
}

function machineWith(name: string, modules: ModuleID[], declared = false): Machine {
  return { id: `id-${name}`, name, modules, proxmox: { declared, guests: 0, last_error: "", backup_blind: false, hosted: null } } as Machine;
}

const labels = (entries: ReturnType<typeof menuEntries>) => entries.map((entry) => entry.key);

const barKeys = ["home", "projects", "machines", "catalog", "agents", "backups"];

// 06 §1.1 : l'accueil, les deux portes, puis les outils dont l'écran existe
// (QA-30). Disponibilité, Pare-feu, Tâches, Alertes et Journal vivent à leur
// place v2 et sous Paramètres ; « Services » n'est plus une entrée.
test("la barre : l'accueil, Projets et Machines en tête, puis le Catalogue, Agents IA et Sauvegardes", () => {
  expect(labels(menuEntries(null))).toEqual(barKeys);
  expect(menuEntries(null).every((entry) => entry.counter === null)).toBe(true);
});

// 01 §11 : un module qu'on n'utilise pas ne réclame rien, configuré ou non.
test("un module, configuré ou non, ne change pas la barre", () => {
  expect(labels(menuEntries(countsWith([])))).toEqual(barKeys);
  expect(labels(menuEntries(countsWith(["backups", "firewall", "probes", "jobs"])))).toEqual(barKeys);
});

test("les compteurs : machines en rouge dès qu'une est hors ligne, projets jamais en rouge", () => {
  const byKey = new Map(menuEntries(countsWith(["jobs", "probes"])).map((entry) => [entry.key, entry.counter]));
  expect(byKey.get("machines")).toEqual({ value: 3, hot: true });
  expect(byKey.get("projects")).toEqual({ value: 4, hot: false });
  expect(byKey.get("home")).toBeNull();
  const none = new Map(menuEntries({ ...countsWith([]), projects: 0 }).map((entry) => [entry.key, entry.counter]));
  expect(none.get("projects")).toBeNull();
});

// R-G2-1 : l'entrée « Agents IA » est dans la barre, et sa pastille compte les
// demandes en attente, en rouge ; sans demande, aucun chiffre.
test("R-G2-1 : la pastille d'Agents IA compte les demandes en attente", () => {
  const agents = (pending: number) => menuEntries(countsWith([], pending)).find((entry) => entry.key === "agents");
  expect(agents(0)?.counter).toBeNull();
  expect(agents(3)?.counter).toEqual({ value: 3, hot: true });
  expect(agents(2)?.href).toBe("/agents-ia");
  expect(menuEntries(null).find((entry) => entry.key === "agents")?.counter).toBeNull();
});

test("les onglets d'une machine : les fixes, puis ceux des modules qu'elle porte, dans l'ordre", () => {
  const slugs = (carried: ModuleID[]) => machineTabsOf(carried).map((tab) => tab.slug);
  expect(slugs([])).toEqual(["", "reseau", "entretien", "exposition", "journaux", "droits", "agent"]);
  expect(slugs(["containers", "probes", "ssh_keys"])).toEqual(["", "services", "disponibilite", "reseau", "entretien", "ssh", "exposition", "journaux", "droits", "agent"]);
  expect(slugs(["hypervisor"])).toEqual(["", "reseau", "entretien", "exposition", "hyperviseur", "journaux", "droits", "agent"]);
  expect(slugs(["guest"])).toEqual(["", "reseau", "entretien", "exposition", "journaux", "droits", "agent"]);
});

test("chaque onglet connu a son libellé : fixe, ou celui de son module", () => {
  for (const tab of knownMachineTabs) {
    expect(tab.label.startsWith(tab.module === undefined ? "tab." : "module.")).toBe(true);
  }
});

test("Paramètres › Modules sait où ouvrir et où configurer un module de l'installation, et rien pour un module de machine", () => {
  expect(moduleHref("firewall")).toBe("/pare-feu");
  expect(moduleSetupHref("jobs")).toBe("/taches/nouvelle");
  expect(moduleHref("containers")).toBeNull();
  expect(moduleSetupHref("hypervisor")).toBeNull();
});

test("Machines n'a d'onglet que pour les modules que l'une des machines porte", () => {
  expect(machinesListTabs([machineWith("a", ["containers"])])).toEqual([{ to: "/machines", key: "machines.tab_list" }]);
  expect(machinesListTabs([machineWith("a", ["containers"]), machineWith("b", ["ssh_keys"])])).toEqual([
    { to: "/machines", key: "machines.tab_list" },
    { to: "/machines/acces-ssh", key: "module.ssh_keys" },
  ]);
});
