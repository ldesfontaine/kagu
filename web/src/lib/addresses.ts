import type { AddressLine, AddressTodo } from "../api/directory";
import type { Tone } from "./tone";

// Les arguments d'une phrase du verdict, dans l'ordre où les catalogues les
// placent (%s, %s) : le serveur les nomme, le catalogue les lit dans cet ordre.
const todoArgumentOrder = ["host", "ip", "days", "code"] as const;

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
