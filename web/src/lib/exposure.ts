import type { ExplanationKind, ListeningPort, PortReach } from "../api/exposure";
import type { Account } from "../api/machines";
import type { SSHAccount } from "../api/sshkeys";
import type { Translate } from "../i18n/context";
import { describeAccount } from "./machines";
import { stateSentence } from "./sshkeys";

const highestPort = 65535;

// La commande « Voir ce qui écoute » (R-E2-8) : un texte fixe et un entier, le
// numéro de port. Tout ce qui n'est pas un entier de 1 à 65535 (une chaîne, un
// nombre décimal, « 8000; reboot ») ne donne aucune commande : le port vient de
// l'agent, il ne se colle jamais dans un shell tel quel.
export function listeningCommand(port: unknown): string | null {
  if (typeof port !== "number" || !Number.isInteger(port) || port < 1 || port > highestPort) {
    return null;
  }
  return `sudo ss -ltnup 'sport = :${port}'`;
}

// Un port que rien n'explique se montre en orange ; la commande ne se propose que là.
export function isUnexplained(port: Pick<ListeningPort, "explained_by">): boolean {
  return port.explained_by.kind === "unexplained";
}

export const reachWords: Record<PortReach, string> = {
  loopback: "exposure.reach_loopback",
  any: "exposure.reach_any",
  address: "exposure.reach_address",
};

export const explanationWords: Record<Exclude<ExplanationKind, "service" | "unexplained">, string> = {
  docker: "exposure.by_docker",
  product: "exposure.by_product",
  expected: "exposure.by_expected",
};

// La raison d'un compte non lisible. root, sous un agent connu qui n'est pas
// root, le dit en propres termes (R-E2-6) ; un agent root ou inconnu reprend
// la phrase de l'onglet SSH.
export function unreadableReason(t: Translate, account: SSHAccount, agent: Account | null): string {
  if (account.name === "root" && account.state === "denied" && agent !== null && agent.uid !== 0) {
    return t("exposure.root_not_root");
  }
  return stateSentence(t, account.state, describeAccount(agent));
}

// Le nom d'un port pour le serveur : « 9100/tcp » (R-E2-4).
export function portName(port: Pick<ListeningPort, "port" | "protocol">): string {
  return `${port.port}/${port.protocol}`;
}

// Ce que « Tout marquer attendu » montre et nomme : les ports que rien
// n'explique, et les empreintes lisibles non reconnues, chacune une fois.
export function unexplainedPortNames(ports: ListeningPort[]): string[] {
  return [...new Set(ports.filter(isUnexplained).map(portName))];
}

export function unrecognisedFingerprints(accounts: SSHAccount[]): string[] {
  const fingerprints = accounts.flatMap((account) => account.keys.filter((key) => !key.recognized).map((key) => key.fingerprint));
  return [...new Set(fingerprints)];
}
