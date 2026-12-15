import type { Container } from "../api/containers";
import type { BackupSource } from "../api/backups";
import type { DeclaredService, DeclaredServiceDetail, ServiceRelease, ServiceReleasesResponse, ServiceUnit } from "../api/directory";
import type { Translate } from "../i18n/context";
import { sourceStatus } from "./backupOverview";
import { servicePath } from "./hierarchy";

// La fiche d'un service (06 §4.6) : ses onglets et les quatre faits de sa
// bande. Un onglet sans contenu ne se montre pas (G-19) : Vue, Versions dès
// la première version, Journaux dès qu'un conteneur existe, Adresses dès
// qu'une adresse existe, Variables dès qu'une variable existe, Fichiers dès
// qu'un fichier de configuration existe.

export const logsSlug = "journaux";
export const versionsSlug = "versions";
export const addressesSlug = "adresses";
export const variablesSlug = "variables";
export const filesSlug = "fichiers";

// La page « Prendre en main » (D1 §3) : une page à elle, pas un onglet.
export const adoptSlug = "prendre-en-main";

export function adoptPath(serviceID: string): string {
  return `${servicePath(serviceID)}/${adoptSlug}`;
}

// « Déployer » : un service Compose que Kagu déploie. Lancé à la main, son
// bouton est « Prendre en main » ; « Compose à vous » n'a pas cette carte.
export function showsDeploy(service: DeclaredService): boolean {
  return service.mark === "" && service.origin === "compose";
}

// « Déployer depuis la CI » (R-D8-8) : un service que Kagu déploie, fait d'une
// image à soi. Un modèle du catalogue se met à jour par « Mettre à jour ».
export function showsCIDeploy(service: DeclaredService): boolean {
  return showsDeploy(service) && service.model === null;
}

interface ServiceTab {
  to: string;
  // La clé du catalogue de l'intitulé.
  key: string;
}

export function serviceTabsOf(serviceID: string, containerCount: number, releaseCount: number, addressCount: number, variableCount: number, fileCount: number): ServiceTab[] {
  const tabs = [{ to: servicePath(serviceID), key: "directory.tab_view" }];
  if (releaseCount > 0) {
    tabs.push({ to: `${servicePath(serviceID)}/${versionsSlug}`, key: "directory.tab_versions" });
  }
  if (containerCount > 0) {
    tabs.push({ to: `${servicePath(serviceID)}/${logsSlug}`, key: "tab.logs" });
  }
  if (addressCount > 0) {
    tabs.push({ to: `${servicePath(serviceID)}/${addressesSlug}`, key: "address.tab" });
  }
  if (variableCount > 0) {
    tabs.push({ to: `${servicePath(serviceID)}/${variablesSlug}`, key: "variables.tab" });
  }
  if (fileCount > 0) {
    tabs.push({ to: `${servicePath(serviceID)}/${filesSlug}`, key: "files.tab" });
  }
  return tabs;
}

// L'hôte d'une adresse publique, sans schéma ; l'adresse telle quelle quand
// elle n'en est pas une.
export function addressHost(publicURL: string): string {
  try {
    return new URL(publicURL).host;
  } catch {
    return publicURL;
  }
}

// Le fait « Adresse » de la bande : la première Adresse du service (l'hôte, puis
// le chemin s'il n'est pas « / ») ; sans Adresse, la public_url d'un service pas
// encore migré ; sans rien, rien. Le pied dit d'où vient la valeur.
export function addressFactOf(service: Pick<DeclaredServiceDetail, "addresses" | "public_url">): { value: string; footKey: string } {
  const first = service.addresses[0];
  if (first !== undefined) {
    return { value: `${first.host}${first.path === "/" ? "" : first.path}`, footKey: "address.object" };
  }
  if (service.public_url !== "") {
    return { value: addressHost(service.public_url), footKey: "directory.field_public_url" };
  }
  return { value: "–", footKey: "directory.fact_address_none" };
}

// Les versions distinctes que portent les conteneurs du service, dans l'ordre
// où elles sont déclarées.
export function distinctVersions(units: readonly Pick<ServiceUnit, "version">[]): string[] {
  const versions = units.map((unit) => unit.version.trim()).filter((version) => version !== "");
  return [...new Set(versions)];
}

// La mémoire que les conteneurs du service tiennent, et combien ont une
// mesure fraîche ; `measured` à zéro : rien à additionner.
export function memoryOf(containers: readonly Pick<Container, "current">[]): { used: number; measured: number } {
  let used = 0;
  let measured = 0;
  for (const container of containers) {
    if (container.current !== null) {
      used += container.current.mem_used;
      measured += 1;
    }
  }
  return { used, measured };
}

// La source de sauvegarde du service, ou rien : le serveur juge l'état,
// l'écran ne le recalcule pas.
export function backupSourceOf(sources: readonly BackupSource[], serviceID: string): BackupSource | undefined {
  return sources.find((source) => source.kind === "service" && source.service_id === serviceID);
}

// Le libellé de la case Sauvegarde : « À jour », « Pas sauvegardé »…
export function backupWord(t: Translate, source: BackupSource | undefined): string {
  return t(`backup.status_${sourceStatus(source ?? { protections: [], observed_unknown: false })}`);
}

// La bande d'un déploiement raté (R-D2-11) : son ton, sa phrase, et la
// version ratée dont FailureExits dit pourquoi. Le serveur juge la sorte de
// bande (failure_band) ; elle parle toujours de la dernière version.
export interface FailureBand {
  tone: "warn" | "danger";
  // null : la phrase est la raison du run (le retour a échoué aussi).
  key: string | null;
  release: ServiceRelease;
}

// La sorte de bande rendue par le serveur, en ton et en phrase ; null sans
// bande.
export function failureBandOf(releases: Pick<ServiceReleasesResponse, "releases" | "failure_band">): FailureBand | null {
  const latest = releases.releases[0];
  if (releases.failure_band === null || latest === undefined) {
    return null;
  }
  switch (releases.failure_band) {
    case "rolled_back":
      return { tone: "warn", key: "service.rolled_back", release: latest };
    case "first_failed":
      return { tone: "danger", key: "service.first_failed", release: latest };
    case "failed":
      return { tone: "danger", key: null, release: latest };
  }
}
