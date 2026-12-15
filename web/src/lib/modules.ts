import type { Counts } from "../api/counts";
import type { Machine } from "../api/machines";
import type { IconName } from "../components/Icon";
import { agentsPagePath } from "./agentsPage";
import { catalogPagePath, projectsPath } from "./hierarchy";

// Le registre des modules : seul lieu qui sait qu'un module a une entrée de
// menu, un onglet de fiche ou un premier geste de configuration. Le serveur
// dit quels modules existent et lesquels une machine ou l'installation porte
// (internal/kit/module) ; ici, ce que l'écran en fait.

export type ModuleID = "containers" | "hypervisor" | "guest" | "ssh_keys" | "systemd_units" | "probes" | "firewall" | "backups" | "jobs";

// Un chiffre de la barre, et s'il demande attention (rouge).
interface Counter {
  value: number;
  hot: boolean;
}

// Une entrée de la barre (06 §1.1).
interface MenuDef {
  icon: IconName;
  rank: number;
}

// La page d'un module de l'installation, et son premier geste quand rien
// n'est encore configuré : Paramètres › Modules y mène.
interface PageDef {
  href: string;
  setup: string;
}

interface TabDef {
  slug: string;
  rank: number;
}

// Un onglet de la page Machines, pour les modules dont la vue d'ensemble porte
// sur toutes les machines qui les portent.
interface ListTabDef {
  href: string;
  label: string;
  rank: number;
}

interface ModuleDef {
  id: ModuleID;
  // Un module de l'installation a sa page ; il n'a une entrée de la barre
  // que si 06 §1.1 lui en donne une. Les autres vivent à leur place v2 et
  // sous Paramètres : un module qu'on n'utilise pas ne réclame rien (01 §11).
  page?: PageDef;
  menu?: MenuDef;
  // Un module de machine a un onglet sur la fiche des machines qui le portent.
  tab?: TabDef;
  // Un module de machine peut aussi avoir une vue globale, en onglet de Machines.
  listTab?: ListTabDef;
}

// Les rangs rangent la barre et les onglets ; ils sont espacés pour qu'une
// entrée fixe s'intercale (fixedEntries, fixedTabs).
const modules: ModuleDef[] = [
  { id: "containers", tab: { slug: "services", rank: 10 } },
  { id: "hypervisor", tab: { slug: "hyperviseur", rank: 50 } },
  { id: "guest" },
  { id: "ssh_keys", tab: { slug: "ssh", rank: 40 }, listTab: { href: "/machines/acces-ssh", label: "module.ssh_keys", rank: 10 } },
  { id: "systemd_units", tab: { slug: "systemd", rank: 45 } },
  { id: "probes", tab: { slug: "disponibilite", rank: 20 }, page: { href: "/disponibilite", setup: "/disponibilite/nouvelle" } },
  { id: "firewall", page: { href: "/pare-feu", setup: "/pare-feu/nouveau" } },
  { id: "backups", page: { href: "/sauvegardes", setup: "/sauvegardes" }, menu: { icon: "archive", rank: 40 } },
  { id: "jobs", page: { href: "/taches", setup: "/taches/nouvelle" } },
];

// Une entrée de la barre : celle d'un module, ou une entrée fixe.
export interface MenuEntry {
  key: string;
  label: string;
  href: string;
  icon: IconName;
  counter: Counter | null;
  rank: number;
}

// Les entrées qui ne sont pas des modules : l'accueil, puis les deux portes,
// Projets et Machines, qui restent même avec un seul élément (R-OBJ-10).
const fixedEntries: { key: string; label: string; href: string; icon: IconName; rank: number; counter?: (counts: Counts) => Counter | null }[] = [
  { key: "home", label: "nav.home", href: "/", icon: "grid", rank: 10 },
  {
    key: "projects",
    label: "nav.projects",
    href: projectsPath,
    icon: "box",
    rank: 20,
    counter: (counts) => (counts.projects > 0 ? { value: counts.projects, hot: false } : null),
  },
  {
    key: "machines",
    label: "nav.machines",
    href: "/machines",
    icon: "server",
    rank: 30,
    counter: (counts) => (counts.machines.total > 0 ? { value: counts.machines.total, hot: counts.machines.online < counts.machines.total } : null),
  },
  { key: "catalog", label: "nav.catalog", href: catalogPagePath, icon: "grid", rank: 35 },
  // Agents IA (R-G2-1) : la pastille compte les demandes qui attendent une
  // personne ; elle est rouge, une demande attend un clic.
  {
    key: "agents",
    label: "nav.agents",
    href: agentsPagePath,
    icon: "cpu",
    rank: 38,
    counter: (counts) => (counts.verb_requests.pending > 0 ? { value: counts.verb_requests.pending, hot: true } : null),
  },
];

