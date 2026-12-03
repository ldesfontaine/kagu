import type { Container } from "../api/containers";
import type { BackupSource } from "../api/backups";
import type { DeclaredService, DeclaredServiceDetail, ServiceRelease, ServiceUnit } from "../api/directory";
import type { Translate } from "../i18n/context";
import { sourceStatus } from "./backupOverview";
import { servicePath } from "./hierarchy";

// La fiche d'un service (06 §4.6) : ses onglets et les quatre faits de sa
// bande. Un onglet sans contenu ne se montre pas (G-19) : Vue, Versions dès
// la première version, Journaux dès qu'un conteneur existe, Adresses dès
// qu'une adresse existe.

export const logsSlug = "journaux";
export const versionsSlug = "versions";
export const addressesSlug = "adresses";

interface ServiceTab {
  to: string;
  // La clé du catalogue de l'intitulé.
  key: string;
}

export function serviceTabsOf(serviceID: string, containerCount: number, releaseCount: number, addressCount: number): ServiceTab[] {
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
// version ratée dont FailureExits dit pourquoi. L'état du service et celui
// des versions viennent du serveur ; la version ratée est la dernière.
export interface FailureBand {
  tone: "warn" | "danger";
  // null : la phrase est la raison du run (le retour a échoué aussi).
  key: string | null;
  release: ServiceRelease;
}

// Revenu à la version d'avant : service.rolled_back. En échec sans version
// active, la première n'a pas tenu : service.first_failed. En échec avec une
// active : la raison du run. null quand la dernière version n'a pas raté.
export function failureBandOf(state: DeclaredService["state"], releases: readonly ServiceRelease[]): FailureBand | null {
  const latest = releases[0];
  if (latest?.state !== "failed") {
    return null;
  }
  if (state === "rolled_back") {
    return { tone: "warn", key: "service.rolled_back", release: latest };
  }
  if (state !== "failed") {
    return null;
  }
  const hasActive = releases.some((release) => release.state === "active");
  return { tone: "danger", key: hasActive ? null : "service.first_failed", release: latest };
}
