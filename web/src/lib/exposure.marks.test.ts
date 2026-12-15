import { expect, test } from "vitest";

import type { ListeningPort } from "../api/exposure";
import type { SSHAccount } from "../api/sshkeys";
import {
  portName,
  unexplainedPortNames,
  unrecognisedFingerprints,
} from "./exposure";

function listening(
  port: number,
  kind: "service" | "unexplained",
  reach: "any" | "loopback" = "any",
): ListeningPort {
  return {
    port,
    protocol: "tcp",
    reach,
    account: "",
    verdict: "listening",
    explained_by: { kind, service_id: "", service_name: "", note: "" },
    first_seen_at: "",
    seen_count: 1,
    collected_at: "",
  };
}

test("un port se nomme comme le serveur le lit : numéro/protocole", () => {
  expect(portName(listening(9100, "unexplained"))).toBe("9100/tcp");
});

test("« Tout marquer attendu » ne nomme que les ports inexpliqués, chacun une fois", () => {
  const ports = [
    listening(9100, "unexplained"),
    listening(9100, "unexplained", "loopback"),
    listening(80, "service"),
  ];
  expect(unexplainedPortNames(ports)).toEqual(["9100/tcp"]);
});

test("« Tout marquer attendu » ne nomme que les clés non reconnues, chacune une fois", () => {
  const key = (fingerprint: string, recognized: boolean) => ({
    file: "f",
    fingerprint,
    type: "ssh-ed25519",
    bits: 256,
    comment: "",
    options: [],
    recognized,
  });
  const account = (name: string, keys: SSHAccount["keys"]): SSHAccount => ({
    name,
    uid: 0,
    state: "read",
    truncated: false,
    ignored: 0,
    keys,
  });
  const accounts = [
    account("a", [key("SHA256:x", false), key("SHA256:y", true)]),
    account("b", [key("SHA256:x", false)]),
  ];
  expect(unrecognisedFingerprints(accounts)).toEqual(["SHA256:x"]);
});
