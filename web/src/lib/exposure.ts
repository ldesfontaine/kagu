import type { ExplanationKind, ListeningPort, PortReach } from "../api/exposure";
import type { SSHAccount } from "../api/sshkeys";
import type { Translate } from "../i18n/context";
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
};

// La raison d'un compte non lisible. root, sous un agent qui n'est pas root,
// le dit en propres termes ; les autres reprennent la phrase de l'onglet SSH.
export function unreadableReason(t: Translate, account: SSHAccount, agentAccount: string | null): string {
  if (account.name === "root" && account.state === "denied") {
    return t("exposure.root_not_root");
  }
  return stateSentence(t, account.state, agentAccount);
}
