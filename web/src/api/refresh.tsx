import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";

// Les sujets du direct, tels que le serveur les nomme. Ajouter un sujet,
// c'est ajouter son nom ici, puis sa ligne dans initialVersions (le
// compilateur la réclame) : l'écoute du direct suit seule.
// Le type Topic se lit dans la liste.
export const topics = ["machines", "jobs", "resources", "containers", "probes", "status", "alerts", "directory", "actions", "backups", "firewalls", "verb_requests"] as const;

export type Topic = (typeof topics)[number];

type Versions = Record<Topic, number>;

// Un littéral typé : un sujet ajouté à topics et oublié ici ne compile pas.
export function initialVersions(): Versions {
  return { machines: 0, jobs: 0, resources: 0, containers: 0, probes: 0, status: 0, alerts: 0, directory: 0, actions: 0, backups: 0, firewalls: 0, verb_requests: 0 };
}

// Le compteur du sujet demandé avance d'un cran, ou tous sans argument.
export function bumpVersions(versions: Versions, topic?: Topic): Versions {
  const next = { ...versions };
  for (const candidate of topics) {
    if (topic === undefined || topic === candidate) {
      next[candidate] = versions[candidate] + 1;
    }
  }
  return next;
}

// Les sujets qui changent un compteur de /api/counts : tous sauf les
// mesures. L'annuaire en est : la politique d'une unité change le compte
// des mises à jour ; le statut aussi : les incidents ouverts ; les pare-feu et les
// sauvegardes aussi : le premier objet configure son module ; les demandes
// de verbe aussi : la pastille « Agents IA ».
const countedTopics: readonly Topic[] = ["machines", "jobs", "containers", "probes", "status", "alerts", "directory", "firewalls", "backups", "verb_requests"];

interface Refresh {
  // Relit un sujet, ou tout sans argument.
  refresh: (topic?: Topic) => void;
  // Change quand une ressource de ce chemin doit être relue.
  versionFor: (path: string) => number;
}

const RefreshContext = createContext<Refresh>({ refresh: () => {}, versionFor: () => 0 });

