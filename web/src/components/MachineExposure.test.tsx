import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { MachineExposure as Exposure } from "../api/exposure";
import type { Machine } from "../api/machines";
import type { SSHAccount } from "../api/sshkeys";
import { MachineExposure } from "./MachineExposure";

vi.mock("../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
}));
vi.mock("react-router", () => ({ Link: () => null }));

let exposure: Exposure;
vi.mock("../api/exposure", () => ({
  useMachineExposure: () => ({
    data: exposure,
    error: null,
    reload: () => undefined,
  }),
}));

const machine = {
  id: "vps-1",
  agent: { run_as: { name: "kagu", uid: 996 } },
} as unknown as Machine;

function account(name: string, state: SSHAccount["state"], keys: SSHAccount["keys"] = []): SSHAccount {
  return { name, uid: 0, state, truncated: false, ignored: 0, keys };
}

function port(number: number, kind: "service" | "docker" | "product" | "expected" | "unexplained", note = "") {
  return {
    port: number,
    protocol: "tcp" as const,
    reach: "any" as const,
    account: "",
    verdict: "listening" as const,
    explained_by: {
      kind,
      service_id: "",
      service_name: kind === "service" ? "wiki" : "",
      note,
    },
    first_seen_at: "",
    seen_count: 1,
    collected_at: "",
  };
}

function setExposure(ports: Exposure["ports"], accounts: SSHAccount[], observed = true) {
  exposure = {
    machine_id: "vps-1",
    ports_observed: observed,
    ports,
    ssh: {
      machine_id: "vps-1",
      machine_name: "vps-1",
      reported_at: "2026-12-11T00:00:00Z",
      truncated: false,
      accounts,
    },
  };
}

beforeEach(() => setExposure([], []));

test("TestR_E2_6 : un compte refusé s'affiche « non lisible » avec sa raison, jamais « aucune clé »", () => {
  setExposure([], [account("root", "denied"), account("alice", "denied")]);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.unreadable");
  expect(markup).toContain("exposure.root_not_root");
  expect(markup).toContain("ssh.denied_account(kagu (996))");
  expect(markup).not.toContain("ssh.no_keys");
  expect(markup).not.toContain("ssh.none_note");
});

test("un compte sans fichier dit « aucun fichier », ce qui n'est pas « non lisible »", () => {
  setExposure([], [account("bob", "none")]);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("ssh.none_note");
  expect(markup).not.toContain("exposure.unreadable");
});

test("un commentaire de clé et un nom de compte s'affichent en texte brut", () => {
  const hostile = "<img src=x onerror=alert(1)>";
  const key = {
    file: "authorized_keys",
    fingerprint: "SHA256:abcdefghijklmnop",
    type: "ssh-ed25519",
    bits: 256,
    comment: hostile,
    options: [],
    recognized: false,
  };
  setExposure([], [account(hostile, "read", [key])]);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).not.toContain("<img");
  expect(markup).toContain("&lt;img src=x onerror=alert(1)&gt;");
});

test("aucun rapport de ports : « non observé », jamais « rien n'écoute »", () => {
  setExposure([], [], false);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.not_observed");
  expect(markup).not.toContain("exposure.nothing_listening");
});

test("un relevé vide reçu dit que rien n'écoute, ce qui n'est pas « non observé »", () => {
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.nothing_listening");
  expect(markup).not.toContain("exposure.not_observed");
});

test("des ports non observés gardent le relevé précédent, dit périmé", () => {
  setExposure([port(22, "unexplained")], [], false);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.not_observed");
  expect(markup).toContain("exposure.stale_ports");
  expect(markup).toContain("<table");
});

test("un port expliqué dit par quoi ; un port non expliqué est orange et offre la commande", () => {
  setExposure([port(443, "service"), port(2375, "docker"), port(8000, "unexplained")], []);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.by_service(wiki)");
  expect(markup).toContain("exposure.by_docker");
  expect(markup).toContain("pill-warn");
  expect(markup.match(/exposure\.see_listener/g)).toHaveLength(1);
});

test("un port non entier reçu ne produit aucun bouton ni commande", () => {
  const hostile = {
    ...port(8000, "unexplained"),
    port: "8000; reboot" as unknown as number,
  };
  setExposure([hostile], []);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).not.toContain("exposure.see_listener");
  expect(markup).not.toContain("reboot'");
});

test("un port attendu dit « attendu » et sa note, sans orange ni commande", () => {
  setExposure([port(51820, "expected", "WireGuard")], []);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.by_expected");
  expect(markup).toContain("WireGuard");
  expect(markup).not.toContain("pill-warn");
  expect(markup).not.toContain("exposure.see_listener");
});

function keyOf(recognized: boolean) {
  return {
    file: "authorized_keys",
    fingerprint: "SHA256:abcdefghijklmnop",
    type: "ssh-ed25519",
    bits: 256,
    comment: "portable",
    options: [],
    recognized,
  };
}

test("une clé reconnue porte la pastille « reconnue »", () => {
  setExposure([], [account("alice", "read", [keyOf(true)])]);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain('<span class="pill pill-ok"><span class="pill-label">ssh.recognized</span></span>');
  expect(markup).not.toContain("ssh.unrecognized");
});

test("une clé non reconnue porte la pastille orange « non reconnue »", () => {
  setExposure([], [account("alice", "read", [keyOf(false)])]);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain('<span class="pill pill-warn" title="ssh.unrecognized_hint"><span class="pill-label">ssh.unrecognized</span></span>');
});

test("R-E2-5 : un port que rien n'explique propose « C'est attendu », un port attendu « Plus attendu »", () => {
  setExposure([port(9100, "unexplained"), port(9200, "expected", "métriques")], []);
  const markup = renderToStaticMarkup(<MachineExposure machine={machine} />);
  expect(markup).toContain("exposure.expect");
  expect(markup).toContain("exposure.unexpect");
});

test("« Tout marquer attendu » n'est proposé que s'il y a quelque chose à marquer", () => {
  setExposure([port(80, "service")], []);
  expect(renderToStaticMarkup(<MachineExposure machine={machine} />)).not.toContain("exposure.accept_all");
  setExposure([port(9100, "unexplained")], []);
  expect(renderToStaticMarkup(<MachineExposure machine={machine} />)).toContain("exposure.accept_all");
});

test("sans relevé de ports, rien ne se marque : l'écran ne montre pas ce qu'il n'a pas vu", () => {
  setExposure([port(9100, "unexplained")], [], false);
  expect(renderToStaticMarkup(<MachineExposure machine={machine} />)).not.toContain("exposure.accept_all");
});
