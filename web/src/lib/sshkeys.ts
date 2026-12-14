import type { SSHKey, SSHReport, SSHState } from "../api/sshkeys";
import type { Translate } from "../i18n/context";

// Le seuil sous lequel une clé RSA est tenue pour faible.
const minRSABits = 3072;

// Une clé est faible quand elle est DSA, ou RSA sous 3072 bits.
export function isWeak(key: Pick<SSHKey, "type" | "bits">): boolean {
  return key.type === "ssh-dss" || (key.type === "ssh-rsa" && key.bits < minRSABits);
}

// L'empreinte sans son préfixe, raccourcie : de quoi reconnaître une clé d'un
// coup d'œil, le titre de la cellule portant l'empreinte entière.
export function shortFingerprint(fingerprint: string): string {
  const body = fingerprint.startsWith("SHA256:") ? fingerprint.slice("SHA256:".length) : fingerprint;
  return body.length > 12 ? `${body.slice(0, 12)}…` : body;
}

// Vrai quand au moins un compte de la machine n'a pas pu être lu parce que
// l'agent n'en avait pas le droit : la phrase sur les comptes dédiés se justifie.
export function hasDenied(report: SSHReport): boolean {
  return report.accounts.some((account) => account.state === "denied");
}

// La phrase de ce que l'état veut dire pour le compte, quand il n'a pas de clé à montrer.
export function stateSentence(t: Translate, state: SSHState, agentAccount: string | null): string {
  switch (state) {
    case "denied":
      return agentAccount === null ? t("ssh.denied_unknown") : t("ssh.denied_account", agentAccount);
    case "unsafe":
      return t("ssh.unsafe_note");
    case "too_large":
      return t("ssh.too_large_note");
    case "none":
      return t("ssh.none_note");
    default:
      return t("ssh.no_keys");
  }
}

// Vrai quand l'agent n'a pas pu lire les clés du compte : l'écran dit « non
// lisible », jamais « aucune clé » (R-E2-6). « none » (pas de fichier) et
// « read » sans clé sont des réponses ; les trois autres états n'en sont pas.
export function isUnreadable(state: SSHState): boolean {
  return state === "denied" || state === "unsafe" || state === "too_large";
}
