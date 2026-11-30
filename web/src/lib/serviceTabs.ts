import { servicePath } from "./hierarchy";

// Les onglets de la fiche d'un service (06 §4.6), dans leur ordre. Un onglet
// sans contenu ne se montre pas (G-19) : Journaux attend un conteneur. Les
// onglets des étapes suivantes (Versions, Adresses, Variables…) naissent avec
// leur écran.
interface ServiceTab {
  slug: string;
  // La clé du catalogue de l'intitulé.
  label: string;
}

const viewTab: ServiceTab = { slug: "", label: "tab.view" };
const logsTab: ServiceTab = { slug: "journaux", label: "tab.logs" };

export function serviceTabsOf(containerCount: number): ServiceTab[] {
  return containerCount > 0 ? [viewTab, logsTab] : [viewTab];
}

// Ce que devient un segment d'URL : un onglet connu, ou une page introuvable.
// Un onglet connu mais caché (Journaux sans conteneur) renvoie à Vue : c'est
// la page qui le sait, une fois les conteneurs lus.
export function isServiceTab(slug: string): boolean {
  return [viewTab, logsTab].some((tab) => tab.slug === slug);
}

export function serviceTabPath(serviceID: string, slug: string): string {
  return slug === "" ? servicePath(serviceID) : `${servicePath(serviceID)}/${slug}`;
}