// Le chemin d'une ressource dit son sujet ; les compteurs relèvent de
// tout ce qui se compte. Un chemin sans sujet ne se relit jamais par le
// direct : seulement à la demande de la page, ou quand tout se relit
// (reconnexion, action qui touche tout).
export function topicsOf(path: string): readonly Topic[] {
  if (path.startsWith("/api/counts")) {
    return countedTopics;
  }
  // La fin de support publie sur le sujet des conteneurs : sa carte, sous
  // Paramètres, dit ce que la dernière lecture a donné.
  if (path.startsWith("/api/settings/lifecycle")) {
    return ["containers"];
  }
  // L'écart croise l'annuaire et les conteneurs : il se relit quand l'un ou
  // l'autre change. La proposition d'adoption, elle, ne se relit jamais
  // seule : elle se lit une fois pour remplir un formulaire. Ni un rapport de
  // l'agent, ni l'écriture du service qu'elle propose ne doivent la relire : le
  // conteneur serait alors déclaré, et le serveur répondrait 409 à une page
  // dont l'écriture vient de réussir.
  if (path.startsWith("/api/directory/gaps")) {
    return ["directory", "containers"];
  }
  if (path.startsWith("/api/directory/proposal")) {
    return [];
  }
  // Le plan d'un déploiement croise l'annuaire, les ordres (le dernier, et
  // si le dossier est écrit) et la machine (ses droits, sa racine).
  if (/^\/api\/directory\/services\/[^/?]+\/deploy-plan(\?.*)?$/.test(path)) {
    return ["directory", "actions", "machines"];
  }
  // Les versions d'un service : un ordre les écrit et les clôt, la
  // déclaration changée fait les modifications qui attendent.
  if (/^\/api\/directory\/services\/[^/?]+\/releases(\?.*)?$/.test(path)) {
    return ["directory", "actions"];
  }
  // Les variables d'un service : la déclaration les nomme, le rapport d'un
  // ordre dit lesquelles sont posées.
  if (/^\/api\/directory\/services\/[^/?]+\/variables(\?.*)?$/.test(path)) {
    return ["directory", "actions"];
  }
  // Les fichiers d'un service : la déclaration les garde, un ordre dit lesquels
  // sont déployés.
  if (/^\/api\/directory\/services\/[^/?]+\/files(\?.*)?$/.test(path)) {
    return ["directory", "actions"];
  }
  // Un service porte son état (directory.ServiceState) : il suit aussi ses
  // conteneurs, sa machine et les ordres qui posent sa vie.
  if (/^\/api\/directory\/services(\/[^/?]+)?(\?.*)?$/.test(path)) {
    return ["directory", "containers", "machines", "actions"];
  }
  // L'annuaire a son propre sujet, distinct de celui des conteneurs ; le
  // journal des fichiers appliqués le suit : un passage le touche, comme la
  // liste Projets et un environnement lu seul.
  if (["/api/directory", "/api/manifest", "/api/projects", "/api/environments"].some((prefix) => path.startsWith(prefix))) {
    return ["directory"];
  }
  // La fiche d'un conteneur dit aussi de quelle unité elle relève : elle suit
  // l'annuaire autant que les machines. Seule la fiche, pas ses sous-chemins.
  if (/^\/api\/containers\/[^/?]+(\?.*)?$/.test(path)) {
    return ["containers", "directory"];
  }
  if (path.startsWith("/api/status")) {
    return ["status"];
  }
  // L'état de l'envoi du journal suit les canaux : en cocher un le change.
  if (path.startsWith("/api/alerts") || path.startsWith("/api/audit/forwarding")) {
    return ["alerts"];
  }
  // Les ordres et leur état ; la clé que l'agent a épinglée se lit sur la
  // machine.
  if (path.startsWith("/api/actions")) {
    return ["actions"];
  }
  // L'état d'une sauvegarde est celui de son dernier ordre : la page suit
  // les deux sujets.
  // L'aperçu croise les sauvegardes, leurs ordres, les machines (leurs droits,
  // leurs hôtes Proxmox), les volumes Docker et les services déclarés : il se
  // relit quand l'un d'eux change.
  if (path.startsWith("/api/backups/overview")) {
    return ["backups", "actions", "machines", "containers", "directory"];
  }
  if (path.startsWith("/api/backups")) {
    return ["backups", "actions"];
  }
  // Les étapes d'une restauration en place, seule ou dans un retour aux données
  // d'avant, avancent avec les ordres de sa chaîne.
  if (/^\/api\/machines\/[^/?]+\/restic-backups\/[^/?]+\/restorations\//.test(path)) {
    return ["backups", "actions"];
  }
  // La liste « à traiter » lit les demandes, les machines, les alertes et
  // l'état des services : l'annuaire, leurs conteneurs et les ordres qui
  // posent leur vie.
  if (path.startsWith("/api/attention")) {
    return ["verb_requests", "machines", "alerts", "directory", "containers", "actions"];
  }
  // « Premiers pas » lit l'agent de la machine Kagu, les cibles des
  // sauvegardes et les services déployés.
  if (path.startsWith("/api/first-steps")) {
    return ["machines", "backups", "actions", "directory"];
  }
  // Les demandes de verbe à confirmation ont leur sujet.
  if (path.startsWith("/api/verb-requests")) {
    return ["verb_requests"];
  }
  // Les baux disent quelle machine ils désignent : ils suivent aussi les machines.
  if (/^\/api\/firewalls\/[^/?]+\/leases/.test(path)) {
    return ["firewalls", "machines"];
  }
  // Les pare-feu et leurs relevés ont leur sujet.
  if (path.startsWith("/api/firewalls")) {
    return ["firewalls"];
  }
  if (path.includes("/resources")) {
    return ["resources"];
  }
  if (path.includes("/probes")) {
    return ["probes"];
  }
  // La carte du réseau croise les machines (leur hôte, leur type), l'annuaire
  // (services et liens), les conteneurs et les pare-feu (les zones).
  if (path === "/api/network") {
    return ["machines", "containers", "directory", "firewalls"];
  }
  if (path.includes("/containers") || path.includes("/network")) {
    return ["containers"];
  }
  // L'offre de mise à jour d'un agent suit la machine (sa version, son état)
  // et les ordres (celui qui est parti).
  if (/^\/api\/machines\/[^/?]+\/agent-update/.test(path)) {
    return ["machines", "actions"];
  }
  // Le relevé des clés SSH se publie avec les machines.
  if (path.startsWith("/api/machines") || path.startsWith("/api/ssh-keys")) {
    return ["machines"];
  }
  if (path.startsWith("/api/jobs")) {
    return ["jobs"];
  }
  // Un chemin inconnu (l'accès, les réglages, les jetons d'API) n'a pas de sujet.
  return [];
}

// La version d'un chemin : la somme de ses sujets, plus les relectures de
// tout. Elle change quand la ressource doit être relue.
export function versionOf(versions: Versions, everything: number, path: string): number {
  return topicsOf(path).reduce((sum, topic) => sum + versions[topic], everything);
}

// Un seul signal pour relire : après une action de l'opérateur, ou à
// l'arrivée d'un sujet du direct. Chaque sujet a son compteur, pour que la
// page des tâches ne relise pas quand une machine signale.
export function RefreshProvider({ children }: { children: ReactNode }) {
  const [versions, setVersions] = useState<Versions>(initialVersions());
  // Les relectures de tout : elles touchent aussi les chemins sans sujet.
  const [everything, setEverything] = useState(0);
  const refresh = useCallback((topic?: Topic) => {
    setVersions((current) => bumpVersions(current, topic));
    if (topic === undefined) {
      setEverything((current) => current + 1);
    }
  }, []);
  const value = useMemo<Refresh>(
    () => ({
      refresh,
      versionFor: (path) => versionOf(versions, everything, path),
    }),
    [versions, everything, refresh],
  );
  return <RefreshContext.Provider value={value}>{children}</RefreshContext.Provider>;
}

export function useRefresh(): Refresh {
  return useContext(RefreshContext);
}