// Paramètres n'est pas un module : il est en bas du menu, au-dessus de la langue
// et du thème.
export const settingsEntry: MenuEntry = { key: "settings", label: "nav.settings", href: "/parametres", icon: "settings", rank: 0, counter: null };

// La barre : les entrées fixes et celles des modules qui en ont une, dans
// l'ordre des rangs. Sans compteurs lus, aucun chiffre n'est inventé.
export function menuEntries(counts: Counts | null): MenuEntry[] {
  const entries: MenuEntry[] = fixedEntries.map((entry) => ({
    key: entry.key,
    label: entry.label,
    href: entry.href,
    icon: entry.icon,
    rank: entry.rank,
    counter: counts !== null && entry.counter !== undefined ? entry.counter(counts) : null,
  }));
  for (const module of modules) {
    if (module.menu === undefined || module.page === undefined) {
      continue;
    }
    entries.push({ key: module.id, label: `module.${module.id}`, href: module.page.href, icon: module.menu.icon, rank: module.menu.rank, counter: null });
  }
  return entries.sort((first, second) => first.rank - second.rank);
}

// Les onglets de la page Machines : la liste, puis la vue globale de chaque
// module que l'une des machines porte.
export function machinesListTabs(machines: readonly Machine[]): { to: string; key: string }[] {
  const extra: ListTabDef[] = [];
  for (const module of modules) {
    if (module.listTab !== undefined && machines.some((machine) => machine.modules.includes(module.id))) {
      extra.push(module.listTab);
    }
  }
  extra.sort((first, second) => first.rank - second.rank);
  return [{ to: "/machines", key: "machines.tab_list" }, ...extra.map((tab) => ({ to: tab.href, key: tab.label }))];
}

// Un onglet de la fiche d'une machine : son adresse et la clé de son libellé.
interface MachineTab {
  slug: string;
  label: string;
  rank: number;
  // Le module qui l'apporte ; absent pour un onglet fixe.
  module?: ModuleID;
}

// Les onglets qui ne sont pas des modules.
const fixedTabs: MachineTab[] = [
  { slug: "", label: "tab.summary", rank: 0 },
  { slug: "reseau", label: "tab.network", rank: 30 },
  { slug: "entretien", label: "tab.maintenance", rank: 35 },
  { slug: "exposition", label: "tab.exposure", rank: 47 },
  { slug: "journaux", label: "tab.logs", rank: 60 },
  { slug: "droits", label: "tab.rights", rank: 65 },
  { slug: "agent", label: "tab.agent", rank: 70 },
];

// Tous les onglets que la fiche sait montrer, portés ou non : l'adresse d'un
// onglet reste servie sans son module, pour qu'un lien gardé ne tombe pas sur
// une page introuvable.
export const knownMachineTabs: MachineTab[] = [
  ...fixedTabs,
  ...modules.flatMap((module) => (module.tab === undefined ? [] : [{ slug: module.tab.slug, label: `module.${module.id}`, rank: module.tab.rank, module: module.id }])),
].sort((first, second) => first.rank - second.rank);

// Les onglets d'une machine : les fixes, et ceux des modules qu'elle porte.
export function machineTabsOf(carried: readonly ModuleID[]): MachineTab[] {
  return knownMachineTabs.filter((tab) => tab.module === undefined || carried.includes(tab.module));
}

// Où ouvrir un module de l'installation configuré (Paramètres › Modules).
export function moduleHref(id: ModuleID): string | null {
  return modules.find((module) => module.id === id)?.page?.href ?? null;
}

// Où le configurer quand il ne l'est pas.
export function moduleSetupHref(id: ModuleID): string | null {
  return modules.find((module) => module.id === id)?.page?.setup ?? null;
}
