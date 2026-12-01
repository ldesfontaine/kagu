import type { AddressLine, AddressTodo, AddressVerdict } from "../api/directory";
import { daysUntil, type CertificateReading } from "./certificates";
import type { Tone } from "./tone";

// Les arguments d'une phrase du verdict, dans l'ordre où les catalogues les
// placent (%s, %s) : le serveur les nomme, le catalogue les lit dans cet ordre.
const todoArgumentOrder = ["host", "ip", "target", "days", "code"] as const;

export function todoArguments(todo: AddressTodo): string[] {
  return todoArgumentOrder.flatMap((name) => {
    const argument = todo.args[name];
    return argument === undefined ? [] : [argument];
  });
}

// Le ton qu'on dessine pour un ton du serveur : ce qui n'a pas été essayé n'est
// ni bon ni mauvais. Le ton d'une adresse vient du serveur (Address.tone).
export function drawnTone(tone: AddressLine["tone"]): Tone {
  return tone === "idle" ? "neutral" : tone;
}

// La lecture que CertificatePill dessine pour la ligne Certificat : le ton est
// celui du serveur, l'état se lit dans sa raison (liste fermée) ; aucun seuil
// n'est recalculé ici. Rien quand la ligne ne parle pas d'échéance (non
// reconnu, injoignable, pas essayé).
export function certificateReadingOf(line: AddressVerdict["certificate"], now: number): CertificateReading | null {
  const states: Record<string, CertificateReading["state"]> = { "": "valid", expiring: "to_renew", expired: "expired" };
  const state = states[line.reason];
  if (line.not_after === null || state === undefined || line.tone === "idle") {
    return null;
  }
  return { state, tone: line.tone, days: daysUntil(line.not_after, now), untrusted: false, revoked: false };
}
