import { expect, test } from "vitest";

import type { SSHAccount } from "../api/sshkeys";
import { listeningCommand, unreadableReason } from "./exposure";

const t = (key: string, ...args: (string | number)[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`);

function account(name: string, state: SSHAccount["state"]): SSHAccount {
  return { name, uid: 0, state, truncated: false, ignored: 0, keys: [] };
}

test("TestR_E2_8 : la commande ne varie que par un entier", () => {
  expect(listeningCommand(8000)).toBe("sudo ss -ltnup 'sport = :8000'");
  expect(listeningCommand(22)).toBe("sudo ss -ltnup 'sport = :22'");
  const [first, second] = [listeningCommand(1), listeningCommand(65535)];
  expect(first?.replace("1'", "N'")).toBe(second?.replace("65535'", "N'"));
});

test("TestR_E2_8 : un port qui n'est pas un entier ne produit aucune commande", () => {
  for (const hostile of ["8000; reboot", "8000", "$(reboot)", "80 00", "", 80.5, Number.NaN, Infinity, -1, 0, 65536, null, undefined, {}, [8000]]) {
    expect(listeningCommand(hostile)).toBeNull();
  }
});

test("TestR_E2_6 : un compte refusé dit sa raison, root sur une machine « Gérer » aussi", () => {
  const agent = { name: "kagu-agent", uid: 996 };
  expect(unreadableReason(t, account("root", "denied"), agent)).toBe("exposure.root_not_root");
  expect(unreadableReason(t, account("alice", "denied"), agent)).toBe("ssh.denied_account(kagu-agent (996))");
  expect(unreadableReason(t, account("alice", "denied"), null)).toBe("ssh.denied_unknown");
  expect(unreadableReason(t, account("alice", "unsafe"), null)).toBe("ssh.unsafe_note");
});

test("TestR_E2_6 : un agent root ou inconnu ne dit jamais « l'agent n'est pas root »", () => {
  expect(unreadableReason(t, account("root", "denied"), { name: "root", uid: 0 })).toBe("ssh.denied_account(root (0))");
  expect(unreadableReason(t, account("root", "denied"), null)).toBe("ssh.denied_unknown");
});
